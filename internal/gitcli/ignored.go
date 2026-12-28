package gitcli

import (
	"context"
	"os/exec"
)

// GitIgnored is best-effort: uses `git check-ignore` when available.
// Without a git repo (or git binary) it reports not-ignored.
// Relocated from internal/indexwalk in Phase 3 (indexing removed;
// keygen still needs the gitignore warning).
func GitIgnored(root, rel string) bool {
	cmd := exec.CommandContext(context.Background(), "git", "-C", root, "check-ignore", "-q", "--", rel)
	err := cmd.Run()
	if err == nil {
		return true // exit 0 → ignored
	}
	return false
}

// RunGit runs `git -C root args...` and returns stdout. It is the
// shared git-exec seam for domain code (staleness) so raw
// exec.CommandContext("git", ...) stays inside gitcli.
func RunGit(ctx context.Context, root string, args ...string) (string, error) {
	return newRunner(root).run(ctx, args...)
}
