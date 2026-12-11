package tests

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	douphost "github.com/brad-jones/doup-go/projects/doup_host"
)

func content(title string) douphost.PullRequestContent {
	return douphost.PullRequestContent{BaseBranch: "main", Title: title, Version: "1.2.3", Fingerprint: "f"}
}

func TestPlatformCallsSharePooledInstances(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		probe := h.platform(t, f, nil)

		// The probe numbers its pull requests by the calls its instance has had.
		pr, err := probe.CreatePR(t.Context(), "doup/a", content("a"))
		require.NoError(t, err)
		assert.Equal(t, douphost.PullRequest{
			Number: 1, URL: "calls:1", HeadBranch: "doup/a", BaseBranch: "main", Version: "1.2.3", Fingerprint: "f",
		}, pr)

		// A guest's error leaves its instance healthy.
		_, err = probe.UpdatePR(t.Context(), 1, content("fail"))
		var guest *douphost.GuestCallError
		require.ErrorAs(t, err, &guest)
		assert.Equal(t, "update-pr", guest.Export)
		pr, err = probe.UpdatePR(t.Context(), 1, content("a"))
		require.NoError(t, err)
		assert.Equal(t, "calls:3", pr.URL)

		// A trap throws it away.
		_, err = probe.CreatePR(t.Context(), "doup/a", content("trap"))
		var trap *douphost.TrapError
		require.ErrorAs(t, err, &trap)
		pr, err = probe.CreatePR(t.Context(), "doup/a", content("a"))
		require.NoError(t, err)
		assert.Equal(t, "calls:1", pr.URL)
	})
}

func TestConcurrentCallsGetInstancesOfTheirOwn(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		probe := h.platform(t, f, nil)

		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for range 8 {
			wg.Go(func() {
				_, err := probe.CreatePR(t.Context(), "doup/a", content("a"))
				errs <- err
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
	})
}

func TestTheRestOfThePlatformWorld(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		probe := h.platform(t, f, nil)

		comment := "superseded"
		pr, err := probe.ClosePR(t.Context(), 7, &comment)
		require.NoError(t, err)
		assert.Equal(t, int64(7), pr.Number)
		assert.Equal(t, "superseded", pr.URL)

		open, err := probe.ListOpenPRs(t.Context(), "doup/")
		require.NoError(t, err)
		require.Len(t, open, 1)
		assert.Equal(t, "doup/one", open[0].HeadBranch)

		closed, err := probe.ListClosedPRs(t.Context(), []string{"doup/a", "doup/b"})
		require.NoError(t, err)
		require.Len(t, closed, 2)
		assert.Equal(t, "doup/b", closed[1].HeadBranch)

		_, err = probe.InspectBranches(t.Context(), "doup/")
		assert.True(t, douphost.IsUnsupported(err), "%v", err)
	})
}

func TestEveryPlatformCallMayUseTheNetwork(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(server.Close)

	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		pr, err := h.platform(t, f, network(t, doupconfig.NetworkDirect)).
			CreatePR(t.Context(), "doup/a", douphost.PullRequestContent{Title: "http", Body: server.URL + "/"})
		require.NoError(t, err)
		assert.Equal(t, "status:418", pr.URL)

		_, err = h.platform(t, f, nil).
			CreatePR(t.Context(), "doup/a", douphost.PullRequestContent{Title: "http", Body: server.URL + "/"})
		var guest *douphost.GuestCallError
		require.ErrorAs(t, err, &guest)
		assert.Equal(t, douphost.ErrorKindHTTP, guest.Err.Kind)
	})
}
