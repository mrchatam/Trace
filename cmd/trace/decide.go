package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

// Decision governance CLI:
//
//	trace decide "Unified auth" --rule "one signup/login; roles are permissions" \
//	  --why "one identity system" --authority user --by user:ali \
//	  --applies-to 'auth/**' --applies-to 'app/**/signup*'
//	trace rules --for app/admin/signup/page.tsx
//	trace decisions [--json]            skeleton tree
//	trace propose <decision-id> --why "…" [--title …] [--rule …] --by agent:x
//	trace accept|reject <proposal-id> --by user:ali [--why …]
//	trace supersede <decision-id> --why "…" --by agent:x
//	trace decisions reconfirm <id> --by agent:x
//
// Actor (--by) is a claimed string, not verified identity: "user" or
// "user:<name>" claims the user; anything else is an agent actor.

type stringListFlag []string

func (f *stringListFlag) String() string { return strings.Join(*f, ",") }
func (f *stringListFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

func openGovernance(root, cmd string) (*store.Store, *domain.Service, int) {
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
		return nil, nil, exitFail
	}
	st, err := store.Open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
		return nil, nil, exitFail
	}
	svc, err := domain.NewForProject(st, abs)
	if err != nil {
		st.Close()
		fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
		return nil, nil, exitFail
	}
	return st, svc, exitOK
}

// openGovernanceRead is openGovernance without identity/config:
// reading rules/tree must work even with an invalid capture config.
func openGovernanceRead(root, cmd string) (*store.Store, *domain.Service, int) {
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
		return nil, nil, exitFail
	}
	st, err := store.Open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
		return nil, nil, exitFail
	}
	return st, domain.New(st), exitOK
}

// signUserAction transparently signs a user-authority action when a
// user private key is available (TRACE_USER_KEY / config
// user_key_path / ~/.config/trace/user.key). No key → empty proof;
// the domain layer rejects unsigned user claims only when a public
// key is configured.
func signUserAction(root string, action domain.UserAction) string {
	cfg, code := loadCaptureConfig(root, "auth")
	if code != exitOK {
		return ""
	}
	proof, err := domain.SignIfKeyAvailable(cfg.UserKeyPath, action)
	if err != nil {
		fmt.Fprintf(os.Stderr, "auth: %v\n", err)
		return ""
	}
	return proof
}

