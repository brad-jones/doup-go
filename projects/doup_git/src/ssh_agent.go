package src

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"

	"al.essio.dev/pkg/shellescape"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// sshAgent is an ssh-agent served from this process, so the private key never touches disk. Only the public key &
// the agent's socket (and on Windows an ssh_config naming its pipe) live on disk, in an owner-only temp dir, so a
// killed process leaves no secret behind.
type sshAgent struct {
	dir       string
	publicKey string
	listener  net.Listener
	agentPlatform

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup
}

// newSSHAgentFor starts the agent auth needs, nil (and no error) unless it is SSHAuth. Close it once git is done.
func newSSHAgentFor(auth Auth) (*sshAgent, error) {
	sshAuth, ok := auth.(SSHAuth)
	if !ok {
		return nil, nil
	}
	return newSSHAgent(sshAuth.Key)
}

// newSSHAgent starts serving key, an unencrypted OpenSSH private key.
func newSSHAgent(key string) (*sshAgent, error) {
	keys, err := newKeyAgent(key)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "doup-ssh-agent-")
	if err != nil {
		return nil, fmt.Errorf("start the in-memory ssh agent: %w", err)
	}
	a := &sshAgent{dir: dir, publicKey: filepath.Join(dir, "id.pub"), conns: map[net.Conn]struct{}{}}
	publicKey := ssh.MarshalAuthorizedKey(keys.signer.PublicKey())
	if err := os.WriteFile(a.publicKey, publicKey, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("start the in-memory ssh agent: %w", err)
	}
	if err := a.listen(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("start the in-memory ssh agent: %w", err)
	}
	a.wg.Add(1)
	go a.serve(keys)
	return a, nil
}

func (a *sshAgent) serve(keys agent.Agent) {
	defer a.wg.Done()
	for {
		conn, err := a.listener.Accept()
		if err != nil {
			return
		}
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			_ = conn.Close()
			return
		}
		a.conns[conn] = struct{}{}
		a.wg.Add(1)
		a.mu.Unlock()

		go func() {
			defer a.wg.Done()
			_ = agent.ServeAgent(keys, conn)
			a.mu.Lock()
			delete(a.conns, conn)
			a.mu.Unlock()
			_ = conn.Close()
		}()
	}
}

// Close stops serving the key & deletes the agent's temp dir. Safe to call on a nil agent.
func (a *sshAgent) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	a.closed = true
	for conn := range a.conns {
		_ = conn.Close()
	}
	a.mu.Unlock()
	_ = a.listener.Close()
	a.wg.Wait()
	return os.RemoveAll(a.dir)
}

// env is what git needs to reach a remote over ssh through this agent alone.
func (a *sshAgent) env() ([]string, error) {
	command, err := a.sshCommand()
	if err != nil {
		return nil, err
	}
	// Explicit, so git never probes an unusual ssh path with `ssh -G`.
	return append([]string{"GIT_SSH_COMMAND=" + command, "GIT_SSH_VARIANT=ssh"}, a.agentEnv()...), nil
}

// sshCommand is a GIT_SSH_COMMAND that only offers this agent's key & never prompts. `-i` takes the public key, so
// ssh asks the agent to sign with it; `ControlPath=none` stops a multiplexed connection from a user's config
// outliving the agent, or being reused without it.
func (a *sshAgent) sshCommand() (string, error) {
	program, err := sshProgram()
	if err != nil {
		return "", err
	}
	args := append([]string{program}, a.agentArgs()...)
	args = append(args,
		"-o", "IdentitiesOnly=yes",
		"-o", "ControlPath=none",
		"-i", a.publicKey,
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
	)
	return shellescape.QuoteCommand(args), nil
}

var errReadOnlyAgent = errors.New("doup's ssh agent only lists & signs with its own key")

// keyAgent is a read only agent.ExtendedAgent holding a single key.
type keyAgent struct {
	signer ssh.Signer
}

var _ agent.ExtendedAgent = (*keyAgent)(nil)

// newKeyAgent parses key, an unencrypted OpenSSH private key: Ed25519, ECDSA or RSA.
func newKeyAgent(key string) (*keyAgent, error) {
	if block, _ := pem.Decode([]byte(key)); block == nil || block.Type != "OPENSSH PRIVATE KEY" {
		return nil, &InvalidSSHKeyError{Err: errors.New("no OPENSSH PRIVATE KEY block found")}
	}
	raw, err := ssh.ParseRawPrivateKey([]byte(key))
	if err != nil {
		if _, encrypted := errors.AsType[*ssh.PassphraseMissingError](err); encrypted {
			return nil, ErrEncryptedSSHKey
		}
		return nil, &InvalidSSHKeyError{Err: err}
	}
	switch raw.(type) {
	case *rsa.PrivateKey, *ecdsa.PrivateKey, ed25519.PrivateKey, *ed25519.PrivateKey:
	default:
		return nil, &InvalidSSHKeyError{Err: fmt.Errorf("unsupported key type %T", raw)}
	}
	signer, err := ssh.NewSignerFromKey(raw)
	if err != nil {
		return nil, &InvalidSSHKeyError{Err: err}
	}
	return &keyAgent{signer: signer}, nil
}

func (k *keyAgent) List() ([]*agent.Key, error) {
	public := k.signer.PublicKey()
	return []*agent.Key{{Format: public.Type(), Blob: public.Marshal(), Comment: "doup"}}, nil
}

func (k *keyAgent) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return k.SignWithFlags(key, data, 0)
}

// SignWithFlags signs with the agent's key, RSA keys only with SHA-2 (`rsa-sha2-256` / `rsa-sha2-512`), as SHA-1
// `ssh-rsa` signatures are refused.
func (k *keyAgent) SignWithFlags(key ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	public := k.signer.PublicKey()
	if !bytes.Equal(key.Marshal(), public.Marshal()) {
		return nil, errors.New("the key is not held by doup's ssh agent")
	}
	if public.Type() != ssh.KeyAlgoRSA {
		return k.signer.Sign(rand.Reader, data)
	}
	var algorithm string
	switch {
	case flags&agent.SignatureFlagRsaSha512 != 0:
		algorithm = ssh.KeyAlgoRSASHA512
	case flags&agent.SignatureFlagRsaSha256 != 0:
		algorithm = ssh.KeyAlgoRSASHA256
	default:
		return nil, errors.New("ssh-rsa (SHA-1) signatures are not supported")
	}
	signer, ok := k.signer.(ssh.AlgorithmSigner)
	if !ok {
		return nil, errors.New("the rsa key can not sign with SHA-2")
	}
	return signer.SignWithAlgorithm(rand.Reader, data, algorithm)
}

func (k *keyAgent) Add(agent.AddedKey) error       { return errReadOnlyAgent }
func (k *keyAgent) Remove(ssh.PublicKey) error     { return errReadOnlyAgent }
func (k *keyAgent) RemoveAll() error               { return errReadOnlyAgent }
func (k *keyAgent) Lock([]byte) error              { return errReadOnlyAgent }
func (k *keyAgent) Unlock([]byte) error            { return errReadOnlyAgent }
func (k *keyAgent) Signers() ([]ssh.Signer, error) { return nil, errReadOnlyAgent }
func (k *keyAgent) Extension(string, []byte) ([]byte, error) {
	return nil, agent.ErrExtensionUnsupported
}
