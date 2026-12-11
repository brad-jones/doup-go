package src

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConcurrentCallsShareOneAndOnlyCancelItOnceEveryCallerGivesUp(t *testing.T) {
	client := NewClient(Options{})
	release := make(chan struct{})
	var calls atomic.Int32
	cancelled := make(chan struct{})
	fn := func(ctx context.Context) (string, uint64, error) {
		calls.Add(1)
		select {
		case <-release:
			return "path", 1, nil
		case <-ctx.Done():
			close(cancelled)
			return "", 0, ctx.Err()
		}
	}

	// Two callers share a call, the first giving up doesn't cancel it for the second.
	quitter, quit := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		_, _, err := client.shared(quitter, "key", fn)
		assert.ErrorIs(t, err, context.Canceled)
	})
	var path string
	wg.Go(func() {
		var err error
		path, _, err = client.shared(t.Context(), "key", fn)
		assert.NoError(t, err)
	})
	require.Eventually(t, func() bool {
		client.mu.Lock()
		defer client.mu.Unlock()
		return client.downloads["key"] != nil && client.downloads["key"].waiters == 2
	}, timeout, tick)
	quit()
	require.Eventually(t, func() bool {
		client.mu.Lock()
		defer client.mu.Unlock()
		return client.downloads["key"].waiters == 1
	}, timeout, tick)
	close(release)
	wg.Wait()
	assert.Equal(t, "path", path)
	assert.Equal(t, int32(1), calls.Load())

	// A call nobody waits for any more is cancelled.
	release = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := client.shared(ctx, "other", fn)
	require.ErrorIs(t, err, context.Canceled)
	select {
	case <-cancelled:
	case <-time.After(timeout):
		t.Fatal("the call wasn't cancelled")
	}
}

const (
	timeout = 5 * time.Second
	tick    = time.Millisecond
)
