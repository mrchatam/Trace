package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mrchatam/Trace/internal/gitcli"
	"github.com/mrchatam/Trace/internal/store"
)

// Staleness (#130/#132): deterministic, git-based, no network, no LLM.
//
// A decision does not stay true forever just because nobody superseded
// it. Three evidence sources say "re-check this":
//
//   - observed files (actually touched under the decision, see
//     observed.go) changed in git commits after the decision was made
//     or last reconfirmed — the ground the rule governs has moved;
//   - a dependency named in the decision/assumption text now resolves
//     to a different version in go.mod/package.json than the version
//     the text mentions (or, weaker, its manifest changed in git since
//     the decision while the text names the dependency);
//   - an active assumption is old (age since creation/last verify)
//     and files linked through the decisions it supports — or paths
//     named in its text — changed in git since it was recorded.
//
// Advisory only: findings are ranked with evidence and a remedy
// (reconfirm if still true, supersede/propose/invalidate if not).
// Nothing is auto-changed; a changed file does not prove a rule wrong.
//
// Limits, honestly: commit timestamps are the clock (a decision
// recorded after a commit landed but describing older ground will not
// flag that commit); uncommitted working-tree changes are not counted;
// dependency mentions are lexical (name + nearby version), so a version
// mentioned for another purpose near a dependency name can false-flag,
// and a renamed dependency reads as unmentioned. Absence of findings
// is not proof of freshness — decisions with no observed files and no
// dependency mentions have nothing to check against.

// StaleOptions tunes Staleness. Zero values get defaults.
type StaleOptions struct {
	Root string    // project root (git work tree + manifests); "" = cwd
	Now  time.Time // clock for ages; zero = time.Now
	// AssumptionMaxAgeDays: an active assumption older than this with
	// linked-file changes since it was recorded is stale; older than
	// twice this it flags on age alone. Default 90.
	AssumptionMaxAgeDays int
}

// StaleDepChange is one dependency whose manifest version no longer
// matches the text (Mentioned set), or whose manifest changed in git
// since the record while the text names it (Mentioned empty).
type StaleDepChange struct {
	Name      string `json:"name"`
	Manifest  string `json:"manifest"`
	Mentioned string `json:"mentioned,omitempty"`
	Current   string `json:"current"`
}

// StaleFinding is one ranked staleness candidate (decision or assumption).
type StaleFinding struct {
	Kind            string           `json:"kind"` // decision | assumption
	Ref             string           `json:"ref"`
	Title           string           `json:"title"`
	Score           int              `json:"score"`
	Severity        string           `json:"severity"` // high | medium | low
	Reasons         []string         `json:"reasons"`  // observed_files_changed | dependency_version | dependency_manifest_changed | assumption_age
	Since           string           `json:"since"`    // baseline: created / last verified
	AgeDays         int              `json:"age_days"`
	ChangedFiles    []string         `json:"changed_files,omitempty"` // capped; ChangedTotal is the real count
	ChangedTotal    int              `json:"changed_total,omitempty"`
	Commits         int              `json:"commits,omitempty"` // commits since baseline touching ChangedFiles
	DependencyDrift []StaleDepChange `json:"dependency_drift,omitempty"`
	Evidence        []string         `json:"evidence"`
	Summary         string           `json:"summary"`
	Remedy          string           `json:"remedy"`
}

// StaleReport is the full staleness result.
type StaleReport struct {
	// Summary is the counts-first headline (benchmark point 5):
	// readers see scale/severity before the finding list.
	Summary      string         `json:"summary"`
	Findings     []StaleFinding `json:"findings"`
	Count        int            `json:"count"`
	Scanned      map[string]int `json:"scanned"`
	GitAvailable bool           `json:"git_available"`
	Head         string         `json:"head,omitempty"`
	Note         string         `json:"note"`
}

type staleCommit struct {
	oid   string
	at    time.Time
	files map[string]bool
}

