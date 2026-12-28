package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/mrchatam/Trace/internal/gate"
	"github.com/mrchatam/Trace/internal/gitcli"
	"github.com/mrchatam/Trace/internal/store"
)

// exitGateBlocked is returned when a gate refuses (transition --enforce,
// seed export --strict --enforce, trace gate).
const exitGateBlocked = 1

func cmdGate(root string, args []string) int {
	fs := flag.NewFlagSet("gate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	taskID := fs.String("task", "", "task ref (optional when --path/--changed given)")
	forWhat := fs.String("for", "edit", "gate moment: edit|done|export")
	var paths stringList
	fs.Var(&paths, "path", "project-relative path the action touches (repeatable)")
	changed := fs.Bool("changed", false, "govern git-changed paths (tracked vs HEAD + untracked)")
	session := fs.String("session", "", "own session id (default: env/config; own claims do not warn)")
	actor := fs.String("actor", "", "own actor (default: env/config)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *taskID == "" && len(paths) == 0 && !*changed {
		fmt.Fprintf(os.Stderr, "usage: trace gate [--task <id>] [--for edit|done|export] [--path <p>] [--changed]\n")
		return exitUsage
	}
	gf, err := gate.ParseFor(*forWhat)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return exitUsage
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return exitFail
	}
	if *changed {
		changedPaths, err := gitcli.WorktreeChangedPaths(context.Background(), abs)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gate: --changed: %v\n", err)
			return exitFail
		}
		paths = append(paths, changedPaths...)
	}
	// Edit gate with paths logs observed affects (a write); every
	// other gate moment is a pure read and must not block on a writer.
	open := openReadStore
	if gf == gate.ForEdit && len(paths) > 0 {
		open = store.Open
	}
	st, err := open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return exitFail
	}
	defer st.Close()
	ident := sessionIdentity(root)
	ownSession, ownActor := *session, *actor
	if ownSession == "" {
		ownSession = ident.SessionID
	}
	if ownActor == "" {
		ownActor = ident.Actor
	}
	res, err := gate.Evaluate(context.Background(), st, gate.Input{
		TaskID: *taskID, For: gf, Paths: []string(paths),
		SessionID: ownSession, Actor: ownActor,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return exitFail
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"ok": res.Allowed, "allowed": res.Allowed, "for": res.For,
		"task_id": res.TaskID, "violations": res.Violations,
		"rules": res.Rules, "warnings": res.Warnings, "claims": res.Claims,
	})
	if !res.Allowed {
		return exitGateBlocked
	}
	return exitOK
}