func printDecision(v domain.DecisionView, asJSON bool) int {
	if asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "decision": v}); err != nil {
			fmt.Fprintf(os.Stderr, "decide: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	// Short id is the human handle; UUID stays in --json output.
	label := v.ShortID
	if label == "" {
		label = v.ID
	}
	fmt.Printf("%s  [%s · authority=%s · layer %d]  %s\n", label, v.Lifecycle, v.ChangeAuthority, v.Layer, v.Title)
	if v.Rule != "" {
		fmt.Printf("  rule: %s\n", v.Rule)
	}
	if v.Why != "" {
		fmt.Printf("  why: %s\n", v.Why)
	}
	if len(v.AppliesTo) > 0 {
		fmt.Printf("  applies_to: %s\n", strings.Join(v.AppliesTo, ", "))
	}
	if v.DecidedByModel != "" || v.Confidence > 0 || v.SessionID != "" {
		fmt.Printf("  provenance: model=%s confidence=%.2f session=%s spawned_by=%s\n", v.DecidedByModel, v.Confidence, v.SessionID, v.SpawnedBy)
	}
	if v.NeedsReview {
		fmt.Printf("  ⚠ needs_review\n")
	}
	for _, w := range v.Warnings {
		fmt.Printf("  ⚠ %s\n", w)
	}
	return exitOK
}

func cmdDecide(root string, args []string) int {
	fs := flag.NewFlagSet("decide", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	rule := fs.String("rule", "", "enforceable rule statement")
	why := fs.String("why", "", "rationale")
	parent := fs.String("parent", "", "parent decision ref: short id D<n>, UUID/prefix, or exact title (refines it)")
	layer := fs.Int("layer", -1, "layer (default: parent+1, or 0)")
	authority := fs.String("authority", "", "user|agent|provisional (default: user decider=user at any layer; agent decider layer 0=user, deeper=agent)")
	by := fs.String("by", "", "claimed actor: user[:name] | agent[:name]")
	model := fs.String("model", "", "model/agent provenance (default: config default_model)")
	confidence := fs.Float64("confidence", -1, "provenance confidence 0..1")
	session := fs.String("session", "", "session id lineage (default: TRACE_SESSION_ID/config)")
	parentSession := fs.String("parent-session", "", "parent session id")
	spawnedBy := fs.String("spawned-by", "", "actor that spawned this session")
	propose := fs.Bool("propose", false, "record as proposal, not accepted")
	fromFile := fs.String("from-file", "", "batch-capture decisions from a markdown file (## Title + - rule:/- why:/… fields; '-' = stdin; see trace decide --help)")
	dryRun := fs.Bool("dry-run", false, "with --from-file: validate and show what would be created, write nothing")
	asJSON := fs.Bool("json", false, "JSON output")
	var appliesTo, relations stringListFlag
	fs.Var(&appliesTo, "applies-to", "path glob this decision governs (repeatable)")
	fs.Var(&relations, "rel", "typed relation kind:decision-ref (short id D<n>, UUID/prefix, or exact title; repeatable)")
	args = flagsFirst(args, map[string]bool{
		"rule": true, "why": true, "parent": true, "layer": true,
		"authority": true, "by": true, "model": true, "confidence": true, "applies-to": true, "rel": true, "session": true, "parent-session": true, "spawned-by": true,
		"from-file": true,
	})
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *fromFile != "" {
		if fs.NArg() != 0 || *rule != "" || *why != "" || *parent != "" || *layer >= 0 || len(relations) > 0 || *propose {
			fmt.Fprintf(os.Stderr, "decide: --from-file takes no title/--rule/--why/--parent/--layer/--rel/--propose (put them in the file); --by/--authority/--applies-to are batch-wide defaults\n")
			return exitUsage
		}
		return cmdDecideBatch(root, *fromFile, *dryRun, *asJSON, *by, *authority, appliesTo)
	}
	if *dryRun {
		fmt.Fprintf(os.Stderr, "decide: --dry-run requires --from-file\n")
		return exitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace decide \"<title>\" [--rule …] [--why …] [--parent <id>] [--authority user|agent|provisional] [--applies-to <glob>]… [--by user[:name]|agent[:name]] [--propose] [--json] | trace decide --from-file decisions.md [--dry-run] (see trace decide --help)\n")
		return exitUsage
	}
	in := domain.DecideInput{
		Title: fs.Arg(0), Rule: *rule, Why: *why, ParentID: *parent,
		Authority: *authority, AppliesTo: appliesTo, Actor: *by, Model: *model, Propose: *propose, SessionID: *session, ParentSessionID: *parentSession, SpawnedBy: *spawnedBy,
	}
	if *layer >= 0 {
		in.Layer = layer
	}
	if *confidence >= 0 {
		in.Confidence = confidence
	}
	for _, r := range relations {
		kind, to, ok := strings.Cut(r, ":")
		if !ok {
			fmt.Fprintf(os.Stderr, "decide: --rel must be kind:decision-id, got %q\n", r)
			return exitUsage
		}
		in.Relations = append(in.Relations, domain.DecisionRelationInput{Kind: kind, ToID: to})
	}
	cfg, code := loadCaptureConfig(root, "decide")
	if code != exitOK {
		return code
	}
	in.Actor, in.Authority, in.AppliesTo = cfg.ApplyDecisionDefaults(in.Actor, in.Authority, in.AppliesTo)
	if in.Model == "" {
		in.Model = cfg.DefaultModel
	}
	ident := cfg.ResolveSessionIdentity()
	if in.SessionID == "" {
		in.SessionID = ident.SessionID
	}
	if in.ParentSessionID == "" {
		in.ParentSessionID = ident.ParentSessionID
	}
	if in.SpawnedBy == "" {
		in.SpawnedBy = ident.SpawnedBy
	}
	in.Proof = signUserAction(root, domain.UserAction{
		Action: "decide", Actor: in.Actor, Title: in.Title, Rule: in.Rule, Why: in.Why,
	})
	st, svc, code := openGovernance(root, "decide")
	if st == nil {
		return code
	}
	defer st.Close()
	v, err := svc.Decide(context.Background(), in)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decide: %v\n", err)
		return exitFail
	}
	code = printDecision(v, *asJSON)
	if code == exitOK && !*asJSON && len(appliesTo) == 0 && len(cfg.DefaultAppliesTo) > 0 {
		fmt.Println("  (applies_to inherited from config default_applies_to)")
	}
	return code
}

