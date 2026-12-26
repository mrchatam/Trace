package domain

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

// Observed-affects logging: files actually touched under governing
// decisions, auto-logged from reported file.edited events and allowed
// edit gates — never manual. Declared applies_to is intent; observed
// files are the blast radius a change would really hit. Limit: only
// reported/gated touches are observed; silent edits stay invisible.

// ObserveTouchedPaths links each path to every accepted decision
// governing it (RulesFor packet, ancestors included) and upserts the
// observed row (dedupe + last-seen + touch count).
func (s *Service) ObserveTouchedPaths(ctx context.Context, paths []string, source, commit string) error {
	seen := map[string]bool{}
	for _, p := range paths {
		p = strings.TrimSpace(strings.TrimPrefix(p, "./"))
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		rr, err := s.RulesFor(ctx, p, "")
		if err != nil {
			return err
		}
		for _, r := range rr.Rules {
			if err := s.store.UpsertDecisionObservedFile(store.DecisionObservedFile{
				DecisionID: r.ID, Path: p, LastCommit: commit, LastSource: source,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// observedBlastWarning summarizes observed files for a decision being
// changed, or "" when nothing observed yet.
func (s *Service) observedBlastWarning(decisionID string) string {
	obs, err := s.store.ListDecisionObservedFiles(decisionID)
	if err != nil || len(obs) == 0 {
		return ""
	}
	paths := make([]string, 0, len(obs))
	for _, o := range obs {
		paths = append(paths, o.Path)
	}
	sort.Strings(paths)
	shown := paths
	more := ""
	if len(shown) > 5 {
		more = fmt.Sprintf(", +%d more", len(shown)-5)
		shown = shown[:5]
	}
	return fmt.Sprintf("observed blast radius: %d file(s) actually touched under this decision (%s%s) — re-check them against the change",
		len(obs), strings.Join(shown, ", "), more)
}

// payloadPaths extracts touched paths from a recorder payload:
// path/file (string) and paths/files (string array).
func payloadPaths(payload map[string]any) []string {
	var out []string
	for _, k := range []string{"path", "file"} {
		if v, ok := payload[k].(string); ok && strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	for _, k := range []string{"paths", "files"} {
		if arr, ok := payload[k].([]any); ok {
			for _, v := range arr {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func payloadCommit(payload map[string]any) string {
	for _, k := range []string{"commit", "commit_sha", "sha"} {
		if v, ok := payload[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
