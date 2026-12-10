//go:build !windows

package src

import (
	"net"
	"path/filepath"
)

// agentPlatform holds what the agent needs on this platform alone.
type agentPlatform struct {
	// socket is the unix socket's path.
	socket string
}

// listen serves the agent on a unix socket in its owner-only dir.
func (a *sshAgent) listen() error {
	a.socket = filepath.Join(a.dir, "agent.sock")
	listener, err := net.Listen("unix", a.socket)
	if err != nil {
		return err
	}
	a.listener = listener
	return nil
}

func sshProgram() (string, error) { return "ssh", nil }

func (a *sshAgent) agentArgs() []string { return []string{"-o", "IdentityAgent=SSH_AUTH_SOCK"} }

func (a *sshAgent) agentEnv() []string { return []string{"SSH_AUTH_SOCK=" + a.socket} }
