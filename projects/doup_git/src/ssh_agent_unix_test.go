//go:build !windows

package src

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSSHAuthOnlyOffersTheAgentsKey(t *testing.T) {
	agent := &sshAgent{publicKey: "/tmp/a b/id.pub", agentPlatform: agentPlatform{socket: "/tmp/a b/agent.sock"}}
	inv, err := remoteInvocation(&ClonedRepo{path: "/tmp/b", url: "git@github.com:a/b.git"}, agent, "fetch")
	require.NoError(t, err)

	command, _ := envValue(inv, "GIT_SSH_COMMAND")
	assert.Equal(t, "ssh -o IdentityAgent=SSH_AUTH_SOCK -o IdentitiesOnly=yes -o ControlPath=none "+
		"-i '/tmp/a b/id.pub' -o BatchMode=yes -o StrictHostKeyChecking=accept-new", command)
	socket, _ := envValue(inv, "SSH_AUTH_SOCK")
	assert.Equal(t, "/tmp/a b/agent.sock", socket)
	variant, _ := envValue(inv, "GIT_SSH_VARIANT")
	assert.Equal(t, "ssh", variant)
	_, hasHeader := envValue(inv, "GIT_CONFIG_COUNT")
	assert.False(t, hasHeader)
}