func cmdRules(root string, args []string) int {
	fs := flag.NewFlagSet("rules", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	forPath := fs.String("for", "", "project-relative path being edited")
	taskID := fs.String("task", "", "task ref: short id T<n>, UUID/prefix, or exact title")
	budget := fs.String("budget", "", "relevance budget: N chars, or Nt for ~N tokens (4 chars/token); trims low-relevance rules, never layer-0/user/needs_review")
	core := fs.Bool("core", false, "always-on core rules (layer 0 / user-authority) as markdown block")
	write := fs.Bool("write", false, "with --core: splice block into AGENTS.md (idempotent)")
	check := fs.Bool("check", false, "with --core: exit nonzero if AGENTS.md block is stale/missing (CI)")
	agentsPath := fs.String("agents", "AGENTS.md", "with --core --write/--check: file to update (relative to project root)")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"for": true, "task": true, "agents": true, "budget": true})
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() == 1 && *forPath == "" && !*core {
		*forPath = fs.Arg(0)
	} else if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace rules --for <path> [--task <id>] [--budget <chars|Nt>] [--json] | trace rules --core [--write|--check] [--agents <path>] [--json]\n")
		return exitUsage
	}
	if (*write || *check) && !*core {
		fmt.Fprintf(os.Stderr, "rules: --write/--check require --core\n")
		return exitUsage
	}
	budgetChars := 0
	if *budget != "" {
		n, err := parseRulesBudget(*budget)
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules: %v\n", err)
			return exitUsage
		}
		budgetChars = n
	}
	if budgetChars > 0 && *core {
		fmt.Fprintf(os.Stderr, "rules: --budget applies to the --for/--task packet, not --core\n")
		return exitUsage
	}
	if *write && *check {
		fmt.Fprintf(os.Stderr, "rules: --write and --check are mutually exclusive\n")
		return exitUsage
	}
	st, svc, code := openGovernanceRead(root, "rules")
	if st == nil {
		return code
	}
	defer st.Close()
	if *core {
		return cmdRulesCore(root, svc, *write, *check, *agentsPath, *asJSON)
	}
	res, err := svc.RulesForBudget(context.Background(), *forPath, *taskID, budgetChars)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rules: %v\n", err)
		return exitFail
	}
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "rules_result": res}); err != nil {
			fmt.Fprintf(os.Stderr, "rules: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	if len(res.Rules) == 0 {
		fmt.Println("No accepted decisions govern this path/task.")
	}
	for _, r := range res.Rules {
		printDecision(r, false)
	}
	for _, w := range res.Warnings {
		fmt.Printf("⚠ %s\n", w)
	}
	for _, p := range res.Pending {
		label := p.ShortID
		if label == "" {
			label = p.ID
		}
		fmt.Printf("pending proposal %s: %s (current rule still binds until accepted)\n", label, p.Title)
	}
	if res.BudgetChars > 0 {
		fmt.Printf("budget: %d chars (~%d tokens), packet ~%d chars (~%d tokens), sufficiency=%s — %s\n",
			res.BudgetChars, (res.BudgetChars+3)/4, res.EstimatedChars, res.EstimatedTokens, res.Sufficiency, res.SufficiencyDetail)
		for _, d := range res.Dropped {
			label := d.ShortID
			if label == "" {
				label = d.ID
			}
			fmt.Printf("dropped %s: %s (layer %d, authority=%s, score %.2f, ~%d chars) — %s\n",
				label, d.Title, d.Layer, d.ChangeAuthority, d.Score, d.EstimatedChars, d.Reason)
		}
	}
	return exitOK
}

// parseRulesBudget parses --budget: "2000" = 2000 estimated chars,
// "500t" = ~500 tokens (converted at 4 chars/token).
func parseRulesBudget(v string) (int, error) {
	v = strings.TrimSpace(strings.ToLower(v))
	mult := 1
	if strings.HasSuffix(v, "t") {
		mult = 4
		v = strings.TrimSpace(strings.TrimSuffix(v, "t"))
	} else {
		v = strings.TrimSuffix(v, "c")
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("--budget %q must be a positive number of chars, or tokens with a t suffix (e.g. --budget 2000 or --budget 500t)", v)
	}
	return n * mult, nil
}

