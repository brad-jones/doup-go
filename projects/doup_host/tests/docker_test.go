package tests

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	douphost "github.com/brad-jones/doup-go/projects/doup_host"
	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

// run has the probe run script in a container, during an apply-updates of the dependency `a`, returning what it
// printed (kept in the workspace's run.stdout) or the call's error.
func run(t *testing.T, probe *douphost.EcosystemPlugin, ws, script string) (string, error) {
	t.Helper()
	registry := image
	err := probe.ApplyUpdates(
		t.Context(),
		ws,
		douphost.Dependency{Name: "a", Registry: &registry, CurrentVersion: script},
		"2",
	)
	if err != nil {
		return "", err
	}
	stdout, err := os.ReadFile(filepath.Join(ws, "run.stdout"))
	require.NoError(t, err)
	return string(stdout), nil
}

// runFailure is the cause of a run that failed.
func runFailure(t *testing.T, err error) string {
	t.Helper()
	var guest *douphost.GuestCallError
	require.ErrorAs(t, err, &guest)
	assert.Equal(t, douphost.ErrorKindContainer, guest.Err.Kind)
	require.Len(t, guest.Err.Causes, 1)
	return guest.Err.Causes[0]
}

func TestContainersRunAgainstTheGuestsDirs(t *testing.T) {
	engine := connect(t)
	eachFlavour(t, func(t *testing.T, f flavour) {
		probe := newHarness(t, engine).ecosystem(t, f, nil, nil)
		ws := workspace(t)

		stdout, err := run(t, probe, ws, `echo "$GREETING from $(pwd)" | tee out.txt`)
		require.NoError(t, err)
		assert.Equal(t, "hello from /workspace\n", stdout)
		out := filepath.Join(ws, "out.txt")
		written, err := os.ReadFile(out)
		require.NoError(t, err)
		assert.Equal(t, "hello from /workspace\n", string(written))
		if runtime.GOOS != "windows" {
			dir, file := stat(t, ws), stat(t, out)
			assert.Equal(t, [2]uint32{dir.Uid, dir.Gid}, [2]uint32{file.Uid, file.Gid}, "owned by the workspace's owner")
		}

		// /container-init is read-only in containers.
		_, err = run(t, probe, ws, "touch /container-init/new")
		assert.Contains(t, runFailure(t, err), "exited: code=Some(1)")

		// The cache is writable & lasts as long as the plugin.
		_, err = run(t, probe, ws, "echo cached > /container-cache/hit")
		require.NoError(t, err)
		stdout, err = run(t, probe, ws, "cat /container-cache/hit")
		require.NoError(t, err)
		assert.Equal(t, "cached\n", stdout)

		// Without a network, there's none at all.
		stdout, err = run(t, probe, ws, "wget -T 3 -q -O- http://1.1.1.1/ >/dev/null 2>&1 || echo offline")
		require.NoError(t, err)
		assert.Equal(t, "offline\n", stdout)
	})
}

func TestAFailedCommandIsAnExit(t *testing.T) {
	engine := connect(t)
	eachFlavour(t, func(t *testing.T, f flavour) {
		probe := newHarness(t, engine).ecosystem(t, f, nil, nil)
		_, err := run(t, probe, workspace(t), "echo out; echo oops >&2; exit 3")
		cause := runFailure(t, err)
		assert.Contains(t, cause, "exited: code=Some(3)")
		assert.Contains(t, cause, "stdout=out")
		assert.Contains(t, cause, "stderr=oops")
	})
}

// Needs the proxy's image: `task test:integration` builds it & sets DOUP_TEST_PROXY_IMAGE.
func TestProxiedContainersOnlyReachTheNetworkThroughTheirProxy(t *testing.T) {
	proxyImage := os.Getenv("DOUP_TEST_PROXY_IMAGE")
	if proxyImage == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("DOUP_TEST_PROXY_IMAGE is unset")
		}
		t.Skip("DOUP_TEST_PROXY_IMAGE is unset, see `task test:integration`")
	}
	engine := connect(t)
	cache := doupproxy.DefaultCacheOptions()
	settings := douphost.NewProxySettings(douphost.ProxyOptions{Image: proxyImage, Cache: &cache, CacheDir: t.TempDir()})
	plugin := &doupconfig.ResolvedPlugin{
		Plugin: doupconfig.DoupRepoPlugin{Use: "probe"},
		Network: doupconfig.NetworkAccess{
			Mode:  doupconfig.NetworkProxied,
			Proxy: &doupconfig.ResolvedNetwork{Allow: []string{"allowed.example"}, Cache: true},
		},
	}
	network, err := douphost.NewPluginNetwork("probe", plugin, settings)
	require.NoError(t, err)

	eachFlavour(t, func(t *testing.T, f flavour) {
		probe := newHarness(t, engine).ecosystem(t, f, nil, network)
		stdout, err := run(t, probe, workspace(t), "head -1 $SSL_CERT_FILE; echo $HTTP_PROXY; "+
			"wget -q -O- http://denied.example/ 2>&1; "+
			"env -u http_proxy -u HTTP_PROXY wget -T 3 -q -O- http://1.1.1.1/ >/dev/null 2>&1 || echo direct-failed")
		require.NoError(t, err)
		assert.Contains(t, stdout, "-----BEGIN CERTIFICATE-----")
		assert.Contains(t, stdout, "http://"+doupproxy.ProxyAlias+":3128")
		assert.Contains(t, stdout, "403")
		assert.Contains(t, stdout, "direct-failed")
	})
}

func stat(t *testing.T, path string) *syscall.Stat_t {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Sys().(*syscall.Stat_t)
}
