package gitcli

import (
	"context"
	"sort"
	"strings"
)

// ChangedPaths returns project-relative paths changed between base
// and HEAD (`git diff --name-only <base>...HEAD`), for the CI
// governance check (`trace check --base <ref>`).
func ChangedPaths(ctx context.Context, root, base string) ([]string, error) {
	out, err := RunGit(ctx, root, "diff", "--name-only", base+"...HEAD")
	if err != nil {
		return nil, err
	}
	return splitPaths(out), nil
}

// WorktreeChangedPaths returns paths changed in the working tree:
// tracked modifications vs HEAD plus untracked (non-ignored) files.
// Used by `trace gate --changed` and the done gate so governance is
// evaluated over what actually changed, task or no task.
func WorktreeChangedPaths(ctx context.Context, root string) ([]string, error) {
	seen := map[string]bool{}
	var paths []string
	add := func(out string) {
		for _, p := range splitPaths(out) {
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	out, err := RunGit(ctx, root, "diff", "--name-only", "HEAD")
	if err != nil {
		return nil, err
	}
	add(out)
	out, err = RunGit(ctx, root, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	add(out)
	sort.Strings(paths)
	return paths, nil
}

func splitPaths(out string) []string {
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		if p := strings.TrimSpace(line); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}