func cmdDecisions(root string, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "reconfirm":
			return cmdDecisionReconfirm(root, args[1:])
		case "retire":
			return cmdDecisionRetire(root, args[1:])
		case "relayer":
			return cmdDecisionRelayer(root, args[1:])
		case "relate":
			return cmdDecisionRelate(root, args[1:])
		case "unrelate":
			return cmdDecisionUnrelate(root, args[1:])
		case "retype":
			return cmdDecisionRetype(root, args[1:])
		case "conflicts":
			return cmdDecisionConflicts(root, args[1:])
		case "sweep":
			return cmdDecisionSweep(root, args[1:])
		case "lineage":
			return cmdSessionLineage(root, args[1:])
		case "export-files":
			return cmdDecisionsExportFiles(root, args[1:])
		case "import-files":
			return cmdDecisionsImportFiles(root, args[1:])
		}
	}
	fs := flag.NewFlagSet("decisions", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	st, svc, code := openGovernanceRead(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	tree, err := svc.DecisionTree(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions: %v\n", err)
		return exitFail
	}
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "tree": tree}); err != nil {
			fmt.Fprintf(os.Stderr, "decisions: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	if len(tree) == 0 {
		fmt.Println("No decisions recorded yet. Start with the skeleton: trace decide \"…\" --by user")
		return exitOK
	}
	var walk func(nodes []domain.DecisionTreeNode, prefix string)
	walk = func(nodes []domain.DecisionTreeNode, prefix string) {
		for i, n := range nodes {
			branch, next := "├─ ", prefix+"│  "
			if i == len(nodes)-1 {
				branch, next = "└─ ", prefix+"   "
			}
			d := n.Decision
			flags := ""
			if d.ChangeAuthority == store.AuthorityProvisional {
				flags += " [provisional — undecided]"
			}
			if d.NeedsReview {
				flags += " [needs_review]"
			}
			if d.Lifecycle == store.LifecycleProposed {
				flags += " [proposed]"
			}
			label := d.Title
			if d.ShortID != "" {
				label = d.ShortID + " " + d.Title
			}
			fmt.Printf("%s%s%s (layer %d, authority=%s)%s\n", prefix, branch, label, d.Layer, d.ChangeAuthority, flags)
			if d.Rule != "" {
				fmt.Printf("%s  rule: %s\n", next, d.Rule)
			}
			walk(n.Children, next)
		}
	}
	walk(tree, "")
	return exitOK
}

func cmdDecisionReconfirm(root string, args []string) int {
	fs := flag.NewFlagSet("decisions reconfirm", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	by := fs.String("by", "", "claimed actor")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"by": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions reconfirm <decision-id> [--by <actor>] [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernance(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	v, err := svc.ReconfirmDecision(context.Background(), fs.Arg(0), *by)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions reconfirm: %v\n", err)
		return exitFail
	}
	return printDecision(v, *asJSON)
}

// cmdDecisionRetire implements `trace decisions retire <ref> --why …`:
// the decision stops governing (rules/core/gate) but history is kept.
func cmdDecisionRetire(root string, args []string) int {
	fs := flag.NewFlagSet("decisions retire", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	why := fs.String("why", "", "why it stops governing (required)")
	by := fs.String("by", "", "claimed actor")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"why": true, "by": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions retire <decision-ref> --why \"…\" [--by <actor>] [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernance(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	ctx := domain.WithUserProof(context.Background(), signUserAction(root, domain.UserAction{
		Action: "retire", Actor: *by, Target: fs.Arg(0), Why: *why,
	}))
	v, err := svc.RetireDecision(ctx, fs.Arg(0), *by, *why)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions retire: %v\n", err)
		return exitFail
	}
	return printDecision(v, *asJSON)
}

// cmdDecisionRelayer implements
// `trace decisions relayer <ref> --layer N [--parent <ref>|-] --why …`.
func cmdDecisionRelayer(root string, args []string) int {
	fs := flag.NewFlagSet("decisions relayer", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	layer := fs.Int("layer", -1, "new layer (required)")
	parent := fs.String("parent", "", "new parent ref, or - to clear (default: keep)")
	why := fs.String("why", "", "why the move (required, audited)")
	by := fs.String("by", "", "claimed actor")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"layer": true, "parent": true, "why": true, "by": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 || *layer < 0 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions relayer <decision-ref> --layer N [--parent <ref>|-] --why \"…\" [--by <actor>] [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernance(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	ctx := domain.WithUserProof(context.Background(), signUserAction(root, domain.UserAction{
		Action: "relayer", Actor: *by, Target: fs.Arg(0), Why: *why,
		Extra: fmt.Sprintf("layer=%d parent=%s", *layer, *parent),
	}))
	v, err := svc.RelayerDecision(ctx, fs.Arg(0), *layer, *parent, *by, *why)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions relayer: %v\n", err)
		return exitFail
	}
	return printDecision(v, *asJSON)
}

