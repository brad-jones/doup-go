//go:build windows

package src

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// agentPlatform holds what the agent needs on Windows alone.
type agentPlatform struct {
	// sshConfig is the ssh_config naming the pipe.
	sshConfig string
}

// listen serves the agent on a randomly named pipe only the current user may open. Windows' OpenSSH can't reach a
// unix socket, & the MSYS shell that runs GIT_SSH_COMMAND mangles a `\\.\pipe\...` path given via the environment or
// arguments, so the pipe is named in an ssh_config instead.
func (a *sshAgent) listen() error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	pipe := `\\.\pipe\doup-ssh-agent-` + strings.ToLower(rand.Text())
	config := &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")"}
	listener, err := winio.ListenPipe(pipe, config)
	if err != nil {
		return err
	}
	a.listener = listener

	a.sshConfig = filepath.Join(a.dir, "ssh_config")
	// ssh reads `\\` in its config as one escaped backslash, which would break the `\\.\pipe\` prefix.
	line := "IdentityAgent " + strings.ReplaceAll(pipe, `\`, `\\`) + "\n"
	if err := os.WriteFile(a.sshConfig, []byte(line), 0o600); err != nil {
		_ = listener.Close()
		return err
	}
	return nil
}

// sshProgram is Windows' own OpenSSH, as the MSYS ssh bundled with Git for Windows can't reach named pipes.
func sshProgram() (string, error) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	path := filepath.Join(root, "System32", "OpenSSH", "ssh.exe")
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return "", &SSHNotFoundError{Path: path}
	}
	return path, nil
}

func (a *sshAgent) agentArgs() []string { return []string{"-F", a.sshConfig} }

func (a *sshAgent) agentEnv() []string { return nil }
