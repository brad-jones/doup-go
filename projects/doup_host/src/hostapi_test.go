package src

import (
	"context"
	"testing"

	"github.com/samyfodil/wazy/component/witgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	synchostapi "github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin-sync/v0.1.0/host-api"
	hostapi "github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin/v0.1.0/host-api"
)

func TestRunsArePermittedOnlyOnceGrantedWithAPolicy(t *testing.T) {
	gate := &gate{}
	api := syncHostAPI{newHostAPI(gate, &containerPolicy{plugin: "test"})}

	result, err := api.Run(t.Context(), synchostapi.RunRequest{Image: "busybox", Command: []string{"true"}})
	require.NoError(t, err)
	require.True(t, result.IsErr)
	assert.Equal(t, synchostapi.RunErrorCaseNotPermitted, result.Err.Case)

	gate.grant()
	result, err = api.Run(t.Context(), synchostapi.RunRequest{Image: "busybox", Command: []string{"true"}})
	require.NoError(t, err)
	message, ok := result.Err.Runtime()
	require.True(t, ok, "%+v", result)
	assert.Contains(t, message, "no container engine")

	api.containers = nil
	result, err = api.Run(t.Context(), synchostapi.RunRequest{Image: "busybox", Command: []string{"true"}})
	require.NoError(t, err)
	assert.Equal(t, synchostapi.RunErrorCaseNotPermitted, result.Err.Case)
}

func TestRunResultsConvertForWASI02Guests(t *testing.T) {
	code := int64(2)
	for _, tc := range []struct {
		name string
		in   runResult
		want witgo.Result[synchostapi.RunOutput, synchostapi.RunError]
	}{
		{
			name: "ok",
			in:   runResult{Ok: hostapi.RunOutput{Stdout: "o", Stderr: "e"}},
			want: witgo.Result[synchostapi.RunOutput, synchostapi.RunError]{Ok: synchostapi.RunOutput{Stdout: "o", Stderr: "e"}},
		},
		{
			name: "not permitted",
			in:   runFailed(hostapi.RunErrorNotPermitted()),
			want: witgo.Result[synchostapi.RunOutput, synchostapi.RunError]{Err: synchostapi.RunErrorNotPermitted(), IsErr: true},
		},
		{
			name: "invalid request",
			in:   runFailed(hostapi.RunErrorInvalidRequest("bad")),
			want: witgo.Result[synchostapi.RunOutput, synchostapi.RunError]{
				Err: synchostapi.RunErrorInvalidRequest("bad"), IsErr: true,
			},
		},
		{
			name: "runtime",
			in:   runFailed(hostapi.RunErrorRuntime("down")),
			want: witgo.Result[synchostapi.RunOutput, synchostapi.RunError]{Err: synchostapi.RunErrorRuntime("down"), IsErr: true},
		},
		{
			name: "exited",
			in:   runFailed(hostapi.RunErrorExited(hostapi.RunExit{Code: &code, Stdout: "o", Stderr: "e"})),
			want: witgo.Result[synchostapi.RunOutput, synchostapi.RunError]{
				Err: synchostapi.RunErrorExited(synchostapi.RunExit{Code: &code, Stdout: "o", Stderr: "e"}), IsErr: true,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, syncRunResult(tc.in))
		})
	}
}

func TestTheHostVersionIsReported(t *testing.T) {
	version, err := (&hostAPI{}).HostVersion(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "host-"+Version, version)
}

func TestStoppingASessionStopsItsRuns(t *testing.T) {
	api := newHostAPI(&gate{}, nil)
	ctx, cancel := api.runContext(t.Context())
	defer cancel()
	running := make(chan struct{})
	api.runs.Go(func() {
		close(running)
		<-ctx.Done()
	})
	<-running
	api.stop()
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}