// cmdDecisionRelate implements
// `trace decisions relate <from> <kind> <to> [--why …] [--by …]`.
func cmdDecisionRelate(root string, args []string) int {
	fs := flag.NewFlagSet("decisions relate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	why := fs.String("why", "", "why they relate (recorded)")
	by := fs.String("by", "", "claimed actor")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"why": true, "by": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 3 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions relate <from-ref> <refines|constrains|depends_on|conflicts_with|supersedes> <to-ref> [--why \"…\"] [--by <actor>] [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernance(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	ctx := domain.WithUserProof(context.Background(), signUserAction(root, domain.UserAction{
		Action: "relate", Actor: *by, Target: fs.Arg(0), Why: *why,
		Extra: fs.Arg(1) + " " + fs.Arg(2),
	}))
	if err := svc.AddDecisionRelation(ctx, fs.Arg(0), fs.Arg(1), fs.Arg(2), *by, *why); err != nil {
		fmt.Fprintf(os.Stderr, "decisions relate: %v\n", err)
		return exitFail
	}
	if *asJSON {
		fmt.Printf("{\"ok\":true,\"from\":%q,\"kind\":%q,\"to\":%q}\n", fs.Arg(0), fs.Arg(1), fs.Arg(2))
	} else {
		fmt.Printf("%s %s %s\n", fs.Arg(0), fs.Arg(1), fs.Arg(2))
	}
	return exitOK
}

