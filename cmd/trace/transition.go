package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/gate"
	"github.com/mrchatam/Trace/internal/gitcli"
	"github.com/mrchatam/Trace/internal/store"
)

// stringList is a repeatable flag.Value for --evidence.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func cmdTransition(root string, args []string) int {
	fs := flag.NewFlagSet("transition", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	taskID := fs.String("task", "", "task UUID")
	to := fs.String("to", "", "target work_state")
	actor := fs.String("actor", "", "actor")
	reason := fs.String("reason", "", "reason (required non-empty)")
	allowDone := fs.Bool("allow-done", false, "AllowDoneWithoutReview escape hatch (loud WARNING on success)")
	asOperator := fs.Bool("as-operator", false, "AllowOperatorDone (conscious claim; flag≠identity / not verified operator identity; Actor string ≠ auth)")
	enforce := fs.Bool("enforce", false, "Run gate before DONE (--to DONE only); also honored via .trace/config.json enforce warn|strict")
	var evidence stringList
	fs.Var(&evidence, "evidence", "evidence id (repeatable)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *taskID == "" || *to == "" || strings.TrimSpace(*reason) == "" {
		fmt.Fprintf(os.Stderr, "usage: trace transition --task <id> --to <state> --reason <text> [--actor <a>] [--as-operator] [--allow-done] [--enforce] [--evidence id]\n")
		fmt.Fprintf(os.Stderr, "note: DONE requires linked Review PASS + --as-operator (no linked FAIL), or --allow-done hatch; --as-operator is a conscious claim (flag≠identity / not verified identity); --evidence alone does not authorize DONE; Actor is not authorization; --enforce or .trace/config.json enforce=warn|strict runs the gate (for=done) before DONE\n")
		return exitUsage
	}
	if *actor == "" {
		*actor = "cli"
	}

	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "transition: %v\n", err)
		return exitFail
	}
	st, err := store.Open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "transition: %v\n", err)
		return exitFail
	}
	defer st.Close()
	svc := domain.New(st)
	ctx := context.Background()
	if resolved, err := svc.ResolveRef(ctx, domain.EntityTask, *taskID); err == nil {
		*taskID = resolved
	} // unknown/ambiguous: gate/transition below reports it clearly

	load := config.LoadEnforceModeDetail(abs)
	config.WarnInvalidEnforce(load, os.Stderr)

	toDone := strings.EqualFold(strings.TrimSpace(*to), store.WorkStateDone)
	runGate, rejectOnFail := config.DoneGateAction(*enforce, load.Mode)
	if toDone && runGate {
		// Done gate governs what actually changed (Phase 4), not
		// only task-linked decisions. Git failure is loud, not
		// silent: warn and fall back to task-scoped governance.
		changedPaths, cerr := gitcli.WorktreeChangedPaths(ctx, abs)
		if cerr != nil {
			fmt.Fprintf(os.Stderr, "transition: warn: changed paths unavailable (%v); gate is task-scoped only\n", cerr)
		}
		res, gateErr := gate.Evaluate(ctx, st, gate.Input{TaskID: *taskID, For: gate.ForDone, Paths: changedPaths})
		allowed, violations := res.Allowed, res.Violations
		if gateErr != nil {
			fmt.Fprintf(os.Stderr, "transition: gate: %v\n", gateErr)
			return exitFail
		}
		if !allowed {
			if rejectOnFail {
				if len(violations) > 0 {
					fmt.Fprintf(os.Stderr, "transition: %s\n", violations[0].Message)
				} else {
					fmt.Fprintln(os.Stderr, "transition: gate blocked")
				}
				return exitGateBlocked
			}
			for _, v := range violations {
				fmt.Fprintf(os.Stderr, "transition: warn: %s\n", v.Message)
			}
		}
	}

	err = svc.TransitionTask(ctx, *taskID, *to, domain.TransitionOptions{
		Actor:                  *actor,
		Reason:                 *reason,
		EvidenceIDs:            []string(evidence),
		AllowDoneWithoutReview: *allowDone,
		AllowOperatorDone:      *asOperator,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "transition: %v\n", err)
		return exitFail
	}
	if *allowDone {
		fmt.Fprintf(os.Stderr, "WARNING: --allow-done escape hatch used; Review PASS and --as-operator were bypassed\n")
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"ok": true, "task": *taskID, "to": *to,
	})
	return exitOK
}
