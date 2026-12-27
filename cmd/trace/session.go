package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/mrchatam/Trace/internal/config"
	"github.com/mrchatam/Trace/internal/domain"
)

// trace session start|end|show|lineage, trace whoami
// Spawn lineage (#137): parent harness sets TRACE_SESSION_ID +
// TRACE_PARENT_SESSION_ID + TRACE_SPAWNED_BY for child agents;
// config session_id/parent_session_id/spawned_by is the fallback.
func cmdSession(root string, args []string) int {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "usage: trace session start|end|show <session-id>|lineage <decision-ref> [--json] | trace whoami [--json]\n")
		return exitUsage
	}
	switch args[0] {
	case "start":
		return cmdSessionStart(root, args[1:])
	case "end":
		return cmdSessionEnd(root, args[1:])
	case "show":
		return cmdSessionShow(root, args[1:])
	case "lineage":
		return cmdSessionLineage(root, args[1:])
	default:
		fmt.Fprintf(os.Stderr, "session: unknown subcommand %q (start|end|show|lineage)\n", args[0])
		return exitUsage
	}
}

func sessionIdentity(root string) config.SessionIdentity {
	cfg, _ := loadCaptureConfig(root, "session")
	return cfg.ResolveSessionIdentity()
}

func cmdWhoami(root string, args []string) int {
	fs := flag.NewFlagSet("whoami", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return exitUsage
	}
	id := sessionIdentity(root)
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "identity": id})
		return exitOK
	}
	fmt.Printf("actor: %s\nmodel: %s\nsession_id: %s\nparent_session_id: %s\nspawned_by: %s\n",
		orUnset(id.Actor), orUnset(id.Model), orUnset(id.SessionID), orUnset(id.ParentSessionID), orUnset(id.SpawnedBy))
	return exitOK
}

func orUnset(s string) string {
	if s == "" {
		return "(unset)"
	}
	return s
}

func cmdSessionStart(root string, args []string) int {
	fs := flag.NewFlagSet("session start", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	id := fs.String("id", "", "session id (default: env/config, else generated)")
	actor := fs.String("actor", "", "actor running this session")
	model := fs.String("model", "", "model/agent")
	parent := fs.String("parent-session", "", "parent session id")
	spawnedBy := fs.String("spawned-by", "", "actor that spawned this session")
	summary := fs.String("summary", "", "one-line summary")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"id": true, "actor": true, "model": true, "parent-session": true, "spawned-by": true, "summary": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return exitUsage
	}
	ident := sessionIdentity(root)
	pick := func(flagVal, identVal string) string {
		if flagVal != "" {
			return flagVal
		}
		return identVal
	}
	st, svc, code := openGovernance(root, "session")
	if st == nil {
		return code
	}
	defer st.Close()
	out, err := svc.StartSession(domain.SessionInput{
		ID: pick(*id, ident.SessionID), Actor: pick(*actor, ident.Actor),
		Model: pick(*model, ident.Model), ParentSessionID: pick(*parent, ident.ParentSessionID),
		SpawnedBy: pick(*spawnedBy, ident.SpawnedBy), Summary: *summary,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "session start: %v\n", err)
		return exitFail
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "session": out})
		return exitOK
	}
	fmt.Printf("session %s started (actor=%s parent=%s spawned_by=%s)\n", out.ID, orUnset(out.Actor), orUnset(out.ParentSessionID), orUnset(out.SpawnedBy))
	fmt.Printf("export TRACE_SESSION_ID=%s\n", out.ID)
	return exitOK
}

func cmdSessionEnd(root string, args []string) int {
	fs := flag.NewFlagSet("session end", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	summary := fs.String("summary", "", "one-line summary")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"summary": true})
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		return exitUsage
	}
	id := sessionIdentity(root).SessionID
	if fs.NArg() == 1 {
		id = fs.Arg(0)
	}
	st, svc, code := openGovernance(root, "session")
	if st == nil {
		return code
	}
	defer st.Close()
	out, err := svc.EndSession(id, sessionIdentity(root).Actor, *summary)
	if err != nil {
		fmt.Fprintf(os.Stderr, "session end: %v\n", err)
		return exitFail
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "session": out})
		return exitOK
	}
	fmt.Printf("session %s ended\n", out.ID)
	return exitOK
}

func cmdSessionShow(root string, args []string) int {
	fs := flag.NewFlagSet("session show", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace session show <session-id> [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernanceRead(root, "session")
	if st == nil {
		return code
	}
	defer st.Close()
	out, err := svc.LineageForSession(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "session show: %v\n", err)
		return exitFail
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "lineage": out})
		return exitOK
	}
	fmt.Printf("session %s actor=%s model=%s spawned_by=%s\n", out.Session.ID, orUnset(out.Session.Actor), orUnset(out.Session.Model), orUnset(out.Session.SpawnedBy))
	fmt.Print("chain: ")
	for i, c := range out.Chain {
		if i > 0 {
			fmt.Print(" -> ")
		}
		fmt.Print(c.ID)
	}
	fmt.Printf("\ndecisions: %d events: %d children: %d\n", len(out.Decisions), len(out.Events), len(out.Children))
	for _, d := range out.Decisions {
		fmt.Printf("  %s %s (by %s)\n", d.ShortID, d.Title, d.DecidedBy)
	}
	return exitOK
}

func cmdSessionLineage(root string, args []string) int {
	fs := flag.NewFlagSet("session lineage", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace session lineage <decision-ref> [--json]\n")
		return exitUsage
	}
	st, svc, code := openGovernanceRead(root, "session")
	if st == nil {
		return code
	}
	defer st.Close()
	out, err := svc.LineageForDecision(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "session lineage: %v\n", err)
		return exitFail
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "lineage": out})
		return exitOK
	}
	d := out.Decision
	fmt.Printf("%s %s\n  decided_by=%s model=%s session=%s spawned_by=%s\n",
		d.ShortID, d.Title, orUnset(d.DecidedBy), orUnset(d.DecidedByModel), orUnset(d.SessionID), orUnset(d.SpawnedBy))
	for _, c := range out.Chain {
		fmt.Printf("  session %s actor=%s model=%s parent=%s spawned_by=%s\n",
			c.ID, orUnset(c.Actor), orUnset(c.Model), orUnset(c.ParentSessionID), orUnset(c.SpawnedBy))
	}
	return exitOK
}