// cmdDecisionConflicts implements `trace decisions conflicts [--json]`:
// every possible-conflict pair (same layer, overlapping scopes, no
// relation). Advisory only — Trace cannot judge rule-text
// contradiction; a human/agent reads the pair and relates, narrows,
// or supersedes.
func cmdDecisionConflicts(root string, args []string) int {
	fs := flag.NewFlagSet("decisions conflicts", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions conflicts [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernanceRead(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	warnings, err := svc.ConflictWarnings()
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions conflicts: %v\n", err)
		return exitFail
	}
	if *asJSON {
		if warnings == nil {
			warnings = []string{}
		}
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "warnings": warnings, "count": len(warnings)}); err != nil {
			fmt.Fprintf(os.Stderr, "decisions conflicts: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	if len(warnings) == 0 {
		fmt.Println("No possible-conflict pairs.")
		return exitOK
	}
	for _, w := range warnings {
		fmt.Printf("⚠ %s\n", w)
	}
	return exitOK
}

// cmdDecisionSweep implements `trace decisions sweep [--json]`:
// deterministic contradiction sweep across accepted decisions (all
// layers) + active discoveries/assumptions vs governing rules.
// Advisory ranked findings with evidence; writes nothing.
func cmdDecisionSweep(root string, args []string) int {
	fs := flag.NewFlagSet("decisions sweep", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions sweep [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernanceRead(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	rep, err := svc.ContradictionSweep()
	if err != nil {
		fmt.Fprintf(os.Stderr, "decisions sweep: %v\n", err)
		return exitFail
	}
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "sweep": rep}); err != nil {
			fmt.Fprintf(os.Stderr, "decisions sweep: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	if rep.Count == 0 {
		fmt.Printf("No contradiction candidates (%d accepted decisions scanned). %s\n", rep.Scanned["accepted_decisions"], rep.Note)
		return exitOK
	}
	for _, f := range rep.Findings {
		fmt.Printf("[%s %d] %s\n  evidence: %s; shared: %s\n  remedy: %s\n",
			f.Severity, f.Score, f.Summary,
			strings.Join(f.PolarityCues, "; "), strings.Join(f.SharedTerms, ", "), f.Remedy)
	}
	fmt.Println(rep.Note)
	return exitOK
}

// cmdChange implements propose|supersede.
func cmdChange(root string, args []string, propose bool) int {
	name := "supersede"
	if propose {
		name = "propose"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	title := fs.String("title", "", "successor title (default: predecessor title)")
	rule := fs.String("rule", "", "successor rule (default: predecessor rule)")
	why := fs.String("why", "", "why the change (required)")
	trigger := fs.String("trigger", "", "trigger: new_evidence|changed_requirement|better_judgement|…")
	authority := fs.String("authority", "", "successor authority (default: predecessor's)")
	by := fs.String("by", "", "claimed actor: user[:name] | agent[:name]")
	model := fs.String("model", "", "model/agent provenance (default: config default_model)")
	confidence := fs.Float64("confidence", -1, "provenance confidence 0..1")
	session := fs.String("session", "", "session id lineage")
	parentSession := fs.String("parent-session", "", "parent session id")
	spawnedBy := fs.String("spawned-by", "", "actor that spawned this session")
	asJSON := fs.Bool("json", false, "JSON output")
	var appliesTo stringListFlag
	fs.Var(&appliesTo, "applies-to", "successor path glob (repeatable; default: inherit)")
	args = flagsFirst(args, map[string]bool{
		"title": true, "rule": true, "why": true, "trigger": true,
		"authority": true, "by": true, "model": true, "confidence": true, "applies-to": true, "session": true, "parent-session": true, "spawned-by": true,
	})
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace %s <decision-id> --why \"…\" [--title …] [--rule …] [--by <actor>] [--json]\n", name)
		return exitUsage
	}
	in := domain.ChangeInput{
		DecisionID: fs.Arg(0), Title: *title, Rule: *rule, Why: *why,
		Trigger: *trigger, Authority: *authority, Actor: *by, Model: *model, SessionID: *session, ParentSessionID: *parentSession, SpawnedBy: *spawnedBy,
	}
	if len(appliesTo) > 0 {
		in.AppliesTo = appliesTo
	}
	if *confidence >= 0 {
		in.Confidence = confidence
	}
	if cfg, code := loadCaptureConfig(root, name); code == exitOK {
		if in.Model == "" {
			in.Model = cfg.DefaultModel
		}
		ident := cfg.ResolveSessionIdentity()
		if in.SessionID == "" {
			in.SessionID = ident.SessionID
		}
		if in.ParentSessionID == "" {
			in.ParentSessionID = ident.ParentSessionID
		}
		if in.SpawnedBy == "" {
			in.SpawnedBy = ident.SpawnedBy
		}
	}
	if !propose {
		in.Proof = signUserAction(root, domain.UserAction{
			Action: "supersede", Actor: in.Actor, Target: in.DecisionID,
			Title: in.Title, Rule: in.Rule, Why: in.Why,
		})
	}
	st, svc, code := openGovernance(root, name)
	if st == nil {
		return code
	}
	defer st.Close()
	var v domain.DecisionView
	var err error
	if propose {
		v, err = svc.ProposeChange(context.Background(), in)
	} else {
		v, err = svc.Supersede(context.Background(), in)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		return exitFail
	}
	return printDecision(v, *asJSON)
}

// cmdAcceptReject implements accept|reject.
func cmdAcceptReject(root string, args []string, accept bool) int {
	name := "reject"
	if accept {
		name = "accept"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	why := fs.String("why", "", "reason (recorded)")
	by := fs.String("by", "", "claimed actor: user[:name] | agent[:name]")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"why": true, "by": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace %s <proposal-id> --by <actor> [--why \"…\"] [--json]\n", name)
		return exitUsage
	}
	st, svc, code := openGovernance(root, name)
	if st == nil {
		return code
	}
	defer st.Close()
	ctx := domain.WithUserProof(context.Background(), signUserAction(root, domain.UserAction{
		Action: name, Actor: *by, Target: fs.Arg(0), Why: *why,
	}))
	var v domain.DecisionView
	var err error
	if accept {
		v, err = svc.AcceptProposal(ctx, fs.Arg(0), *by, *why)
	} else {
		v, err = svc.RejectProposal(ctx, fs.Arg(0), *by, *why)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		return exitFail
	}
	return printDecision(v, *asJSON)
}

// cmdRulesCore implements `trace rules --core [--write|--check]`.
func cmdRulesCore(root string, svc *domain.Service, write, check bool, agentsPath string, asJSON bool) int {
	rules, err := svc.CoreRules(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "rules: %v\n", err)
		return exitFail
	}
	block := domain.RenderCoreRules(rules)
	if !write && !check {
		if asJSON {
			if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "core_rules": rules, "markdown": block}); err != nil {
				fmt.Fprintf(os.Stderr, "rules: %v\n", err)
				return exitFail
			}
			return exitOK
		}
		fmt.Print(block)
		return exitOK
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rules: %v\n", err)
		return exitFail
	}
	target := agentsPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(abs, target)
	}
	existing, err := os.ReadFile(target)
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "rules: %v\n", err)
		return exitFail
	}
	updated := domain.SpliceCoreRules(string(existing), block)
	if check {
		if string(existing) != updated {
			fmt.Fprintf(os.Stderr, "rules: %s core-rules block is stale or missing; run: trace rules --core --write\n", agentsPath)
			return exitFail
		}
		if asJSON {
			fmt.Println(`{"ok":true,"core_rules_current":true}`)
		} else {
			fmt.Printf("%s core rules current (%d rules)\n", agentsPath, len(rules))
		}
		return exitOK
	}
	if string(existing) == updated {
		if asJSON {
			fmt.Println(`{"ok":true,"changed":false}`)
		} else {
			fmt.Printf("%s already current (%d core rules)\n", agentsPath, len(rules))
		}
		return exitOK
	}
	if err := os.WriteFile(target, []byte(updated), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "rules: %v\n", err)
		return exitFail
	}
	if asJSON {
		fmt.Println(`{"ok":true,"changed":true}`)
	} else {
		fmt.Printf("wrote %d core rules to %s\n", len(rules), agentsPath)
	}
	return exitOK
}

