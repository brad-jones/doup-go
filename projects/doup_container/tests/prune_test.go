package tests

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
)

func TestPruneRemovesSessionsWithoutALiveReaper(t *testing.T) {
	// An engine that "crashed" without a reaper, one whose reaper is still watching & the one pruning.
	abandoned := connect(t, noReaper)
	reaped := connect(t, doupcontainer.Options{})
	pruning := connect(t, noReaper)
	for _, engine := range []*doupcontainer.Engine{abandoned, reaped, pruning} {
		newSandbox(t, engine, "1")
	}
	require.NoError(t, reaped.WaitReaper(timeout(t, 5*time.Minute)))
	abandonedContainers, abandonedNetworks := leftovers(t, abandoned.Session())

	report, err := pruning.Prune(t.Context())
	require.NoError(t, err)
	assert.Subset(t, report.Containers, abandonedContainers)
	assert.Len(t, report.Networks, len(abandonedNetworks))
	assertNothingLeft(t, abandoned.Session())
	for _, engine := range []*doupcontainer.Engine{reaped, pruning} {
		containers, networks := leftovers(t, engine.Session())
		assert.Len(t, containers, 1, "a gateway was pruned")
		assert.Len(t, networks, 1, "a network was pruned")
	}
}
