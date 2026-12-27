package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mrchatam/Trace/internal/domain"
)

// cmdRoute implements `trace route --task <ref>|--text <desc>|--for
// <path>… [--json] [--limit N] [--record] [--record-decision]`:
// deterministic skill/tool routing (#50) from task text, touched
// paths, governing decisions and custom routes in
// .trace/config.json ("routes": [{name,kind,when,paths,command,
// reason,priority}]). Ranked recommendations with reasons; advisory,
// writes nothing unless --record (route.recommended event) and/or
// --record-decision (agent-authority decision). MCP mirror:
// trace_decide action=route.
func cmdRoute(root string, args []string) int {
	fs := flag.NewFlagSet("route", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	taskRef := fs.String("task", "", "task ref (short id T<n>, UUID/prefix, or exact title)")
	text := fs.String("text", "", "free-form task description")
	limit := fs.Int("limit", 0, "max recommendations (default 8, max 20)")
	record := fs.Bool("record", false, "record routing as a route.recommended flight-recorder event")
	recordDecision := fs.Bool("record-decision", false, "also record routing as an agent-authority decision")
	by := fs.String("by", "", "claimed actor for --record/--record-decision (default: config actor)")
	asJSON := fs.Bool("json", false, "JSON output")
	var paths stringListFlag
	fs.Var(&paths, "for", "path the work will touch (repeatable)")
	fs.Var(&paths, "path", "alias of --for (repeatable)")
	args = flagsFirst(args, map[string]bool{
		"task": true, "text": true, "limit": true, "by": true, "for": true, "path": true,
	})
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	// Positional words are treated as task text, so
	// `trace route fix the auth bug` works.
	if fs.NArg() > 0 {
		joined := strings.Join(fs.Args(), " ")
		if *text == "" {
			*text = joined
		} else {
			*text += " " + joined
		}
	}
	if *taskRef == "" && strings.TrimSpace(*text) == "" && len(paths) == 0 {
		fmt.Fprintf(os.Stderr, "usage: trace route --task <ref> | --text <description> | --for <path>… [--limit N] [--record] [--record-decision] [--json]\n")
		return exitUsage
	}
	cfg, code := loadCaptureConfig(root, "route")
	if code != exitOK {
		return code
	}
	st, svc, code := openGovernance(root, "route")
	if st == nil {
		return code
	}
	defer st.Close()
	ident := cfg.ResolveSessionIdentity()
	actor := *by
	if actor == "" {
		actor = cfg.Actor
	}
	res, err := svc.Route(context.Background(), domain.RouteInput{
		TaskRef: *taskRef, Text: *text, Paths: paths, Limit: *limit,
		Custom: cfg.Routes, Record: *record, RecordDecision: *recordDecision,
		Actor: actor, Model: cfg.DefaultModel,
		SessionID: ident.SessionID, ParentSessionID: ident.ParentSessionID, SpawnedBy: ident.SpawnedBy,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "route: %v\n", err)
		return exitFail
	}
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "route": res}); err != nil {
			fmt.Fprintf(os.Stderr, "route: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	if res.Task != nil {
		fmt.Printf("route for %s %q [%s]\n", firstNonEmpty(res.Task.ShortID, res.Task.ID), res.Task.Title, res.Task.WorkState)
	} else if res.Text != "" {
		fmt.Printf("route for %q\n", res.Text)
	}
	if len(res.Paths) > 0 {
		fmt.Printf("paths: %s\n", strings.Join(res.Paths, ", "))
	}
	if len(res.Governing) > 0 {
		fmt.Printf("governing: %s\n", strings.Join(res.Governing, ", "))
	}
	for _, w := range res.Warnings {
		fmt.Printf("⚠ %s\n", w)
	}
	for _, r := range res.Recommendations {
		line := fmt.Sprintf("%d. %s [%s · score %d · %s]", r.Rank, r.Name, r.Kind, r.Score, r.Source)
		if r.Command != "" {
			line += "  " + r.Command
		}
		fmt.Println(line)
		for _, reason := range r.Reasons {
			fmt.Printf("   - %s\n", reason)
		}
	}
	if res.RecordedEventID != "" {
		fmt.Printf("recorded: route.recommended event %s\n", res.RecordedEventID)
	}
	if res.DecisionRef != "" {
		fmt.Printf("recorded: decision %s\n", res.DecisionRef)
	}
	fmt.Println(res.Note)
	return exitOK
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