// staleGitHistory reads committed history once: oid, committer time,
// touched paths (renames count both sides). Bounded and local-only.
func staleGitHistory(ctx context.Context, root string) (head string, commits []staleCommit, ok bool) {
	run := func(args ...string) (string, error) {
		return gitcli.RunGit(ctx, root, args...)
	}
	h, err := run("rev-parse", "HEAD")
	if err != nil {
		return "", nil, false
	}
	head = strings.TrimSpace(h)
	out, err := run("log", "--format=%x1e%H%x00%cI", "--name-status", "-n", "5000")
	if err != nil {
		return head, nil, false
	}
	for _, rec := range strings.Split(out, "\x1e") {
		lines := strings.Split(strings.Trim(rec, "\n"), "\n")
		if len(lines) == 0 || !strings.Contains(lines[0], "\x00") {
			continue
		}
		parts := strings.SplitN(lines[0], "\x00", 2)
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(parts[1]))
		if err != nil {
			continue
		}
		c := staleCommit{oid: parts[0], at: at, files: map[string]bool{}}
		for _, ln := range lines[1:] {
			fields := strings.Split(ln, "\t")
			if len(fields) < 2 {
				continue
			}
			for _, p := range fields[1:] {
				if p = strings.TrimSpace(p); p != "" {
					c.files[filepath.ToSlash(p)] = true
				}
			}
		}
		commits = append(commits, c)
	}
	return head, commits, true
}

// changedSince returns the subset of paths touched by commits strictly
// after baseline, plus how many such commits touched them.
func changedSince(commits []staleCommit, baseline time.Time, paths map[string]bool) (changed []string, nCommits int) {
	hit := map[string]bool{}
	for _, c := range commits {
		if !c.at.After(baseline) {
			continue
		}
		touched := false
		for p := range paths {
			if c.files[p] {
				hit[p] = true
				touched = true
			}
		}
		if touched {
			nCommits++
		}
	}
	for p := range hit {
		changed = append(changed, p)
	}
	sort.Strings(changed)
	return changed, nCommits
}

func manifestChangedSince(commits []staleCommit, baseline time.Time, manifest string) bool {
	for _, c := range commits {
		if c.at.After(baseline) && c.files[manifest] {
			return true
		}
	}
	return false
}

// --- dependency manifests -------------------------------------------------

type staleDep struct {
	name     string // as written in the manifest
	manifest string // project-relative path
	version  string
}

var goRequireRe = regexp.MustCompile(`^([^\s]+)\s+(v[^\s]+)$`)

// staleManifestDeps collects dependencies from every go.mod and
// package.json under root (skipping .git/node_modules/.trace/vendor).
func staleManifestDeps(root string) []staleDep {
	var deps []staleDep
	seen := map[string]bool{}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", ".trace", "vendor":
				return filepath.SkipDir
			}
			if rel, _ := filepath.Rel(root, path); rel != "." && strings.Count(rel, string(filepath.Separator)) >= 6 {
				return filepath.SkipDir
			}
			return nil
		}
		if len(deps) > 4000 {
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		switch d.Name() {
		case "go.mod":
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			inRequire := false
			for _, ln := range strings.Split(string(raw), "\n") {
				ln = strings.TrimSpace(strings.SplitN(ln, "//", 2)[0])
				switch {
				case ln == "require (":
					inRequire = true
					continue
				case inRequire && ln == ")":
					inRequire = false
					continue
				case strings.HasPrefix(ln, "require "):
					ln = strings.TrimSpace(strings.TrimPrefix(ln, "require "))
				case strings.HasPrefix(ln, "go "):
					v := strings.TrimSpace(strings.TrimPrefix(ln, "go "))
					if v != "" && !seen[rel+"\x00go"] {
						seen[rel+"\x00go"] = true
						deps = append(deps, staleDep{name: "go", manifest: rel, version: v})
					}
					continue
				case !inRequire:
					continue
				}
				if m := goRequireRe.FindStringSubmatch(ln); m != nil && !seen[rel+"\x00"+m[1]] {
					seen[rel+"\x00"+m[1]] = true
					deps = append(deps, staleDep{name: m[1], manifest: rel, version: m[2]})
				}
			}
		case "package.json":
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			var pkg struct {
				Dependencies         map[string]string `json:"dependencies"`
				DevDependencies      map[string]string `json:"devDependencies"`
				PeerDependencies     map[string]string `json:"peerDependencies"`
				OptionalDependencies map[string]string `json:"optionalDependencies"`
			}
			if json.Unmarshal(raw, &pkg) != nil {
				return nil
			}
			for _, m := range []map[string]string{pkg.Dependencies, pkg.DevDependencies, pkg.PeerDependencies, pkg.OptionalDependencies} {
				names := make([]string, 0, len(m))
				for n := range m {
					names = append(names, n)
				}
				sort.Strings(names)
				for _, n := range names {
					if !seen[rel+"\x00"+n] {
						seen[rel+"\x00"+n] = true
						deps = append(deps, staleDep{name: n, manifest: rel, version: m[n]})
					}
				}
			}
		}
		return nil
	})
	return deps
}

var staleVersionRe = regexp.MustCompile(`v?\d+\.\d+(?:\.\d+)?(?:[-+][0-9A-Za-z.-]+)?`)

