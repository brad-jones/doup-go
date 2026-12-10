package tests

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	doupgit "github.com/brad-jones/doup-go/projects/doup_git"
)

// generateKey is a fresh Ed25519 OpenSSH private key, encrypted if passphrase is set.
func generateKey(t *testing.T, passphrase string) string {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(private, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte(passphrase))
	}
	require.NoError(t, err)
	return string(pem.EncodeToMemory(block))
}

func TestSSHAgentLeavesNothingBehind(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs an ssh client")
	}
	dest := filepath.Join(t.TempDir(), "clone")
	tmp := isolateTempDir(t)
	_, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{
		URL:         "ssh://git@127.0.0.1:1/a/b.git",
		Destination: dest,
		Auth:        doupgit.SSHAuth{Key: generateKey(t, "")},
	})
	var unreachable *doupgit.RemoteUnreachableError
	require.ErrorAs(t, err, &unreachable)
	assertEmptyDir(t, tmp)
	assert.False(t, exists(dest))
}

func TestRejectsUnusableSSHKeysUpFront(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "clone")
	tmp := isolateTempDir(t)
	clone := func(key string) error {
		_, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{
			URL: "git@github.com:a/b.git", Destination: dest, Auth: doupgit.SSHAuth{Key: key},
		})
		return err
	}
	assert.ErrorIs(t, clone(generateKey(t, "hunter2")), doupgit.ErrEncryptedSSHKey)
	var invalid *doupgit.InvalidSSHKeyError
	assert.ErrorAs(t, clone("not a key"), &invalid)
	assertEmptyDir(t, tmp)
}

const sshSkipped = "set DOUP_TEST_SSH_URL & DOUP_TEST_SSH_KEY (eg: in .env, loaded by `task`) to run"

// TestClonesOverSSHWithAnInMemoryKey needs a private repo & a read-only deploy key for it, which only CI & opted-in
// devs have.
func TestClonesOverSSHWithAnInMemoryKey(t *testing.T) {
	url, key := os.Getenv("DOUP_TEST_SSH_URL"), os.Getenv("DOUP_TEST_SSH_KEY")
	if url == "" || key == "" {
		if os.Getenv("CI") != "" {
			t.Fatal(sshSkipped)
		}
		t.Skip(sshSkipped)
	}
	dest := filepath.Join(t.TempDir(), "clone")
	repo, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{
		URL: url, Destination: dest, Depth: 1, Auth: doupgit.SSHAuth{Key: key},
	})
	require.NoError(t, err)
	assert.True(t, exists(filepath.Join(dest, "README.md")))
	// The key is only held in memory, so this proves the clone's auth is reused.
	heads, err := repo.RemoteHeads(context.Background())
	require.NoError(t, err)
	assert.NotEmpty(t, heads.DefaultBranch)
	assert.NotEmpty(t, heads.Branches())
	assert.Equal(t, doupgit.BranchStatus{}, status(t, repo, heads.DefaultBranch))
}
