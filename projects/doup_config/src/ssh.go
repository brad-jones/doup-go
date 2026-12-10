package src

import (
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
)

const openSSHKeyType = "OPENSSH PRIVATE KEY"

// readKey reads the key file at keyPath, returning the path it was found at and its contents.
//
// A relative keyPath is looked for in baseDir (the config file's dir) first, then in the current dir. Only a missing
// file moves on to the next place; any other error is returned.
func readKey(keyPath, baseDir string) (string, string, error) {
	var searched []string
	if baseDir != "" && !filepath.IsAbs(keyPath) {
		searched = append(searched, filepath.Join(baseDir, keyPath))
	}
	if len(searched) == 0 || searched[0] != keyPath {
		searched = append(searched, keyPath)
	}

	for _, path := range searched {
		data, err := os.ReadFile(path)
		if err == nil {
			return path, string(data), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", "", fmt.Errorf("read key %q: %w", path, err)
		}
	}
	return "", "", &SSHKeyNotFoundError{Path: keyPath, Searched: searched}
}

// validateOpenSSHKey checks text is an OpenSSH private key that isn't protected by a passphrase. path is where the
// key was read from, if anywhere, and is only used to describe any error.
func validateOpenSSHKey(text, path string) error {
	block, _ := pem.Decode([]byte(text))
	if block == nil || block.Type != openSSHKeyType {
		return &InvalidSSHKeyError{Path: path, Err: errors.New("it is not in OpenSSH format")}
	}
	_, err := ssh.ParseRawPrivateKey([]byte(text))
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		return &EncryptedSSHKeyError{Path: path}
	}
	if err != nil {
		return &InvalidSSHKeyError{Path: path, Err: err}
	}
	return nil
}