// versionMatches reports whether a mentioned version is compatible
// with the manifest version: equal after stripping v/range prefixes,
// or a prefix of it by segments ("18.2" matches "18.2.0", "1.5" does
// not match "1.6.0"). Range specs in package.json (^18.2.0) compare
// by their base version.
func versionMatches(mentioned, current string) bool {
	norm := func(v string) []string {
		v = strings.TrimSpace(strings.TrimLeft(v, "^~>=<v "))
		v = strings.SplitN(v, " ", 2)[0]
		v = strings.SplitN(strings.SplitN(v, "-", 2)[0], "+", 2)[0]
		return strings.Split(v, ".")
	}
	m, c := norm(mentioned), norm(current)
	if len(m) == 0 || len(c) == 0 || m[0] == "" {
		return false
	}
	for i, seg := range m {
		if i >= len(c) {
			return false
		}
		mi, err1 := strconv.Atoi(seg)
		ci, err2 := strconv.Atoi(c[i])
		if err1 != nil || err2 != nil || mi != ci {
			return false
		}
	}
	return true
}

// depMentions finds exact-name occurrences (anchored; no short-alias guessing) in text (word-boundary-ish)
// and the versions mentioned near them (48 chars after, 24 before).
func depMentions(text string, d staleDep) (mentioned bool, versions []string) {
	lower := strings.ToLower(text)
	names := []string{strings.ToLower(d.name)}
	boundary := func(i int) bool {
		if i < 0 || i >= len(lower) {
			return true
		}
		c := lower[i]
		return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '@' || c == '/' || c == '.')
	}
	seenVer := map[string]bool{}
	for _, name := range names {
		for from := 0; ; {
			idx := strings.Index(lower[from:], name)
			if idx < 0 {
				break
			}
			start := from + idx
			end := start + len(name)
			from = end
			if !boundary(start-1) || !boundary(end) {
				continue
			}
			mentioned = true
			lo := max(0, start-24)
			hi := min(len(text), end+48)
			for _, v := range staleVersionRe.FindAllString(text[lo:hi], -1) {
				if !seenVer[v] {
					seenVer[v] = true
					versions = append(versions, v)
				}
			}
		}
	}
	return mentioned, versions
}

// depDrift checks one text against all manifest deps.
func depDrift(text string, baseline time.Time, deps []staleDep, commits []staleCommit, gitOK bool) (drift []StaleDepChange, evidence []string) {
	for _, d := range deps {
		mentioned, versions := depMentions(text, d)
		if !mentioned {
			continue
		}
		// A matching version anywhere near the name means the text
		// already knows the current version (e.g. "upgraded x from
		// v1.5 to v1.6") — not drift.
		matched, mismatch := false, ""
		for _, v := range versions {
			if versionMatches(v, d.version) {
				matched = true
			} else if mismatch == "" {
				mismatch = v
			}
		}
		switch {
		case mismatch != "" && !matched:
			drift = append(drift, StaleDepChange{Name: d.name, Manifest: d.manifest, Mentioned: mismatch, Current: d.version})
			evidence = append(evidence, fmt.Sprintf("text mentions %s %s but %s now has %s", d.name, mismatch, d.manifest, d.version))
		case len(versions) == 0 && d.name != "go" && gitOK && manifestChangedSince(commits, baseline, d.manifest):
			drift = append(drift, StaleDepChange{Name: d.name, Manifest: d.manifest, Current: d.version})
			evidence = append(evidence, fmt.Sprintf("text names %s (now %s) and %s changed in git since the record", d.name, d.version, d.manifest))
		}
	}
	sort.Slice(drift, func(i, j int) bool { return drift[i].Name < drift[j].Name })
	sort.Strings(evidence)
	return drift, evidence
}

func staleBaseline(created string, lastVerified *string) time.Time {
	base, _ := time.Parse(time.RFC3339Nano, created)
	if lastVerified != nil {
		if t, err := time.Parse(time.RFC3339Nano, *lastVerified); err == nil && t.After(base) {
			base = t
		}
	}
	return base
}

func staleSeverity(score int) string {
	switch {
	case score >= 70:
		return "high"
	case score >= 45:
		return "medium"
	default:
		return "low"
	}
}

var stalePathRe = regexp.MustCompile(`[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+`)

