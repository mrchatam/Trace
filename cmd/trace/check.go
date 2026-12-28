package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/gitcli"
	"github.com/mrchatam/Trace/internal/store"
)

// trace check --base <ref> — CI/PR governance check (Phase 4).
//
// Changed paths come from `git diff --name-only <base>...HEAD`.
// Governing accepted decisions for those paths are evaluated:
// exit 1 when any governing decision is needs_review (stale
// governance a PR must not merge under), a pending proposal would
// supersede a governing decision for a changed path (benchmark
// failure point 1: code must not merge in anticipation of an
// unaccepted rule change), or the AGENTS.md core-rules block is
// stale. The summary is
// PR-comment sized: changed count, governing rules, pending
// proposals, failures with remedies.
//
// In CI there is no .trace/trace.db (gitignored); the committed
// trace/graph.json seed is imported into a throwaway store for
// evaluation only. That import cannot alter the real store, so the
// Phase 2 unsigned-import guard is not weakened: identity checks
// guard writes to a project's own store, this is a read of the
// committed seed. Locally, an existing store is read read-only.

func cmdCheck(root string, args []string) int {
	return runCheck(root, args, os.Stdout)
}

func runCheck(root string, args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	base := fs.String("base", "", "base ref to diff against HEAD (required), e.g. origin/main")
	agents := fs.String("agents", "AGENTS.md", "AGENTS.md path for the core-rules stale check")
	asJSON := fs.Bool("json", false, "emit JSON summary")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *base == "" || fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace check --base <ref> [--agents <path>] [--json]\n")
		return exitUsage
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "check: %v\n", err)
		return exitFail
	}
	ctx := context.Background()
	changed, err := gitcli.ChangedPaths(ctx, abs, *base)
	if err != nil {
		fmt.Fprintf(os.Stderr, "check: diff %s...HEAD: %v\n", *base, err)
		return exitFail
	}

	st, cleanup, localStore, err := openCheckStore(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "check: %v\n", err)
		return exitFail
	}
	defer cleanup()
	defer st.Close()
	svc := domain.New(st)

	governing := map[string]domain.DecisionView{}
	pending := map[string]domain.DecisionView{}
	for _, path := range changed {
		rr, err := svc.RulesFor(ctx, path, "")
		if err != nil {
			fmt.Fprintf(os.Stderr, "check: rules for %s: %v\n", path, err)
			return exitFail
		}
		for _, r := range rr.Rules {
			governing[r.ID] = r
		}
		for _, p := range rr.Pending {
			pending[p.ID] = p
		}
	}
	rules := sortedViews(governing)
	proposals := sortedViews(pending)

	var failures []string
	for _, p := range proposals {
		label := decisionLabelCLI(p)
		failures = append(failures, fmt.Sprintf(
			"pending proposal %s (%s) would supersede a governing decision for changed paths — resolve it before merging: user accepts/rejects (`trace accept|reject %s --by user`) or author withdraws (`trace withdraw %s --by %s --why …`)",
			label, p.Title, label, label, p.DecidedBy))
	}
	for _, r := range rules {
		if r.NeedsReview {
			label := decisionLabelCLI(r)
			failures = append(failures, fmt.Sprintf(
				"governing decision %s (%s) is needs_review — re-check against its ancestors, then `trace decisions reconfirm %s` (or supersede with recorded why)",
				label, r.Title, label))
		}
	}

	coreStale := false
	coreRules, err := svc.CoreRules(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "check: core rules: %v\n", err)
		return exitFail
	}
	agentsPath := *agents
	if !filepath.IsAbs(agentsPath) {
		agentsPath = filepath.Join(abs, agentsPath)
	}
	if existing, err := os.ReadFile(agentsPath); err == nil {
		if string(existing) != domain.SpliceCoreRules(string(existing), domain.RenderCoreRules(coreRules)) {
			coreStale = true
			failures = append(failures, fmt.Sprintf(
				"%s core-rules block is stale or missing — run: trace rules --core --write", *agents))
		}
	} else if len(coreRules) > 0 {
		coreStale = true
		failures = append(failures, fmt.Sprintf(
			"%s missing but %d core rules exist — run: trace rules --core --write", *agents, len(coreRules)))
	}

	// Stale committed graph warning (benchmark point 6): with a
	// local store, trace/graph.json should mirror its decisions +
	// scopes; CI evaluates the seed, so a stale seed silently
	// governs by old rules. Warning, not failure: the store is
	// gitignored and the seed is refreshed at export time.
	var warnings []string
	if localStore {
		if w := staleGraphWarning(abs, st); w != "" {
			warnings = append(warnings, w)
		}
	}

	ok := len(failures) == 0
	if *asJSON {
		_ = json.NewEncoder(stdout).Encode(map[string]any{
			"ok": ok, "base": *base, "changed_paths": changed,
			"governing_rules": rules, "pending_proposals": proposals,
			"core_rules_stale": coreStale, "failures": failures, "warnings": warnings,
		})
	} else {
		fmt.Fprintf(stdout, "trace check --base %s: %d changed path(s), %d governing decision(s), %d pending proposal(s)\n",
			*base, len(changed), len(rules), len(proposals))
		for _, r := range rules {
			mark := ""
			if r.NeedsReview {
				mark = " [needs_review]"
			}
			fmt.Fprintf(stdout, "  rule %s %s (layer %d, authority=%s)%s\n",
				decisionLabelCLI(r), r.Title, r.Layer, r.ChangeAuthority, mark)
		}
		for _, p := range proposals {
			fmt.Fprintf(stdout, "  pending proposal %s (%s): blocks merge until accepted/rejected/withdrawn\n",
				decisionLabelCLI(p), p.Title)
		}
		for _, w := range warnings {
			fmt.Fprintf(stdout, "  WARN: %s\n", w)
		}
		for _, f := range failures {
			fmt.Fprintf(stdout, "  FAIL: %s\n", f)
		}
		if ok {
			fmt.Fprintln(stdout, "trace check: OK")
		} else {
			fmt.Fprintln(stdout, "trace check: FAILED")
		}
	}
	if !ok {
		return exitGateBlocked
	}
	return exitOK
}

