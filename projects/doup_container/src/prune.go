package src

import (
	"context"
	"errors"
	"fmt"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// PruneReport lists what Prune removed.
type PruneReport struct {
	// Containers are the ids of the removed containers.
	Containers []string
	// Networks are the names of the removed networks.
	Networks []string
}

// Prune removes the containers & networks doup left behind: those of every session with no reaper running, except
// this Engine's own. A doup that's still running without a reaper (ReaperOptions.Disabled) loses its containers too,
// so only prune when no other doup without a reaper is running.
func (e *Engine) Prune(ctx context.Context) (PruneReport, error) {
	if err := e.checkOpen(); err != nil {
		return PruneReport{}, err
	}
	reapers, err := e.client.ContainerList(ctx, client.ContainerListOptions{
		Filters: make(client.Filters).Add("label", ReaperLabel).Add("status", string(container.StateRunning)),
	})
	if err != nil {
		return PruneReport{}, fmt.Errorf("list the running reapers: %w", err)
	}
	live := map[string]bool{e.session: true}
	for _, reaper := range reapers.Items {
		live[reaper.Labels[ReaperLabel]] = true
	}
	return e.removeWhere(ctx, func(session string) bool { return !live[session] })
}

// removeWhere removes the containers, then the networks, of every session matching remove. Reapers are left alone.
func (e *Engine) removeWhere(ctx context.Context, remove func(session string) bool) (PruneReport, error) {
	var report PruneReport
	var errs []error
	managed := make(client.Filters).Add("label", ManagedLabel)

	containers, err := e.client.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: managed})
	if err != nil {
		return report, fmt.Errorf("list doup's containers: %w", err)
	}
	for _, c := range containers.Items {
		session, ok := c.Labels[SessionLabel]
		if !ok || !remove(session) {
			continue
		}
		if err := e.removeContainer(ctx, c.ID); err != nil {
			errs = append(errs, err)
			continue
		}
		report.Containers = append(report.Containers, c.ID)
	}

	networks, err := e.client.NetworkList(ctx, client.NetworkListOptions{Filters: managed})
	if err != nil {
		return report, errors.Join(append(errs, fmt.Errorf("list doup's networks: %w", err))...)
	}
	for _, n := range networks.Items {
		session, ok := n.Labels[SessionLabel]
		if !ok || !remove(session) {
			continue
		}
		if err := e.removeNetwork(ctx, n.Name); err != nil {
			errs = append(errs, err)
			continue
		}
		report.Networks = append(report.Networks, n.Name)
	}
	return report, errors.Join(errs...)
}
