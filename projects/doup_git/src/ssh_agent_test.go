package src

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// generateKey is a fresh OpenSSH private key of kind (`ed25519`, `ecdsa` or `rsa`), encrypted if passphrase is set.
func generateKey(t *testing.T, kind, passphrase string) (string, ssh.PublicKey) {
	t.Helper()
	var private crypto.Signer
	var err error
	switch kind {
	case "ed25519":
		_, private, err = ed25519.GenerateKey(rand.Reader)
	case "ecdsa":
		private, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case "rsa":
		private, err = rsa.GenerateKey(rand.Reader, 2048)
	}
	require.NoError(t, err)
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(private, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte(passphrase))
	}
	require.NoError(t, err)
	public, err := ssh.NewPublicKey(private.Public())
	require.NoError(t, err)
	return string(pem.EncodeToMemory(block)), public
}

// agentClient serves keys over an in-memory connection, returning a client of it.
func agentClient(t *testing.T, keys *keyAgent) agent.ExtendedAgent {
	t.Helper()
	server, conn := net.Pipe()
	go func() { _ = agent.ServeAgent(keys, server) }()
	t.Cleanup(func() {
		_ = conn.Close()
		_ = server.Close()
	})
	return agent.NewClient(conn)
}

func TestKeyAgentRejectsKeysItCannotServe(t *testing.T) {
	var invalid *InvalidSSHKeyError
	_, err := newKeyAgent("not a key")
	assert.ErrorAs(t, err, &invalid)
	_, err = newKeyAgent(fakeKey)
	assert.ErrorAs(t, err, &invalid)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)})
	_, err = newKeyAgent(string(pkcs1))
	assert.ErrorAs(t, err, &invalid, "only the OpenSSH format is accepted")

	encrypted, _ := generateKey(t, "ed25519", "hunter2")
	_, err = newKeyAgent(encrypted)
	assert.ErrorIs(t, err, ErrEncryptedSSHKey)
}

func TestNewSSHAgentForOnlyStartsAnAgentForSSH(t *testing.T) {
	for _, auth := range []Auth{nil, HTTPSAuth{User: "u", Pass: "p"}} {
		agent, err := newSSHAgentFor(auth)
		require.NoError(t, err)
		assert.Nil(t, agent)
		assert.NoError(t, agent.Close())
	}
}

func TestKeyAgentListsOnlyItsOwnKey(t *testing.T) {
	key, public := generateKey(t, "ed25519", "")
	keys, err := newKeyAgent(key)
	require.NoError(t, err)
	listed, err := agentClient(t, keys).List()
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, public.Marshal(), listed[0].Blob)
}

func TestKeyAgentSignsWithEverySupportedKeyType(t *testing.T) {
	for _, c := range []struct {
		kind   string
		flags  agent.SignatureFlags
		format string
	}{
		{"ed25519", 0, ssh.KeyAlgoED25519},
		{"ecdsa", 0, ssh.KeyAlgoECDSA256},
		{"rsa", agent.SignatureFlagRsaSha512, ssh.KeyAlgoRSASHA512},
		{"rsa", agent.SignatureFlagRsaSha256, ssh.KeyAlgoRSASHA256},
	} {
		key, public := generateKey(t, c.kind, "")
		keys, err := newKeyAgent(key)
		require.NoError(t, err, c.kind)
		signature, err := agentClient(t, keys).SignWithFlags(public, []byte("data"), c.flags)
		require.NoError(t, err, c.kind)
		assert.Equal(t, c.format, signature.Format, c.kind)
		assert.NoError(t, public.Verify([]byte("data"), signature), c.kind)
	}
}

func TestKeyAgentRefusesSHA1RSAAndKeysItDoesNotHold(t *testing.T) {
	key, public := generateKey(t, "rsa", "")
	keys, err := newKeyAgent(key)
	require.NoError(t, err)
	client := agentClient(t, keys)
	_, err = client.Sign(public, []byte("data"))
	assert.Error(t, err)

	_, other := generateKey(t, "ed25519", "")
	_, err = client.SignWithFlags(other, []byte("data"), agent.SignatureFlagRsaSha256)
	assert.Error(t, err)
}

func TestKeyAgentIsReadOnly(t *testing.T) {
	key, public := generateKey(t, "ed25519", "")
	keys, err := newKeyAgent(key)
	require.NoError(t, err)
	client := agentClient(t, keys)
	_, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	assert.Error(t, client.Add(agent.AddedKey{PrivateKey: private}))
	assert.Error(t, client.Remove(public))
	assert.Error(t, client.RemoveAll())
	assert.Error(t, client.Lock([]byte("x")))
	listed, err := client.List()
	require.NoError(t, err)
	assert.Len(t, listed, 1)
}
