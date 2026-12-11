package src

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/moby/moby/client"
)

// minSandboxEngine is the first Docker Engine with isolated bridge gateways, which keep a sandbox off the host.
const minSandboxEngine = 28

// checkSandboxSupport fails with an *EngineTooOldError when the daemon can't isolate sandboxes. A success is
// remembered, a failure is checked again next time.
func (e *Engine) checkSandboxSupport(ctx context.Context) error {
	e.sandboxes.mu.Lock()
	defer e.sandboxes.mu.Unlock()
	if e.sandboxes.supported {
		return nil
	}
	version, err := e.client.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		return fmt.Errorf("get the docker version: %w", err)
	}
	if !supportsSandboxes(version.Version) {
		return &EngineTooOldError{Version: version.Version, Minimum: minSandboxEngine}
	}
	e.sandboxes.supported = true
	return nil
}

// supportsSandboxes reports whether a Docker Engine version (eg: "29.1.0") has isolated bridge gateways.
func supportsSandboxes(version string) bool {
	major, _, _ := strings.Cut(version, ".")
	n, err := strconv.Atoi(major)
	return err == nil && n >= minSandboxEngine
}