func decisionLabelCLI(v domain.DecisionView) string {
	if v.ShortID != "" {
		return v.ShortID
	}
	return v.ID
}

func sortedViews(m map[string]domain.DecisionView) []domain.DecisionView {
	out := make([]domain.DecisionView, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Layer != out[j].Layer {
			return out[i].Layer < out[j].Layer
		}
		return decisionLabelCLI(out[i]) < decisionLabelCLI(out[j])
	})
	return out
}

// openCheckStore reads the project store read-only when present;
// otherwise (CI) imports the committed trace/graph.json seed into a
// throwaway store. Cleanup removes the throwaway directory.
func openCheckStore(abs string) (*store.Store, func(), bool, error) {
	noop := func() {}
	st, err := store.OpenReadOnly(abs)
	if err == nil {
		return st, noop, true, nil
	}
	if !errors.Is(err, store.ErrNotInitialized) {
		return nil, noop, false, err
	}
	seedPath := filepath.Join(abs, "trace", "graph.json")
	raw, err := os.ReadFile(seedPath)
	if err != nil {
		return nil, noop, false, fmt.Errorf("no store and no seed at trace/graph.json: %w", err)
	}
	var doc domain.SeedDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, noop, false, fmt.Errorf("parse trace/graph.json: %w", err)
	}
	tmp, err := os.MkdirTemp("", "trace-check-*")
	if err != nil {
		return nil, noop, false, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	st, err = store.Open(tmp)
	if err != nil {
		cleanup()
		return nil, noop, false, err
	}
	if _, err := domain.New(st).ImportSeedDocument(context.Background(), doc); err != nil {
		st.Close()
		cleanup()
		return nil, noop, false, fmt.Errorf("import trace/graph.json: %w", err)
	}
	return st, cleanup, false, nil
}

// staleGraphWarning compares the local store's decisions (lifecycle
// + applies_to scopes) against committed trace/graph.json. Empty
// when they mirror or no seed is committed.
func staleGraphWarning(abs string, st *store.Store) string {
	raw, err := os.ReadFile(filepath.Join(abs, "trace", "graph.json"))
	if err != nil {
		return ""
	}
	var doc domain.SeedDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "trace/graph.json does not parse; re-export with `trace seed export --strict --enforce -o trace/graph.json`"
	}
	seedScopes := map[string][]string{}
	for _, d := range doc.Decisions {
		seedScopes[d.ID] = append(seedScopes[d.ID], d.AppliesTo...)
	}
	seedState := map[string]string{}
	for _, d := range doc.Decisions {
		scopes := append([]string(nil), seedScopes[d.ID]...)
		sort.Strings(scopes)
		seedState[d.ID] = d.Lifecycle + "|" + strings.Join(scopes, ",")
	}
	decisions, err := st.ListDecisions()
	if err != nil {
		return ""
	}
	storeScopes, err := st.ListDecisionScopes()
	if err != nil {
		return ""
	}
	scopesBy := map[string][]string{}
	for _, sc := range storeScopes {
		scopesBy[sc.DecisionID] = append(scopesBy[sc.DecisionID], sc.Pattern)
	}
	diff := 0
	seen := map[string]bool{}
	for _, d := range decisions {
		seen[d.ID] = true
		scopes := append([]string(nil), scopesBy[d.ID]...)
		sort.Strings(scopes)
		if seedState[d.ID] != d.Lifecycle+"|"+strings.Join(scopes, ",") {
			diff++
		}
	}
	for id := range seedState {
		if !seen[id] {
			diff++
		}
	}
	if diff == 0 {
		return ""
	}
	return fmt.Sprintf("trace/graph.json is stale vs the local store (%d decision(s) differ in lifecycle/scopes); CI governs from the seed — re-export with `trace seed export --strict --enforce -o trace/graph.json`", diff)
}
