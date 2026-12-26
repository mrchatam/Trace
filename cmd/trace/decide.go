package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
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
	return st, domain.New(st), exitOK
}

func printDecision(v domain.DecisionView, asJSON bool) int {
	if asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "decision": v}); err != nil {
			fmt.Fprintf(os.Stderr, "decide: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	fmt.Printf("%s  [%s · authority=%s · layer %d]  %s\n", v.ID, v.Lifecycle, v.ChangeAuthority, v.Layer, v.Title)
	if v.Rule != "" {
		fmt.Printf("  rule: %s\n", v.Rule)
	}
	if v.Why != "" {
		fmt.Printf("  why: %s\n", v.Why)
	}
	if len(v.AppliesTo) > 0 {
		fmt.Printf("  applies_to: %s\n", strings.Join(v.AppliesTo, ", "))
	}
	if v.NeedsReview {
		fmt.Printf("  ⚠ needs_review\n")
	}
	return exitOK
}

func cmdDecide(root string, args []string) int {
	fs := flag.NewFlagSet("decide", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	rule := fs.String("rule", "", "enforceable rule statement")
	why := fs.String("why", "", "rationale")
	parent := fs.String("parent", "", "parent decision id (refines it)")
	layer := fs.Int("layer", -1, "layer (default: parent+1, or 0)")
	authority := fs.String("authority", "", "user|agent|provisional (default: layer 0=user, deeper=agent)")
	by := fs.String("by", "", "claimed actor: user[:name] | agent[:name]")
	propose := fs.Bool("propose", false, "record as proposal, not accepted")
	asJSON := fs.Bool("json", false, "JSON output")
	var appliesTo, relations stringListFlag
	fs.Var(&appliesTo, "applies-to", "path glob this decision governs (repeatable)")
	fs.Var(&relations, "rel", "typed relation kind:decision-id (repeatable)")
	args = flagsFirst(args, map[string]bool{
		"rule": true, "why": true, "parent": true, "layer": true,
		"authority": true, "by": true, "applies-to": true, "rel": true,
	})
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace decide \"<title>\" [--rule …] [--why …] [--parent <id>] [--authority user|agent|provisional] [--applies-to <glob>]… [--by user[:name]|agent[:name]] [--propose] [--json]\n")
		return exitUsage
	}
	in := domain.DecideInput{
		Title: fs.Arg(0), Rule: *rule, Why: *why, ParentID: *parent,
		Authority: *authority, AppliesTo: appliesTo, Actor: *by, Propose: *propose,
	}
	if *layer >= 0 {
		in.Layer = layer
	}
	for _, r := range relations {
		kind, to, ok := strings.Cut(r, ":")
		if !ok {
			fmt.Fprintf(os.Stderr, "decide: --rel must be kind:decision-id, got %q\n", r)
			return exitUsage
		}
		in.Relations = append(in.Relations, domain.DecisionRelationInput{Kind: kind, ToID: to})
	}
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
	return printDecision(v, *asJSON)
}

func cmdRules(root string, args []string) int {
	fs := flag.NewFlagSet("rules", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	forPath := fs.String("for", "", "project-relative path being edited")
	taskID := fs.String("task", "", "task id")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"for": true, "task": true})
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() == 1 && *forPath == "" {
		*forPath = fs.Arg(0)
	} else if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace rules --for <path> [--task <id>] [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernance(root, "rules")
	if st == nil {
		return code
	}
	defer st.Close()
	res, err := svc.RulesFor(context.Background(), *forPath, *taskID)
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
		fmt.Printf("pending proposal %s: %s (current rule still binds until accepted)\n", p.ID, p.Title)
	}
	return exitOK
}

func cmdDecisions(root string, args []string) int {
	if len(args) > 0 && args[0] == "reconfirm" {
		return cmdDecisionReconfirm(root, args[1:])
	}
	fs := flag.NewFlagSet("decisions", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	st, svc, code := openGovernance(root, "decisions")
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
			fmt.Printf("%s%s%s (layer %d, authority=%s)%s\n", prefix, branch, d.Title, d.Layer, d.ChangeAuthority, flags)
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
	asJSON := fs.Bool("json", false, "JSON output")
	var appliesTo stringListFlag
	fs.Var(&appliesTo, "applies-to", "successor path glob (repeatable; default: inherit)")
	args = flagsFirst(args, map[string]bool{
		"title": true, "rule": true, "why": true, "trigger": true,
		"authority": true, "by": true, "applies-to": true,
	})
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace %s <decision-id> --why \"…\" [--title …] [--rule …] [--by <actor>] [--json]\n", name)
		return exitUsage
	}
	in := domain.ChangeInput{
		DecisionID: fs.Arg(0), Title: *title, Rule: *rule, Why: *why,
		Trigger: *trigger, Authority: *authority, Actor: *by,
	}
	if len(appliesTo) > 0 {
		in.AppliesTo = appliesTo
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
	var v domain.DecisionView
	var err error
	if accept {
		v, err = svc.AcceptProposal(context.Background(), fs.Arg(0), *by, *why)
	} else {
		v, err = svc.RejectProposal(context.Background(), fs.Arg(0), *by, *why)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		return exitFail
	}
	return printDecision(v, *asJSON)
}
