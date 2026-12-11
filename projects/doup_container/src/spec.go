package src

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// Network is how a container run with Engine.Run reaches the network.
type Network int

const (
	// NetworkNone is no network at all, the zero value so a Spec is offline unless it says otherwise.
	NetworkNone Network = iota

	// NetworkDirect is the daemon's default network, with unrestricted access to the internet (& likely the host).
	NetworkDirect
)

func (n Network) String() string {
	switch n {
	case NetworkNone:
		return "none"
	case NetworkDirect:
		return "direct"
	default:
		return fmt.Sprintf("Network(%d)", int(n))
	}
}

// Stream is one of a container's output streams.
type Stream int

const (
	Stdout Stream = iota + 1
	Stderr
)

func (s Stream) String() string {
	switch s {
	case Stdout:
		return "stdout"
	case Stderr:
		return "stderr"
	default:
		return fmt.Sprintf("Stream(%d)", int(s))
	}
}

// Mount binds a host path into a container.
type Mount struct {
	// Source is the absolute path on the host, it must exist.
	Source string
	// Target is the absolute path inside the container.
	Target string
	// ReadOnly stops the container writing to it.
	ReadOnly bool
}

// Spec describes a container.
type Spec struct {
	// Image to run, eg: "docker.io/library/busybox:stable". The tag defaults to `latest`. Pulled when it's missing.
	Image string

	// Entrypoint overrides the image's entrypoint when not empty.
	Entrypoint []string

	// Command is the argv given to the entrypoint, the image's default command when empty. There's no implicit shell.
	Command []string

	// Env holds extra environment variables as `KEY=value`. When a key is repeated the last one wins, so appending to
	// a caller's Env forces a value.
	Env []string

	// WorkingDir is the command's working directory, the image's default when empty.
	WorkingDir string

	// User to run as, `uid[:gid]` or a name known to the image, the image's default when empty. See OwnerOf.
	User string

	// Mounts are the host paths bound into the container.
	Mounts []Mount

	// Network is ignored by Sandbox.Run & for a sandbox's gateway, whose networks are set by the sandbox.
	Network Network

	// Hardened drops every capability, forbids gaining privileges & makes the root filesystem read-only.
	Hardened bool

	// Output, when set, is called with every line the container writes, as it's written. For a sandbox's gateway it
	// only gets stderr, stdout is read through Sandbox.Stdout. It's called from one goroutine per container.
	Output func(stream Stream, line string)
}

// validate checks what the daemon would otherwise reject with a less helpful message, or not at all.
func (s *Spec) validate() error {
	if strings.TrimSpace(s.Image) == "" {
		return &InvalidSpecError{Reason: "an image must be given"}
	}
	for _, env := range s.Env {
		if key, _, ok := strings.Cut(env, "="); !ok || key == "" {
			return &InvalidSpecError{Reason: fmt.Sprintf("env %q is not KEY=value", env)}
		}
	}
	for _, m := range s.Mounts {
		if !filepath.IsAbs(m.Source) {
			return &InvalidSpecError{Reason: fmt.Sprintf("mount source %q is not an absolute path", m.Source)}
		}
		if !path.IsAbs(m.Target) {
			return &InvalidSpecError{Reason: fmt.Sprintf("mount target %q is not an absolute path", m.Target)}
		}
	}
	if s.WorkingDir != "" && !path.IsAbs(s.WorkingDir) {
		return &InvalidSpecError{Reason: fmt.Sprintf("working dir %q is not an absolute path", s.WorkingDir)}
	}
	if s.Network != NetworkNone && s.Network != NetworkDirect {
		return &InvalidSpecError{Reason: "unknown network " + s.Network.String()}
	}
	return nil
}

// dedupeEnv keeps the last value of every key, at the position the key first appeared.
func dedupeEnv(env []string) []string {
	if len(env) == 0 {
		return nil
	}
	index := make(map[string]int, len(env))
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if i, ok := index[key]; ok {
			out[i] = entry
			continue
		}
		index[key] = len(out)
		out = append(out, entry)
	}
	return out
}

// placement is where a container goes on the daemon, decided by Engine.Run, NewSandbox or Sandbox.Run.
type placement struct {
	session string
	role    string
	// networkMode is "none", "bridge" or a network's name.
	networkMode string
	// aliases on networkMode, only for a user defined network.
	aliases []string
	// stdin is kept open & attached.
	stdin bool
}

// createOptions translates a (valid) spec into what the daemon is asked to create.
func createOptions(spec *Spec, p placement) client.ContainerCreateOptions {
	config := &container.Config{
		Image:        spec.Image,
		Entrypoint:   spec.Entrypoint,
		Cmd:          spec.Command,
		Env:          dedupeEnv(spec.Env),
		WorkingDir:   spec.WorkingDir,
		User:         spec.User,
		Labels:       labels(p.session, p.role),
		AttachStdout: true,
		AttachStderr: true,
		AttachStdin:  p.stdin,
		OpenStdin:    p.stdin,
		StdinOnce:    p.stdin,
	}
	hostConfig := &container.HostConfig{NetworkMode: container.NetworkMode(p.networkMode)}
	for _, m := range spec.Mounts {
		hostConfig.Mounts = append(hostConfig.Mounts, mount.Mount{
			Type:     mount.TypeBind,
			Source:   m.Source,
			Target:   m.Target,
			ReadOnly: m.ReadOnly,
		})
	}
	if spec.Hardened {
		hostConfig.CapDrop = []string{"ALL"}
		hostConfig.SecurityOpt = []string{"no-new-privileges"}
		hostConfig.ReadonlyRootfs = true
	}
	var networking *network.NetworkingConfig
	if len(p.aliases) > 0 {
		networking = &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			p.networkMode: {Aliases: p.aliases},
		}}
	}
	return client.ContainerCreateOptions{Config: config, HostConfig: hostConfig, NetworkingConfig: networking}
}

// networkMode of a container run directly by an Engine.
func (n Network) networkMode() string {
	if n == NetworkDirect {
		return "bridge"
	}
	return "none"
}
