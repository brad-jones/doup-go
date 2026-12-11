package src

import (
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpecValidate(t *testing.T) {
	valid := Spec{Image: "busybox"}
	require.NoError(t, valid.validate())

	for name, spec := range map[string]Spec{
		"no image":         {},
		"env without =":    {Image: "busybox", Env: []string{"FOO"}},
		"env without key":  {Image: "busybox", Env: []string{"=foo"}},
		"relative source":  {Image: "busybox", Mounts: []Mount{{Source: "rel", Target: "/x"}}},
		"relative target":  {Image: "busybox", Mounts: []Mount{{Source: t.TempDir(), Target: "x"}}},
		"relative workdir": {Image: "busybox", WorkingDir: "work"},
		"unknown network":  {Image: "busybox", Network: Network(7)},
	} {
		t.Run(name, func(t *testing.T) {
			var invalid *InvalidSpecError
			require.ErrorAs(t, spec.validate(), &invalid)
		})
	}
}

func TestDedupeEnvKeepsTheLastValueAtTheFirstPosition(t *testing.T) {
	assert.Nil(t, dedupeEnv(nil))
	assert.Equal(t,
		[]string{"A=3", "B=2", "C=x=y"},
		dedupeEnv([]string{"A=1", "B=2", "A=3", "C=x=y"}),
	)
}

func TestCreateOptions(t *testing.T) {
	spec := &Spec{
		Image:      "busybox:stable",
		Entrypoint: []string{"sh"},
		Command:    []string{"-c", "true"},
		Env:        []string{"A=1", "A=2"},
		WorkingDir: "/workspace",
		User:       "1000:1000",
		Mounts: []Mount{
			{Source: "/host/work", Target: "/workspace"},
			{Source: "/host/init", Target: "/init", ReadOnly: true},
		},
		Hardened: true,
	}

	t.Run("a job", func(t *testing.T) {
		options := createOptions(spec, placement{session: "s1", role: roleJob, networkMode: "none"})
		config, host := options.Config, options.HostConfig
		assert.Equal(t, "busybox:stable", config.Image)
		assert.Equal(t, []string{"sh"}, config.Entrypoint)
		assert.Equal(t, []string{"-c", "true"}, config.Cmd)
		assert.Equal(t, []string{"A=2"}, config.Env)
		assert.Equal(t, "/workspace", config.WorkingDir)
		assert.Equal(t, "1000:1000", config.User)
		assert.Equal(t, map[string]string{ManagedLabel: "true", SessionLabel: "s1", roleLabel: roleJob}, config.Labels)
		assert.False(t, config.OpenStdin)
		assert.Equal(t, container.NetworkMode("none"), host.NetworkMode)
		assert.Equal(t, []mount.Mount{
			{Type: mount.TypeBind, Source: "/host/work", Target: "/workspace"},
			{Type: mount.TypeBind, Source: "/host/init", Target: "/init", ReadOnly: true},
		}, host.Mounts)
		assert.Equal(t, []string{"ALL"}, host.CapDrop)
		assert.Equal(t, []string{"no-new-privileges"}, host.SecurityOpt)
		assert.True(t, host.ReadonlyRootfs)
		assert.Nil(t, options.NetworkingConfig)
	})

	t.Run("a gateway", func(t *testing.T) {
		options := createOptions(&Spec{Image: "proxy"}, placement{
			session: "s1", role: roleGateway, networkMode: "doup-abc", aliases: []string{"doup-proxy"}, stdin: true,
		})
		config, host := options.Config, options.HostConfig
		assert.True(t, config.OpenStdin && config.AttachStdin && config.StdinOnce)
		assert.Equal(t, container.NetworkMode("doup-abc"), host.NetworkMode)
		assert.Empty(t, host.CapDrop)
		assert.False(t, host.ReadonlyRootfs)
		require.NotNil(t, options.NetworkingConfig)
		assert.Equal(t, []string{"doup-proxy"}, options.NetworkingConfig.EndpointsConfig["doup-abc"].Aliases)
	})
}

func TestSupportsSandboxes(t *testing.T) {
	for version, supported := range map[string]bool{
		"29.10.1": true, "28.0.0": true, "27.5.1": false, "5.4.0": false, "": false, "dev": false,
	} {
		assert.Equal(t, supported, supportsSandboxes(version), version)
	}
}

func TestExitErrorMessage(t *testing.T) {
	err := &ExitError{Image: "busybox", Command: []string{"sh", "-c", "exit 3"}, Result: &Result{ExitCode: 3}}
	assert.Equal(t, "`sh -c exit 3` in busybox exited with code 3", err.Error())
	err = &ExitError{Image: "busybox", Result: &Result{ExitCode: 1}}
	assert.Equal(t, "the default command in busybox exited with code 1", err.Error())
}
