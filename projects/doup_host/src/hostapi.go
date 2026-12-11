package src

import (
	"context"
	"sync"

	"github.com/samyfodil/wazy/component"
	"github.com/samyfodil/wazy/component/witgo"

	synchostapi "github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin-sync/v0.1.0/host-api"
	hostapi "github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin/v0.1.0/host-api"
)

// hostAPI is the host's side of `doup-go:plugin/host-api`, for one session.
type hostAPI struct {
	gate *gate

	// containers, when not nil, permits run.
	containers *containerPolicy

	// inst is the session's instance, set as it's instantiated, for run to complete later.
	inst *component.Instance

	// ctx lives as long as the session, the containers it runs are stopped once it's done (see stop).
	ctx    context.Context
	cancel context.CancelFunc
	runs   sync.WaitGroup
}

func newHostAPI(gate *gate, containers *containerPolicy) *hostAPI {
	ctx, cancel := context.WithCancel(context.Background())
	return &hostAPI{gate: gate, containers: containers, ctx: ctx, cancel: cancel}
}

// stop stops the containers the session's guest still has running (eg: a run it never awaited) & waits for them to
// be removed, so nothing outlives the call that started it.
func (h *hostAPI) stop() {
	h.cancel()
	h.runs.Wait()
}

// runContext is ctx (the call's) done once the session is too.
func (h *hostAPI) runContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// typesHost implements the `types` interfaces, which have no functions.
type typesHost struct{}

var (
	_ hostapi.Host     = (*hostAPI)(nil)
	_ synchostapi.Host = syncHostAPI{}
)

// HostVersion is `host-<Version>`.
func (h *hostAPI) HostVersion(context.Context) (string, error) {
	return "host-" + Version, nil
}

// Run runs a container, as the session's policy permits. The guest awaits it while the container runs on a goroutine
// of its own.
func (h *hostAPI) Run(ctx context.Context, request hostapi.RunRequest, ret witgo.Async[runResult]) error {
	if !h.gate.open() || h.containers == nil {
		ret.Return(runFailed(hostapi.RunErrorNotPermitted()))
		return nil
	}
	ctx, cancel := h.runContext(ctx)
	cancelled := false
	ret.OnCancel(func() {
		cancelled = true
		cancel()
	})
	post := h.inst.Hold()
	h.runs.Go(func() {
		defer cancel()
		result := h.containers.run(ctx, request)
		post(func() error {
			if cancelled {
				ret.Cancelled()
			} else {
				ret.Return(result)
			}
			return nil
		})
	})
	return nil
}

// syncHostAPI is hostAPI as `doup-go:plugin-sync/host-api`, for WASI 0.2 guests: run blocks the guest until the
// container exits.
type syncHostAPI struct {
	*hostAPI
}

func (h syncHostAPI) Run(ctx context.Context, request synchostapi.RunRequest) (
	witgo.Result[synchostapi.RunOutput, synchostapi.RunError],
	error,
) {
	var result runResult
	if !h.gate.open() || h.containers == nil {
		result = runFailed(hostapi.RunErrorNotPermitted())
	} else {
		ctx, cancel := h.runContext(ctx)
		defer cancel()
		result = h.containers.run(ctx, hostapi.RunRequest{
			Image:      request.Image,
			Entrypoint: request.Entrypoint,
			Command:    request.Command,
			Env:        request.Env,
			WorkingDir: request.WorkingDir,
		})
	}
	return syncRunResult(result), nil
}

// syncRunResult is result as `doup-go:plugin-sync/host-api`'s.
func syncRunResult(result runResult) witgo.Result[synchostapi.RunOutput, synchostapi.RunError] {
	if !result.IsErr {
		return witgo.Result[synchostapi.RunOutput, synchostapi.RunError]{Ok: synchostapi.RunOutput(result.Ok)}
	}
	var err synchostapi.RunError
	if message, ok := result.Err.InvalidRequest(); ok {
		err = synchostapi.RunErrorInvalidRequest(message)
	} else if message, ok := result.Err.Runtime(); ok {
		err = synchostapi.RunErrorRuntime(message)
	} else if exit, ok := result.Err.Exited(); ok {
		err = synchostapi.RunErrorExited(synchostapi.RunExit(exit))
	} else {
		err = synchostapi.RunErrorNotPermitted()
	}
	return witgo.Result[synchostapi.RunOutput, synchostapi.RunError]{Err: err, IsErr: true}
}
