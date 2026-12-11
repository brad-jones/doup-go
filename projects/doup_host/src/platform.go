package src

import (
	"context"

	"github.com/samyfodil/wazy"
	"github.com/samyfodil/wazy/component"
	"github.com/samyfodil/wazy/component/witgo"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin/v0.1.0/types"
	"github.com/brad-jones/doup-go/projects/doup_host/src/bindings/platform"
)

type (
	// PullRequest is a pull request, see the WIT `pull-request` record.
	PullRequest = platform.PullRequest
	// PullRequestContent is the parts of a pull request doup controls, see the WIT `pull-request-content` record.
	PullRequestContent = platform.PullRequestContent
	// RemoteBranches is what InspectBranches found, see the WIT `remote-branches` record.
	RemoteBranches = platform.RemoteBranches
	// RemoteBranch is one branch InspectBranches found, see the WIT `remote-branch` record.
	RemoteBranch = platform.RemoteBranch
	// BranchComparison is how a branch differs from the default branch, see the WIT `branch-comparison` record.
	BranchComparison = platform.BranchComparison
)

// PlatformPlugin is a loaded platform plugin, which teaches doup about a hosting platform (eg: GitHub). Every call
// talks to the platform's API, so they may all make HTTP requests (through the plugin's network) & nothing else, &
// they share pooled instances. It's safe for concurrent use. Close it once done.
type PlatformPlugin struct {
	pool *pool[*platform.Platform]
}

func instantiatePlatform(
	ctx context.Context,
	runtime wazy.Runtime,
	wasm []byte,
	api *hostAPI,
	options ...component.Option,
) (*platform.Platform, error) {
	return platform.Instantiate(ctx, runtime, wasm, platform.Imports{Types: typesHost{}, HostAPI: api}, options...)
}

// NewPlatformPlugin is plugin, whose wasm module is module & who reaches the network with network (nil for none),
// see NewEcosystemPlugin.
func (h *Host) NewPlatformPlugin(
	plugin doupconfig.DoupRepoPlugin,
	module ResolvedModule,
	network *PluginNetwork,
) (*PlatformPlugin, error) {
	loaded, err := loadModule(module, platformWorld)
	if err != nil {
		return nil, err
	}
	if network == nil {
		network = NoNetwork()
	}
	pool, err := newPool(h, plugin, loaded, network, instantiatePlatform, policy{stdio: true, http: network.http})
	if err != nil {
		return nil, err
	}
	return &PlatformPlugin{pool: pool}, nil
}

// LoadPlatformPlugin is NewPlatformPlugin, but first finds the plugin's module with resolver & warms an instance up,
// see LoadEcosystemPlugin.
func (h *Host) LoadPlatformPlugin(
	ctx context.Context,
	plugin doupconfig.DoupRepoPlugin,
	resolver *ModuleResolver,
	network *PluginNetwork,
) (*PlatformPlugin, error) {
	module, err := resolver.Resolve(ctx, plugin)
	if err != nil {
		return nil, err
	}
	loaded, err := h.NewPlatformPlugin(plugin, module, network)
	if err != nil {
		return nil, err
	}
	if err := loaded.pool.warm(ctx); err != nil {
		_ = loaded.Close(ctx)
		return nil, err
	}
	return loaded, nil
}

// Digest is the `sha256:<hex>` digest of the plugin's wasm module, see ResolvedModule.Digest.
func (p *PlatformPlugin) Digest() string {
	return p.pool.module.Digest
}

// Close closes the plugin's instances.
func (p *PlatformPlugin) Close(ctx context.Context) error {
	p.pool.close(ctx)
	return nil
}

// CreatePR opens a pull request from headBranch, which must already have been pushed.
func (p *PlatformPlugin) CreatePR(
	ctx context.Context,
	headBranch string,
	content PullRequestContent,
) (PullRequest, error) {
	return callPooled(ctx, p.pool, "create-pr",
		func(ctx context.Context, inst *platform.Platform) (witgo.Result[PullRequest, types.GuestError], error) {
			return inst.CreatePr(ctx, headBranch, content)
		})
}

// UpdatePR replaces the base branch, title, body, version & fingerprint of the open pull request number.
func (p *PlatformPlugin) UpdatePR(ctx context.Context, number int64, content PullRequestContent) (PullRequest, error) {
	return callPooled(ctx, p.pool, "update-pr",
		func(ctx context.Context, inst *platform.Platform) (witgo.Result[PullRequest, types.GuestError], error) {
			return inst.UpdatePr(ctx, number, content)
		})
}

// ClosePR closes the pull request number without merging it, first posting comment to it when not nil.
func (p *PlatformPlugin) ClosePR(ctx context.Context, number int64, comment *string) (PullRequest, error) {
	return callPooled(ctx, p.pool, "close-pr",
		func(ctx context.Context, inst *platform.Platform) (witgo.Result[PullRequest, types.GuestError], error) {
			return inst.ClosePr(ctx, number, comment)
		})
}

// ListOpenPRs lists the open pull requests whose head branch starts with headBranchPrefix.
func (p *PlatformPlugin) ListOpenPRs(ctx context.Context, headBranchPrefix string) ([]PullRequest, error) {
	return callPooled(ctx, p.pool, "list-open-prs",
		func(ctx context.Context, inst *platform.Platform) (witgo.Result[[]PullRequest, types.GuestError], error) {
			return inst.ListOpenPrs(ctx, headBranchPrefix)
		})
}

// ListClosedPRs lists the closed pull requests whose head branch is one of headBranches.
func (p *PlatformPlugin) ListClosedPRs(ctx context.Context, headBranches []string) ([]PullRequest, error) {
	return callPooled(ctx, p.pool, "list-closed-prs",
		func(ctx context.Context, inst *platform.Platform) (witgo.Result[[]PullRequest, types.GuestError], error) {
			return inst.ListClosedPrs(ctx, headBranches)
		})
}

// InspectBranches lists every branch starting with headBranchPrefix, with its tip & how it differs from the default
// branch. It's optional for plugins: one that doesn't implement it fails with an error IsUnsupported is true for.
func (p *PlatformPlugin) InspectBranches(ctx context.Context, headBranchPrefix string) (RemoteBranches, error) {
	return callPooled(ctx, p.pool, "inspect-branches",
		func(ctx context.Context, inst *platform.Platform) (witgo.Result[RemoteBranches, types.GuestError], error) {
			return inst.InspectBranches(ctx, headBranchPrefix)
		})
}
