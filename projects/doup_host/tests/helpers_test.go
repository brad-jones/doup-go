package tests

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
	douphost "github.com/brad-jones/doup-go/projects/doup_host"
	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

// image is what the probes run in containers, small & with a shell & wget.
const image = "docker.io/library/busybox:stable"

// placeholder is what the probes see instead of a secret.
const placeholder = "doup_0123456789abcdef0123456789abcdef01234567"

// flavour is a pair of probes built for one WASI, see fixtures/README.md.
type flavour struct {
	name      string
	ecosystem string
	platform  string
}

// flavours are the probes of each WASI the host supports: TinyGo for 0.2 & Rust for 0.3.
var flavours = []flavour{
	{name: "p2", ecosystem: "ecosystem-p2", platform: "platform-p2"},
	{name: "p3", ecosystem: "ecosystem-p3", platform: "platform-p3"},
}

// eachFlavour runs test once per flavour, as a subtest.
func eachFlavour(t *testing.T, test func(t *testing.T, f flavour)) {
	for _, f := range flavours {
		t.Run(f.name, func(t *testing.T) { test(t, f) })
	}
}

// fixture is the path of a built probe, see fixtures/README.md.
func fixture(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("fixtures", "bin", name+".wasm"))
	require.NoError(t, err)
	require.FileExists(t, path, "build the fixtures with `task build:host:fixtures`")
	return path
}

// output is a goroutine safe buffer, plugins write to stdout & stderr concurrently.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// harness is a Host closed once the test is done, with its plugins' stdout & stderr.
type harness struct {
	host   *douphost.Host
	stdout *output
	stderr *output
}

func newHarness(t *testing.T, engine *doupcontainer.Engine) *harness {
	h := &harness{stdout: &output{}, stderr: &output{}}
	h.host = douphost.New(t.Context(), douphost.Options{Containers: engine, Stdout: h.stdout, Stderr: h.stderr})
	t.Cleanup(func() { require.NoError(t, h.host.Close(context.Background())) })
	return h
}

// ecosystem loads the ecosystem probe of f, configured with with, closed once the test is done.
func (h *harness) ecosystem(
	t *testing.T,
	f flavour,
	with map[string]any,
	network *douphost.PluginNetwork,
) *douphost.EcosystemPlugin {
	t.Helper()
	plugin := doupconfig.DoupRepoPlugin{Use: fixture(t, f.ecosystem), With: with}
	loaded, err := h.host.LoadEcosystemPlugin(t.Context(), plugin, douphost.NewModuleResolver(nil), network)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, loaded.Close(context.Background())) })
	return loaded
}

// platform loads the platform probe of f, closed once the test is done.
func (h *harness) platform(t *testing.T, f flavour, network *douphost.PluginNetwork) *douphost.PlatformPlugin {
	t.Helper()
	plugin := doupconfig.DoupRepoPlugin{Use: fixture(t, f.platform)}
	loaded, err := h.host.LoadPlatformPlugin(t.Context(), plugin, douphost.NewModuleResolver(nil), network)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, loaded.Close(context.Background())) })
	return loaded
}

// network is a plugin's network of mode, proxied ones allowing allow & with the secret `token`, whose placeholder is
// placeholder & value `real`, usable with 127.0.0.1.
func network(t *testing.T, mode doupconfig.NetworkMode, allow ...string) *douphost.PluginNetwork {
	t.Helper()
	plugin := &doupconfig.ResolvedPlugin{
		Plugin: doupconfig.DoupRepoPlugin{Use: "probe"},
		Secrets: []doupproxy.SessionSecret{{
			Name:        "token",
			Placeholder: placeholder,
			Hosts:       []string{"127.0.0.1"},
			Source:      doupproxy.SecretSource{Value: "real"},
		}},
		Network: doupconfig.NetworkAccess{Mode: mode, Proxy: &doupconfig.ResolvedNetwork{Allow: allow}},
	}
	settings := douphost.NewProxySettings(douphost.ProxyOptions{})
	result, err := douphost.NewPluginNetwork("probe", plugin, settings)
	require.NoError(t, err)
	return result
}

// workspace is a temp dir holding deps.txt, `name=version` per line.
func workspace(t *testing.T, deps ...string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "deps.txt"), []byte(strings.Join(deps, "\n")), 0o644))
	return dir
}

// connect is a docker Engine closed once the test is done, skipping the test without a docker daemon (outside CI).
func connect(t *testing.T) *doupcontainer.Engine {
	t.Helper()
	engine, err := doupcontainer.Connect(t.Context(), doupcontainer.Options{
		Reaper: doupcontainer.ReaperOptions{Disabled: true},
	})
	var unreachable *doupcontainer.DaemonUnreachableError
	if errors.As(err, &unreachable) {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, engine.Close(context.Background()))
		filter := "label=" + doupcontainer.SessionLabel + "=" + engine.Session()
		require.Empty(t, docker(t, "ps", "-aq", "--filter", filter), "containers left behind")
		require.Empty(t, docker(t, "network", "ls", "-q", "--filter", filter), "networks left behind")
	})
	return engine
}

// docker runs the docker CLI, returning the words it printed.
func docker(t *testing.T, args ...string) []string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	require.NoError(t, err, "docker %s: %s", strings.Join(args, " "), out)
	return strings.Fields(string(out))
}