// cmdDecisionUnrelate implements `trace decisions unrelate <from> <kind> <to>`.
func cmdDecisionUnrelate(root string, args []string) int {
	fs := flag.NewFlagSet("decisions unrelate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	why := fs.String("why", "", "why remove it (recorded)")
	by := fs.String("by", "", "claimed actor")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"why": true, "by": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 3 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions unrelate <from-ref> <refines|constrains|depends_on|conflicts_with|supersedes> <to-ref> [--why \"…\"] [--by <actor>] [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernance(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	ctx := domain.WithUserProof(context.Background(), signUserAction(root, domain.UserAction{
		Action: "unrelate", Actor: *by, Target: fs.Arg(0), Why: *why,
		Extra: fs.Arg(1) + " " + fs.Arg(2),
	}))
	if err := svc.RemoveDecisionRelation(ctx, fs.Arg(0), fs.Arg(1), fs.Arg(2), *by, *why); err != nil {
		fmt.Fprintf(os.Stderr, "decisions unrelate: %v\n", err)
		return exitFail
	}
	if *asJSON {
		fmt.Printf("{\"ok\":true,\"from\":%q,\"kind\":%q,\"to\":%q,\"removed\":true}\n", fs.Arg(0), fs.Arg(1), fs.Arg(2))
	} else {
		fmt.Printf("removed %s %s %s\n", fs.Arg(0), fs.Arg(1), fs.Arg(2))
	}
	return exitOK
}

// cmdDecisionRetype implements `trace decisions retype <from> <old> <new> <to> --why …`.
func cmdDecisionRetype(root string, args []string) int {
	fs := flag.NewFlagSet("decisions retype", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	why := fs.String("why", "", "why retype (required, audited)")
	by := fs.String("by", "", "claimed actor")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"why": true, "by": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 4 {
		fmt.Fprintf(os.Stderr, "usage: trace decisions retype <from-ref> <old-kind> <new-kind> <to-ref> --why \"…\" [--by <actor>] [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernance(root, "decisions")
	if st == nil {
		return code
	}
	defer st.Close()
	ctx := domain.WithUserProof(context.Background(), signUserAction(root, domain.UserAction{
		Action: "retype", Actor: *by, Target: fs.Arg(0), Why: *why,
		Extra: fs.Arg(1) + "->" + fs.Arg(2) + " " + fs.Arg(3),
	}))
	if err := svc.RetypeDecisionRelation(ctx, fs.Arg(0), fs.Arg(1), fs.Arg(2), fs.Arg(3), *by, *why); err != nil {
		fmt.Fprintf(os.Stderr, "decisions retype: %v\n", err)
		return exitFail
	}
	if *asJSON {
		fmt.Printf("{\"ok\":true,\"from\":%q,\"from_kind\":%q,\"to_kind\":%q,\"to\":%q}\n", fs.Arg(0), fs.Arg(1), fs.Arg(2), fs.Arg(3))
	} else {
		fmt.Printf("%s %s->%s %s\n", fs.Arg(0), fs.Arg(1), fs.Arg(2), fs.Arg(3))
	}
	return exitOK
}