// Staleness scans accepted decisions + active assumptions for the
// evidence above. Advisory; writes nothing.
func (s *Service) Staleness(ctx context.Context, opts StaleOptions) (StaleReport, error) {
	root := opts.Root
	if root == "" {
		root, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	maxAge := opts.AssumptionMaxAgeDays
	if maxAge <= 0 {
		maxAge = 90
	}

	head, commits, gitOK := staleGitHistory(ctx, root)
	deps := staleManifestDeps(root)

	decisions, err := s.store.ListDecisions()
	if err != nil {
		return StaleReport{}, err
	}
	assumptions, err := s.store.ListAssumptions()
	if err != nil {
		return StaleReport{}, err
	}
	observed, err := s.store.ListAllDecisionObservedFiles()
	if err != nil {
		return StaleReport{}, err
	}
	observedBy := map[string]map[string]bool{}
	for _, o := range observed {
		if observedBy[o.DecisionID] == nil {
			observedBy[o.DecisionID] = map[string]bool{}
		}
		observedBy[o.DecisionID][filepath.ToSlash(o.Path)] = true
	}
	scopes, err := s.store.ListDecisionScopes()
	if err != nil {
		return StaleReport{}, err
	}
	scopesBy := map[string][]string{}
	for _, sc := range scopes {
		scopesBy[sc.DecisionID] = append(scopesBy[sc.DecisionID], sc.Pattern)
	}
	// governsChanged: observed evidence counts only for paths the
	// decision still governs (its current applies_to). A decision
	// rescoped away from a path is not stale because that path
	// moved; scopeless (ancestor-inherited) decisions keep all
	// observed evidence.
	governsChanged := func(decisionID string, changed []string) []string {
		pats := scopesBy[decisionID]
		if len(pats) == 0 {
			return changed
		}
		var out []string
		for _, path := range changed {
			for _, pat := range pats {
				if store.MatchPathGlob(pat, path) {
					out = append(out, path)
					break
				}
			}
		}
		return out
	}

	var findings []StaleFinding
	scannedDecisions := 0
	for _, d := range decisions {
		if d.Lifecycle != store.LifecycleAccepted {
			continue
		}
		scannedDecisions++
		base := staleBaseline(d.CreatedAt, d.LastVerifiedAt)
		f := StaleFinding{
			Kind: "decision", Ref: shortLabel(d), Title: d.Title,
			Since: base.UTC().Format(time.RFC3339), AgeDays: int(now.Sub(base).Hours() / 24),
		}
		score := 0
		if gitOK && len(observedBy[d.ID]) > 0 {
			changed, n := changedSince(commits, base, observedBy[d.ID])
			changed = governsChanged(d.ID, changed)
			if len(changed) > 0 {
				f.Reasons = append(f.Reasons, "observed_files_changed")
				f.ChangedTotal, f.Commits = len(changed), n
				f.ChangedFiles = changed[:min(len(changed), 10)]
				f.Evidence = append(f.Evidence, fmt.Sprintf("%d of %d observed file(s) changed in %d commit(s) since %s: %s",
					len(changed), len(observedBy[d.ID]), n, f.Since, strings.Join(f.ChangedFiles, ", ")))
				score += 30 + min(len(changed), 5)*8 + min(n, 10)*2
			}
		}
		drift, ev := depDrift(d.Title+"\n"+d.Rule+"\n"+d.Body, base, deps, commits, gitOK)
		if len(drift) > 0 {
			f.DependencyDrift = drift
			f.Evidence = append(f.Evidence, ev...)
			for _, dc := range drift {
				if dc.Mentioned != "" {
					f.Reasons = append(f.Reasons, "dependency_version")
					score += 45
				} else {
					f.Reasons = append(f.Reasons, "dependency_manifest_changed")
					score += 20
				}
			}
		}
		if len(f.Reasons) == 0 {
			continue
		}
		// Observed-files-changed alone is weak evidence (normal
		// work touches governed files; benchmark v2 flagged 32/32
		// accepted decisions, 31 high): cap it below high unless
		// dependency drift corroborates.
		if len(f.DependencyDrift) == 0 && score > 59 {
			score = 59
		}
		f.Score = min(score, 100)
		f.Severity = staleSeverity(f.Score)
		f.Summary = fmt.Sprintf("%s (%s) may be stale: %s", f.Ref, d.Title, strings.Join(f.Evidence, "; "))
		f.Remedy = "re-check against current code/deps; if the rule still holds and it is needs_review, reconfirm (trace decisions reconfirm " + f.Ref + ", user-authority only by the user); if it no longer holds, supersede it (propose when user-authority) with the drift as why"
		findings = append(findings, f)
	}

	// Assumption linked files: observed files of supported decisions
	// plus paths named in the assumption text that git knows.
	gitFiles := map[string]bool{}
	for _, c := range commits {
		for p := range c.files {
			gitFiles[p] = true
		}
	}
	scannedAssumptions := 0
	for _, a := range assumptions {
		if a.Status != store.StatusActive {
			continue
		}
		scannedAssumptions++
		base := staleBaseline(a.CreatedAt, a.LastVerifiedAt)
		ageDays := int(now.Sub(base).Hours() / 24)
		linked := map[string]bool{}
		links, err := s.store.ListLinksFrom(EntityAssumption, a.ID)
		if err != nil {
			return StaleReport{}, err
		}
		for _, l := range links {
			if l.Rel == RelAssumptionSupportsDecision && l.ToType == EntityDecision {
				for p := range observedBy[l.ToID] {
					linked[p] = true
				}
			}
		}
		for _, p := range stalePathRe.FindAllString(a.Title+" "+a.Body, -1) {
			if gitFiles[p] {
				linked[p] = true
			}
		}
		f := StaleFinding{
			Kind: "assumption", Ref: "assumption:" + shortIDOr(a.ID), Title: a.Title,
			Since: base.UTC().Format(time.RFC3339), AgeDays: ageDays,
		}
		score := 0
		var changed []string
		var n int
		if gitOK && len(linked) > 0 {
			changed, n = changedSince(commits, base, linked)
		}
		if ageDays >= maxAge && len(changed) > 0 {
			f.Reasons = append(f.Reasons, "assumption_age", "observed_files_changed")
			f.ChangedTotal, f.Commits = len(changed), n
			f.ChangedFiles = changed[:min(len(changed), 10)]
			f.Evidence = append(f.Evidence, fmt.Sprintf("assumption is %dd old (threshold %dd) and %d linked file(s) changed in %d commit(s) since %s: %s",
				ageDays, maxAge, len(changed), n, f.Since, strings.Join(f.ChangedFiles, ", ")))
			score += 30 + min(ageDays/maxAge, 3)*10 + min(len(changed), 5)*6
		} else if ageDays >= 2*maxAge {
			f.Reasons = append(f.Reasons, "assumption_age")
			f.Evidence = append(f.Evidence, fmt.Sprintf("assumption is %dd old (2x the %dd threshold) with no linked-file evidence either way", ageDays, maxAge))
			score += 35
		}
		drift, ev := depDrift(a.Title+"\n"+a.Body, base, deps, commits, gitOK)
		if len(drift) > 0 {
			f.DependencyDrift = drift
			f.Evidence = append(f.Evidence, ev...)
			for _, dc := range drift {
				if dc.Mentioned != "" {
					f.Reasons = append(f.Reasons, "dependency_version")
					score += 45
				} else {
					f.Reasons = append(f.Reasons, "dependency_manifest_changed")
					score += 20
				}
			}
		}
		if len(f.Reasons) == 0 {
			continue
		}
		f.Score = min(score, 100)
		f.Severity = staleSeverity(f.Score)
		f.Summary = fmt.Sprintf("%s (%s) may be stale: %s", f.Ref, a.Title, strings.Join(f.Evidence, "; "))
		f.Remedy = "verify the assumption against current code/deps; if it still holds, update/reconfirm it; if not, invalidate or supersede it and re-check the decisions it supports"
		findings = append(findings, f)
	}

	sort.Slice(findings, func(i, j int) bool {
		if findings[i].Score != findings[j].Score {
			return findings[i].Score > findings[j].Score
		}
		return findings[i].Ref < findings[j].Ref
	})
	if findings == nil {
		findings = []StaleFinding{}
	}
	note := "advisory staleness scan (deterministic git log + manifests, no network/LLM); uncommitted changes not counted; absence of findings is not proof of freshness; nothing was changed"
	if !gitOK {
		note = "git history unavailable at project root (not a work tree or no commits): only dependency-version and assumption-age evidence checked; " + note
	}
	sev := map[string]int{}
	for _, f := range findings {
		sev[f.Severity]++
	}
	summary := fmt.Sprintf("%d staleness finding(s) (%d high, %d medium, %d low) across %d accepted decision(s) and %d assumption(s) scanned; observed-file changes alone never rate high — dependency drift does",
		len(findings), sev["high"], sev["medium"], sev["low"], scannedDecisions, scannedAssumptions)
	return StaleReport{
		Summary:  summary,
		Findings: findings, Count: len(findings),
		Scanned: map[string]int{
			"accepted_decisions": scannedDecisions,
			"assumptions":        scannedAssumptions,
			"dependencies":       len(deps),
			"commits":            len(commits),
		},
		GitAvailable: gitOK, Head: head, Note: note,
	}, nil
}

// shortIDOr truncates a UUID for display when no short id exists.
// Relocated from sweep.go in Phase 3.
func shortIDOr(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
