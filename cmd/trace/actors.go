package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/mrchatam/Trace/internal/domain"
)

// trace actors [--for <path>] [--task <ref>] [--json]
// trace claim --path <p>|--task <ref> [--ttl 2h] [--note …] [--json]
// trace claim list [--all] [--json] | trace claim release <claim-id>
//
// Concurrent actor coordination (#139/#140): advisory presence
// claims with expiry (gate warns on overlap, never blocks) and a
// relevance-scoped view of other actors' work. Identity defaults
// from TRACE_SESSION_ID/config like session commands.

func cmdActors(root string, args []string) int {
	fs := flag.NewFlagSet("actors", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	forPath := fs.String("for", "", "scope to this project-relative path (relevance filter)")
	taskID := fs.String("task", "", "scope to this task ref")
	session := fs.String("session", "", "own session id to exclude (default: env/config)")
	since := fs.Duration("since", 0, "recent-decisions window (default 168h)")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"for": true, "task": true, "session": true, "since": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace actors [--for <path>] [--task <ref>] [--since 168h] [--json]\n")
		return exitUsage
	}
	ident := sessionIdentity(root)
	own := *session
	if own == "" {
		own = ident.SessionID
	}
	st, svc, code := openGovernanceRead(root, "actors")
	if st == nil {
		return code
	}
	defer st.Close()
	res, err := svc.Actors(domain.ActorsInput{
		Path: *forPath, TaskID: *taskID,
		ExcludeSession: own, ExcludeActor: ident.Actor, Window: *since,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "actors: %v\n", err)
		return exitFail
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "actors_result": res})
		return exitOK
	}
	if len(res.Actors) == 0 {
		fmt.Println("no other actors present (no active claims in scope)")
	}
	for _, a := range res.Actors {
		fmt.Printf("%s session=%s", orUnset(a.Actor), orUnset(a.SessionID))
		if a.SpawnedBy != "" {
			fmt.Printf(" spawned_by=%s", a.SpawnedBy)
		}
		fmt.Println()
		for _, c := range a.Claims {
			fmt.Printf("  claim %s %s until %s", c.ID, claimWhat(c.TaskID, c.Path), c.ExpiresAt)
			if c.Note != "" {
				fmt.Printf(" (%s)", c.Note)
			}
			fmt.Println()
		}
	}
	if len(res.RecentDecisions) > 0 {
		fmt.Println("recent decisions in scope:")
		for _, d := range res.RecentDecisions {
			fmt.Printf("  %s %s (by %s, session %s)\n", d.ShortID, d.Title, orUnset(d.DecidedBy), orUnset(d.SessionID))
		}
	}
	return exitOK
}

func claimWhat(taskID, path string) string {
	what := path
	if taskID != "" {
		if what != "" {
			what += " / "
		}
		what += "task " + taskID
	}
	return what
}

func cmdClaim(root string, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "list":
			return cmdClaimList(root, args[1:])
		case "release":
			return cmdClaimRelease(root, args[1:])
		}
	}
	fs := flag.NewFlagSet("claim", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	path := fs.String("path", "", "project-relative path or glob being worked on")
	taskID := fs.String("task", "", "task ref being worked on")
	ttl := fs.Duration("ttl", 0, "claim lifetime (default 2h, max 168h; renew by claiming again)")
	note := fs.String("note", "", "one-line note for other actors")
	session := fs.String("session", "", "session id (default: env/config)")
	actor := fs.String("actor", "", "actor (default: env/config)")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{
		"path": true, "task": true, "ttl": true, "note": true, "session": true, "actor": true,
	})
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace claim --path <p> [--task <ref>] [--ttl 2h] [--note …] [--json]\n       trace claim list [--all] [--json]\n       trace claim release <claim-id> [--json]\n")
		return exitUsage
	}
	ident := sessionIdentity(root)
	pick := func(flagVal, identVal string) string {
		if flagVal != "" {
			return flagVal
		}
		return identVal
	}
	st, svc, code := openGovernance(root, "claim")
	if st == nil {
		return code
	}
	defer st.Close()
	res, err := svc.ClaimWork(domain.ClaimWorkInput{
		SessionID: pick(*session, ident.SessionID), Actor: pick(*actor, ident.Actor),
		TaskID: *taskID, Path: *path, Note: *note, TTL: *ttl,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "claim: %v\n", err)
		return exitFail
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "claim_result": res})
		return exitOK
	}
	verb := "claimed"
	if res.Renewed {
		verb = "renewed"
	}
	fmt.Printf("%s %s %s until %s\n", verb, res.Claim.ID,
		claimWhat(res.Claim.TaskID, res.Claim.Path), res.Claim.ExpiresAt)
	for _, w := range res.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
	return exitOK
}

func cmdClaimList(root string, args []string) int {
	fs := flag.NewFlagSet("claim list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	all := fs.Bool("all", false, "include expired/released claims")
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return exitUsage
	}
	st, svc, code := openGovernanceRead(root, "claim")
	if st == nil {
		return code
	}
	defer st.Close()
	claims, err := svc.ActiveClaims()
	if *all {
		claims, err = svc.AllClaims()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "claim list: %v\n", err)
		return exitFail
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "claims": claims, "count": len(claims)})
		return exitOK
	}
	if len(claims) == 0 {
		fmt.Println("no active claims")
	}
	now := time.Now().UTC()
	for _, c := range claims {
		state := "active"
		if c.ReleasedAt != "" {
			state = "released"
		} else if exp, err := time.Parse(time.RFC3339Nano, c.ExpiresAt); err != nil || !exp.After(now) {
			state = "expired"
		}
		fmt.Printf("%s [%s] %s session=%s %s until %s\n", c.ID, state,
			orUnset(c.Actor), orUnset(c.SessionID), claimWhat(c.TaskID, c.Path), c.ExpiresAt)
	}
	return exitOK
}

func cmdClaimRelease(root string, args []string) int {
	fs := flag.NewFlagSet("claim release", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	session := fs.String("session", "", "owning session id (default: env/config)")
	asJSON := fs.Bool("json", false, "JSON output")
	args = flagsFirst(args, map[string]bool{"session": true})
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: trace claim release <claim-id> [--json]\n")
		return exitUsage
	}
	own := *session
	if own == "" {
		own = sessionIdentity(root).SessionID
	}
	st, svc, code := openGovernance(root, "claim")
	if st == nil {
		return code
	}
	defer st.Close()
	c, err := svc.ReleaseClaim(fs.Arg(0), own)
	if err != nil {
		fmt.Fprintf(os.Stderr, "claim release: %v\n", err)
		return exitFail
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "claim": c})
		return exitOK
	}
	fmt.Printf("released %s\n", c.ID)
	return exitOK
}
