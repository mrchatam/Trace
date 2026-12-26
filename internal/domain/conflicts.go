package domain

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/mrchatam/Trace/internal/store"
)

const (
	WorkConflictReasonPathOverlap     = "path_overlap"
	WorkConflictReasonTitleRedundancy = "title_redundancy"

	minTitleSimilarRunes = 8
)

// WorkConflict is an advisory overlap between two active tasks.
type WorkConflict struct {
	TaskA  string   `json:"task_a"`
	TaskB  string   `json:"task_b"`
	Reason string   `json:"reason"`
	Paths  []string `json:"paths,omitempty"`
}

// MaxConflictInputTasks caps how many active tasks are scanned for conflicts.
const MaxConflictInputTasks = 200

// DetectWorkConflictsOpts controls advisory conflict detection.
type DetectWorkConflictsOpts struct {
	TaskID string // optional: only conflicts involving this task
	Limit  int    // max conflict entries; 0 = unlimited
}

// WorkConflictsReport is DetectWorkConflicts output with input-scan advisory.
type WorkConflictsReport struct {
	Conflicts []WorkConflict `json:"conflicts"`
	Truncated bool           `json:"truncated"` // true if active-task input scan hit MaxConflictInputTasks
}

type taskConflictProfile struct {
	id     string
	title  string
	goalID string
	paths  []string
}

// DetectWorkConflicts returns bounded, stably sorted advisory conflicts between active tasks.
// Active tasks are loaded via ListTasksFiltered with a hard input cap (MaxConflictInputTasks).
func (s *Service) DetectWorkConflicts(ctx context.Context, opts DetectWorkConflictsOpts) (WorkConflictsReport, error) {
	_ = ctx
	filterID := strings.TrimSpace(opts.TaskID)
	if filterID != "" {
		resolved, err := s.resolve(EntityTask, filterID)
		if err != nil {
			return WorkConflictsReport{}, err
		}
		filterID = resolved
	}

	activeStates := []string{
		store.WorkStatePending,
		store.WorkStateInProgress,
		store.WorkStateAwaitingReview,
		store.WorkStateBlocked,
	}
	res, err := s.store.ListTasksFiltered(store.TaskListFilter{
		WorkStates: activeStates,
		Limit:      MaxConflictInputTasks,
	})
	if err != nil {
		return WorkConflictsReport{}, err
	}
	active := res.Tasks
	inputTruncated := res.Truncated

	profiles := make([]taskConflictProfile, 0, len(active))
	for _, t := range active {
		var paths []string // changes cut: no recorded paths
		goalID := ""
		if t.GoalID != nil {
			goalID = *t.GoalID
		}
		profiles = append(profiles, taskConflictProfile{
			id:     t.ID,
			title:  t.Title,
			goalID: goalID,
			paths:  paths,
		})
	}

	var conflicts []WorkConflict
	for i := 0; i < len(profiles); i++ {
		for j := i + 1; j < len(profiles); j++ {
			a, b := profiles[i], profiles[j]
			if c, ok := detectPairConflict(a, b); ok {
				if filterID != "" && c.TaskA != filterID && c.TaskB != filterID {
					continue
				}
				conflicts = append(conflicts, c)
			}
		}
	}

	sortWorkConflicts(conflicts)
	if opts.Limit > 0 && len(conflicts) > opts.Limit {
		conflicts = conflicts[:opts.Limit]
	}
	if conflicts == nil {
		conflicts = []WorkConflict{}
	}
	return WorkConflictsReport{Conflicts: conflicts, Truncated: inputTruncated}, nil
}

func detectPairConflict(a, b taskConflictProfile) (WorkConflict, bool) {
	taskA, taskB := a.id, b.id
	if taskA > taskB {
		taskA, taskB = taskB, taskA
		a, b = b, a
	}

	overlappingPaths := intersectingPaths(a.paths, b.paths)
	titleRedundant := titlesRedundant(a, b)

	if len(overlappingPaths) == 0 && !titleRedundant {
		return WorkConflict{}, false
	}

	reasons := make([]string, 0, 3)
	if len(overlappingPaths) > 0 {
		reasons = append(reasons, WorkConflictReasonPathOverlap)
	}
	if titleRedundant {
		reasons = append(reasons, WorkConflictReasonTitleRedundancy)
	}

	c := WorkConflict{
		TaskA:  taskA,
		TaskB:  taskB,
		Reason: strings.Join(reasons, ";"),
	}
	if len(overlappingPaths) > 0 {
		c.Paths = overlappingPaths
	}
	return c, true
}

func intersectingPaths(aPaths, bPaths []string) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, pa := range aPaths {
		for _, pb := range bPaths {
			if !pathsOverlap(pa, pb) {
				continue
			}
			key := pa + "\x00" + pb
			if pa > pb {
				key = pb + "\x00" + pa
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, pa)
			if pb != pa {
				out = append(out, pb)
			}
		}
	}
	sort.Strings(out)
	if out == nil {
		return []string{}
	}
	return out
}

func pathsOverlap(a, b string) bool {
	a = store.NormalizePath(a)
	b = store.NormalizePath(b)
	if a == b {
		return true
	}
	if strings.HasPrefix(b, a+"/") {
		return true
	}
	if strings.HasPrefix(a, b+"/") {
		return true
	}
	return false
}

func titlesRedundant(a, b taskConflictProfile) bool {
	if a.goalID == "" || b.goalID == "" || a.goalID != b.goalID {
		return false
	}
	return titlesSimilar(a.title, b.title)
}

// normalizeTitle lowercases, trims, and collapses whitespace for title comparison.
func normalizeTitle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		b.WriteRune(r)
		space = false
	}
	return strings.TrimSpace(b.String())
}

func titlesSimilar(a, b string) bool {
	na := normalizeTitle(a)
	nb := normalizeTitle(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	return mutualSubstring(na, nb, minTitleSimilarRunes)
}

func mutualSubstring(a, b string, minRunes int) bool {
	if containsSubstringMinRunes(a, b, minRunes) || containsSubstringMinRunes(b, a, minRunes) {
		return true
	}
	runesA := []rune(a)
	for i := 0; i <= len(runesA)-minRunes; i++ {
		for j := i + minRunes; j <= len(runesA); j++ {
			sub := string(runesA[i:j])
			if strings.Contains(b, sub) {
				return true
			}
		}
	}
	return false
}

func containsSubstringMinRunes(haystack, needle string, minRunes int) bool {
	if utf8.RuneCountInString(needle) < minRunes {
		return false
	}
	return strings.Contains(haystack, needle)
}

func sortWorkConflicts(conflicts []WorkConflict) {
	sort.Slice(conflicts, func(i, j int) bool {
		if conflicts[i].TaskA != conflicts[j].TaskA {
			return conflicts[i].TaskA < conflicts[j].TaskA
		}
		return conflicts[i].TaskB < conflicts[j].TaskB
	})
}
