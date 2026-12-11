// A WASI 0.2 (sync) platform plugin that probes what the host grants it, see ../../README.md.
package main

import (
	"fmt"

	"go.bytecodealliance.org/cm"

	"github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/doup-go/plugin-sync/platform"
	"github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/doup-go/plugin-sync/types"
	"github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/probe"
)

type (
	prResult       = cm.Result[platform.PullRequestShape, platform.PullRequest, platform.GuestError]
	prsResult      = cm.Result[platform.GuestErrorShape, cm.List[platform.PullRequest], platform.GuestError]
	branchesResult = cm.Result[platform.RemoteBranchesShape, platform.RemoteBranches, platform.GuestError]
)

// calls counts the calls into this instance, so the host's tests can tell instances apart.
var calls int64

func init() {
	platform.Exports.Configure = probe.Configure
	platform.Exports.CreatePr = func(headBranch string, content platform.PullRequestContent) prResult {
		return pullRequest(0, headBranch, content)
	}
	platform.Exports.UpdatePr = func(number int64, content platform.PullRequestContent) prResult {
		return pullRequest(number, "", content)
	}
	platform.Exports.ClosePr = func(number int64, comment cm.Option[string]) prResult {
		url := ""
		if text := comment.Some(); text != nil {
			url = *text
		}
		return cm.OK[prResult](platform.PullRequest{Number: number, URL: url})
	}
	platform.Exports.ListOpenPrs = func(prefix string) prsResult {
		return cm.OK[prsResult](cm.ToList([]platform.PullRequest{listed(1, prefix+"one")}))
	}
	platform.Exports.ListClosedPrs = func(branches cm.List[string]) prsResult {
		var prs []platform.PullRequest
		for i, branch := range branches.Slice() {
			prs = append(prs, listed(int64(i+1), branch))
		}
		return cm.OK[prsResult](cm.ToList(prs))
	}
	platform.Exports.InspectBranches = func(string) branchesResult {
		return cm.Err[branchesResult](probe.Error(types.ErrorKindUnsupported, "inspect-branches is not implemented"))
	}
}

// pullRequest is the pull request content describes, numbered by how many calls this instance has had unless number
// is given. Its title may ask the probe to trap, fail, or GET the URL in its body (the status is returned as the url).
func pullRequest(number int64, headBranch string, content platform.PullRequestContent) prResult {
	calls++
	url := fmt.Sprintf("calls:%d", calls)
	switch content.Title {
	case "trap":
		panic("the probe trapped as asked")
	case "fail":
		return cm.Err[prResult](probe.Error(types.ErrorKindOther, "failed as asked"))
	case "http":
		status, _, err := probe.Get(content.Body, "")
		if err != nil {
			return cm.Err[prResult](probe.Error(types.ErrorKindHTTP, "GET failed", err.Error()))
		}
		url = fmt.Sprintf("status:%d", status)
	}
	if number == 0 {
		number = calls
	}
	return cm.OK[prResult](platform.PullRequest{
		Number:      number,
		URL:         url,
		HeadBranch:  headBranch,
		BaseBranch:  content.BaseBranch,
		Version:     content.Version,
		Fingerprint: content.Fingerprint,
	})
}

func listed(number int64, headBranch string) platform.PullRequest {
	return platform.PullRequest{Number: number, HeadBranch: headBranch, BaseBranch: "main"}
}

func main() {}
