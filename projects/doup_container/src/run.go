package src

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Result is the outcome of a container that ran to completion.
type Result struct {
	ExitCode int
	Stdout   []byte
	Stderr   []byte
}

// Run runs a container to completion, collecting its output, & then removes it. A non-zero exit code is an
// *ExitError, which holds the Result. When ctx is done first, the container is killed & removed & ctx.Err() is
// returned, so give ctx a deadline to bound how long it may take (including pulling its image).
func (e *Engine) Run(ctx context.Context, spec Spec) (*Result, error) {
	if err := e.checkOpen(); err != nil {
		return nil, err
	}
	if err := spec.validate(); err != nil {
		return nil, err
	}
	return e.run(ctx, &spec, placement{session: e.session, role: roleJob, networkMode: spec.Network.networkMode()}, nil)
}

// run runs a (valid) spec as placed by p. track, when set, is told of the container once it's created & must return
// a func to call once it's been removed.
func (e *Engine) run(ctx context.Context, spec *Spec, p placement, track func(id string) (func(), error)) (
	*Result, error,
) {
	e.startReaper()
	if err := e.ensureImage(ctx, spec.Image); err != nil {
		return nil, err
	}
	created, err := e.client.ContainerCreate(ctx, createOptions(spec, p))
	if err != nil {
		return nil, fmt.Errorf("create a container of %s: %w", spec.Image, err)
	}
	id := created.ID

	var attached *client.ContainerAttachResult
	var copied chan struct{}
	var copyErr error
	defer func() {
		// Removing it kills it, which ends its output, so the copy finishes & nothing is written once we've returned.
		_ = e.removeContainer(ctx, id)
		if attached != nil {
			attached.Close()
			<-copied
		}
	}()
	if track != nil {
		untrack, err := track(id)
		if err != nil {
			return nil, err
		}
		defer untrack()
	}

	// Waiting & attaching before it starts, so neither its exit nor any of its output is missed.
	wait := e.client.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	result, err := e.client.ContainerAttach(ctx, id, client.ContainerAttachOptions{
		Stream: true, Stdout: true, Stderr: true,
	})
	if err != nil {
		return nil, fmt.Errorf("attach to a container of %s: %w", spec.Image, err)
	}
	attached = &result
	var stdout, stderr bytes.Buffer
	stdoutWriter, flushStdout := outputWriter(&stdout, Stdout, spec.Output)
	stderrWriter, flushStderr := outputWriter(&stderr, Stderr, spec.Output)
	copied = make(chan struct{})
	go func() {
		defer close(copied)
		_, copyErr = stdcopy.StdCopy(stdoutWriter, stderrWriter, attached.Reader)
	}()

	if _, err := e.client.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return nil, fmt.Errorf("start a container of %s: %w", spec.Image, err)
	}

	var exit container.WaitResponse
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-wait.Error:
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("wait for a container of %s: %w", spec.Image, err)
	case exit = <-wait.Result:
	}
	if exit.Error != nil && exit.Error.Message != "" {
		return nil, fmt.Errorf("wait for a container of %s: %s", spec.Image, exit.Error.Message)
	}

	// It's exited, so its output ends.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-copied:
		if copyErr != nil && !errors.Is(copyErr, context.Canceled) {
			e.logger.Warn("failed to read all of a container's output", "image", spec.Image, "error", copyErr)
		}
	}
	flushStdout()
	flushStderr()

	res := &Result{ExitCode: int(exit.StatusCode), Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if res.ExitCode != 0 {
		return res, &ExitError{Image: spec.Image, Command: commandOf(spec), Result: res}
	}
	return res, nil
}

// commandOf is what a spec runs, for messages.
func commandOf(spec *Spec) []string {
	return append(append([]string(nil), spec.Entrypoint...), spec.Command...)
}
