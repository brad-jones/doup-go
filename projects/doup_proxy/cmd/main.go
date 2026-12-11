// The doup_proxy sidecar, run beside every container a plugin runs. See ../README.md.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := doupproxy.RunSidecar(ctx, os.Stdin, os.Stdout, os.Stderr, doupproxy.SidecarOptions{}); err != nil {
		// Already reported on stdout as an error event.
		stop()
		os.Exit(1)
	}
}
