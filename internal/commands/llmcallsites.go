package commands

import (
	"context"
	"slices"
	"time"

	"github.com/infracost/ci/v2/internal/git"
	"github.com/infracost/cli/pkg/logging"
	"github.com/infracost/vcs/pkg/vcs/comment"
)

// llmCallSiteChangedLines reads the diff between the base and head checkouts
// for the files with LLM call sites on head, and the files their models are
// set in. The comment uses it to tell a call the PR inserts or removes from
// one whose index shifted. It returns nil, and the comment matches call sites
// by address alone, when there are none or the diff can't be read.
func llmCallSiteChangedLines(ctx context.Context, basePath, headPath string, data comment.Data) func(path string, line int) bool {
	// With the same call sites on both sides, the comment lists none
	// whatever the diff says, so it isn't read.
	if slices.Equal(data.LLMCallSites, data.PreviousLLMCallSites) {
		return nil
	}
	var paths []string
	for _, site := range data.LLMCallSites {
		paths = append(paths, site.Filename, site.ModelFilename)
	}

	diffCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	changed, err := git.ChangedLines(diffCtx, basePath, headPath, paths)
	if err != nil {
		logging.Warnf("matching LLM call sites by address alone, failed to read the diff: %s", err)
		return nil
	}
	return changed
}
