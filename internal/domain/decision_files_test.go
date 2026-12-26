package domain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/store"
)

// seedDecisionFileStore builds a dogfood-like store: user skeleton,
// agent/provisional children with relations + applies_to, a proposal,
// a superseded pair (descendant flagged needs_review), a retired
// decision, and a legacy no-rule row.
func seedDecisionFileStore(t *testing.T) *Service {
	t.Helper()
	ctx := context.Background()
	svc := newGovernanceService(t)
	must := func(v DecisionView, err error) DecisionView {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	root := must(svc.Decide(ctx, DecideInput{
		Title: "Unified auth, all hierarchies",
		Rule:  "one signup/login; roles are permissions, never separate flows",
		Why:   "one identity system", Authority: "user", Actor: "user:ali",
		AppliesTo: []string{"auth/**", "app/**/signup*"},
	}))
	admin := must(svc.Decide(ctx, DecideInput{
		Title: "Admin is a role, not a realm", ParentID: root.ID,
		Rule: "admin screens check the admin role on the unified session",
		Why:  "no separate admin realm", Actor: "agent:muse",
		AppliesTo: []string{"app/admin/**"},
		Relations: []DecisionRelationInput{{Kind: "constrains", ToID: root.ID}},
	}))
	must(svc.Decide(ctx, DecideInput{
		Title: "Actor is a claimed string", ParentID: root.ID,
		Rule: "actor strings are claims, not verified identity",
		Why:  "solo checkout honesty", Authority: "provisional",
		Actor: "agent:muse", AppliesTo: []string{"cmd/**"},
	}))
	// Agent proposal against the user-authority root.
	must(svc.ProposeChange(ctx, ChangeInput{
		DecisionID: root.ID, Title: "Unified auth via passkeys only",
		Rule: "passkeys are the only login", Why: "phishing resistance",
		Actor: "agent:muse",
	}))
	// Supersede the agent decision; its child is flagged needs_review.
	child := must(svc.Decide(ctx, DecideInput{
		Title: "Admin audit log", ParentID: admin.ID,
		Rule: "admin actions are audit-logged", Why: "accountability",
		Actor: "agent:muse", AppliesTo: []string{"app/admin/**"},
	}))
	must(svc.Supersede(ctx, ChangeInput{
		DecisionID: admin.ID, Rule: "admin role checks plus step-up auth for destructive actions",
		Why: "destructive actions need fresh proof", Actor: "agent:muse",
	}))
	_ = child
	// Retired + legacy no-rule rows (dogfood D8-D11 shape).
	legacy, err := svc.store.UpsertDecision(store.Decision{
		Title: "Cursor over offset", Body: "legacy import",
		SourceType: DefaultSourceType, Status: store.StatusActive,
		ChangeAuthority: store.AuthorityAgent, Lifecycle: store.LifecycleRetired,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = legacy
	return svc
}

func exportParsed(t *testing.T, svc *Service) ([]DecisionFileContent, []DecisionFile) {
	t.Helper()
	contents, err := svc.ExportDecisionFiles()
	if err != nil {
		t.Fatal(err)
	}
	parsed := make([]DecisionFile, 0, len(contents))
	for _, c := range contents {
		f, err := ParseDecisionFile(c.Name, c.Content)
		if err != nil {
			t.Fatalf("parse exported %s: %v\n%s", c.Name, err, c.Content)
		}
		parsed = append(parsed, f)
	}
	return contents, parsed
}

// T34 round-trip: export a dogfood-like store, import into a fresh
// store, and the rules/tree must be identical; re-export must be
// byte-identical; re-import must be all skips.
func TestDecisionFilesRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := seedDecisionFileStore(t)
	contents, parsed := exportParsed(t, src)
	if len(contents) != 7 {
		t.Fatalf("exported %d files, want 7", len(contents))
	}
	for _, c := range contents {
		if !strings.HasPrefix(c.Name, "D") || !strings.HasSuffix(c.Name, ".md") {
			t.Fatalf("filename %q must be <shortid>-<slug>.md", c.Name)
		}
	}

	dst := newGovernanceService(t)
	summary, err := dst.ImportDecisionFiles(ctx, parsed, DecisionFileImportOptions{Actor: "user:ali"})
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Created) != 7 || len(summary.Skipped) != 0 || summary.HasConflicts() {
		t.Fatalf("import summary = %+v, want 7 created", summary)
	}

	srcTree, err := src.DecisionTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dstTree, err := dst.DecisionTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	srcJSON, _ := json.Marshal(srcTree)
	dstJSON, _ := json.Marshal(dstTree)
	if string(srcJSON) != string(dstJSON) {
		t.Fatalf("tree differs after round-trip:\nsrc %s\ndst %s", srcJSON, dstJSON)
	}
	srcRules, err := src.RulesFor(ctx, "app/admin/users/page.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	dstRules, err := dst.RulesFor(ctx, "app/admin/users/page.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	srcJSON, _ = json.Marshal(srcRules)
	dstJSON, _ = json.Marshal(dstRules)
	if string(srcJSON) != string(dstJSON) {
		t.Fatalf("rules differ after round-trip:\nsrc %s\ndst %s", srcJSON, dstJSON)
	}

	// Re-export byte-identical.
	again, _ := exportParsed(t, dst)
	if len(again) != len(contents) {
		t.Fatalf("re-export %d files, want %d", len(again), len(contents))
	}
	for i := range contents {
		if again[i] != contents[i] {
			t.Fatalf("re-export differs for %s:\n--- first\n%s\n--- second\n%s",
				contents[i].Name, contents[i].Content, again[i].Content)
		}
	}

	// Idempotent re-import: all skipped, no conflicts.
	_, parsedAgain := exportParsed(t, dst)
	summary, err = dst.ImportDecisionFiles(ctx, parsedAgain, DecisionFileImportOptions{Actor: "agent:muse"})
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Created) != 0 || len(summary.Skipped) != 7 || summary.HasConflicts() {
		t.Fatalf("re-import summary = %+v, want 7 skipped", summary)
	}
}

// Editing a rule in the file is a conflict, never an overwrite:
// the stored row is unchanged and the differing field is named.
func TestDecisionFilesEditIsConflict(t *testing.T) {
	ctx := context.Background()
	src := seedDecisionFileStore(t)
	contents, _ := exportParsed(t, src)

	edited := make([]DecisionFile, 0, len(contents))
	for _, c := range contents {
		content := c.Content
		if strings.HasPrefix(c.Name, "D1-") {
			content = strings.Replace(content,
				"one signup/login; roles are permissions, never separate flows",
				"separate admin signup is fine actually", 1)
		}
		f, err := ParseDecisionFile(c.Name, content)
		if err != nil {
			t.Fatal(err)
		}
		edited = append(edited, f)
	}
	summary, err := src.ImportDecisionFiles(ctx, edited, DecisionFileImportOptions{Actor: "user:ali"})
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Conflicts) != 1 || len(summary.Created) != 0 {
		t.Fatalf("summary = %+v, want exactly 1 conflict", summary)
	}
	conflict := summary.Conflicts[0]
	if conflict.ShortID != "D1" || len(conflict.Fields) != 1 || conflict.Fields[0] != "rule" {
		t.Fatalf("conflict = %+v, want D1 [rule]", conflict)
	}
	rules, err := src.RulesFor(ctx, "auth/login/page.tsx", "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rules.Rules {
		if r.ShortID == "D1" {
			found = true
			if !strings.Contains(r.Rule, "one signup/login") {
				t.Fatalf("stored D1 rule was overwritten: %q", r.Rule)
			}
		}
	}
	if !found {
		t.Fatal("D1 missing from rules after conflicted import")
	}

	// Dry-run reports the same conflict and writes nothing.
	summary, err = src.ImportDecisionFiles(ctx, edited, DecisionFileImportOptions{Actor: "user:ali", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !summary.DryRun || len(summary.Conflicts) != 1 {
		t.Fatalf("dry-run summary = %+v, want 1 conflict", summary)
	}
}

// Governance: an agent cannot restore accepted user-authority
// records from files (that would mint user-locked rules); nothing
// is written. The same set imports cleanly as the user.
func TestDecisionFilesAgentCannotMintUserAuthority(t *testing.T) {
	ctx := context.Background()
	src := seedDecisionFileStore(t)
	_, parsed := exportParsed(t, src)

	dst := newGovernanceService(t)
	_, err := dst.ImportDecisionFiles(ctx, parsed, DecisionFileImportOptions{Actor: "agent:muse"})
	var authErr *ErrAuthority
	if !errors.As(err, &authErr) {
		t.Fatalf("agent import err = %v, want ErrAuthority", err)
	}
	all, err := dst.store.ListDecisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 0 {
		t.Fatalf("agent import wrote %d decisions despite authority error", len(all))
	}
}

// Hand-written files may omit uuid/short_id/lifecycle: defaults
// follow decide (agent + user authority → proposal), parent refs
// resolve by short id within the set, layer defaults to parent+1.
func TestDecisionFilesHandWrittenDefaults(t *testing.T) {
	ctx := context.Background()
	dst := newGovernanceService(t)
	files := []DecisionFile{}
	for name, content := range map[string]string{
		"D5-skeleton.md": "---\nshort_id: D5\ntitle: Skeleton\nauthority: user\napplies_to: cmd/**\n---\n\n# D5 Skeleton\n\n## Rule\n\nskeleton first\n\n## Why\n\nlayers\n",
		"child.md":       "---\ntitle: Child detail\nparent: D5\n---\n\n## Rule\n\ndetail follows skeleton\n\n## Why\n\norder matters\n",
	} {
		f, err := ParseDecisionFile(name, content)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, f)
	}
	summary, err := dst.ImportDecisionFiles(ctx, files, DecisionFileImportOptions{Actor: "agent:muse", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Created) != 2 {
		t.Fatalf("dry-run summary = %+v, want 2 created", summary)
	}
	if all, _ := dst.store.ListDecisions(); len(all) != 0 {
		t.Fatalf("dry-run wrote %d decisions", len(all))
	}
	summary, err = dst.ImportDecisionFiles(ctx, files, DecisionFileImportOptions{Actor: "agent:muse"})
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Created) != 2 {
		t.Fatalf("summary = %+v, want 2 created", summary)
	}
	tree, err := dst.DecisionTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || tree[0].Decision.ShortID != "D5" ||
		tree[0].Decision.Lifecycle != store.LifecycleProposed {
		t.Fatalf("tree = %+v, want D5 proposed root (agent capture)", tree)
	}
	if len(tree[0].Children) != 1 {
		t.Fatalf("children = %+v, want 1", tree[0].Children)
	}
	child := tree[0].Children[0].Decision
	if child.Layer != 1 || child.Lifecycle != store.LifecycleAccepted ||
		child.DecidedBy != "agent:muse" || child.ShortID == "" || child.ShortID == "D5" {
		t.Fatalf("child = %+v, want layer1 accepted decided_by agent with fresh short id", child)
	}
	rels, err := dst.store.ListDecisionRelations()
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 1 || rels[0].Kind != store.RelKindRefines {
		t.Fatalf("relations = %+v, want one refines parent edge", rels)
	}
}

func TestDecisionFileParseErrors(t *testing.T) {
	cases := map[string]string{
		"unknown key":      "---\ntitle: X\nbogus: 1\n---\n\n## Rule\n\nr\n",
		"heading mismatch": "---\ntitle: X\n---\n\n# Y\n\n## Rule\n\nr\n",
		"no frontmatter":   "# X\n\n## Rule\n\nr\n",
		"bad relation":     "---\ntitle: X\nrelations:\n  - \"likes:D1\"\n---\n\n## Rule\n\nr\n",
		"bad authority":    "---\ntitle: X\nauthority: root\n---\n\n## Rule\n\nr\n",
	}
	for name, content := range cases {
		if _, err := ParseDecisionFile("x.md", content); err == nil {
			t.Fatalf("%s: parse succeeded, want error", name)
		}
	}
	// Unknown ref is an import error naming the file.
	dst := newGovernanceService(t)
	f, err := ParseDecisionFile("orphan.md",
		"---\ntitle: Orphan\nparent: D99\n---\n\n## Rule\n\nr\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dst.ImportDecisionFiles(context.Background(),
		[]DecisionFile{f}, DecisionFileImportOptions{Actor: "agent:muse"}); err == nil ||
		!strings.Contains(err.Error(), "orphan.md") {
		t.Fatalf("unknown parent err = %v, want file-named error", err)
	}
}
