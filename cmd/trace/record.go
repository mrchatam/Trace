package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

// cmdRecord appends one flight-recorder entry reported by an agent/harness:
//
//	trace record --type tool.call --task <id> --actor claude \
//	  --session <id> --summary "ran go test" --payload '{"tool":"bash","exit":0}'
func cmdRecord(root string, args []string) int {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	typ := fs.String("type", "", "event type (tool.call|command.run|file.edited|session.started|session.ended|agent.note|…)")
	taskID := fs.String("task", "", "task UUID this event belongs to")
	entityType := fs.String("entity-type", "", "entity type (with --entity-id)")
	entityID := fs.String("entity-id", "", "entity id (with --entity-type)")
	actor := fs.String("actor", "", "who acted (agent/operator name)")
	session := fs.String("session", "", "agent session id (default: TRACE_SESSION_ID/config)")
	parentSession := fs.String("parent-session", "", "parent session id")
	spawnedBy := fs.String("spawned-by", "", "actor that spawned this session")
	summary := fs.String("summary", "", "one-line description")
	payload := fs.String("payload", "", "JSON object with structured detail")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 || *typ == "" {
		fmt.Fprintf(os.Stderr, "usage: trace record --type <type> (--task <id> | --entity-type <t> --entity-id <id> | --session <id>) [--actor <a>] [--summary <text>] [--payload '<json object>']\n")
		return exitUsage
	}

	cfg, code := loadCaptureConfig(root, "record")
	if code != exitOK {
		return code
	}
	*actor = cfg.ApplyActorDefault(*actor)
	ident := cfg.ResolveSessionIdentity()
	if *session == "" {
		*session = ident.SessionID
	}
	if *parentSession == "" {
		*parentSession = ident.ParentSessionID
	}
	if *spawnedBy == "" {
		*spawnedBy = ident.SpawnedBy
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "record: %v\n", err)
		return exitFail
	}
	st, err := store.Open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "record: %v\n", err)
		return exitFail
	}
	defer st.Close()
	svc := domain.New(st)

	in := domain.RecordInput{
		Type:            *typ,
		TaskID:          *taskID,
		EntityType:      *entityType,
		EntityID:        *entityID,
		Actor:           *actor,
		SessionID:       *session,
		ParentSessionID: *parentSession,
		SpawnedBy:       *spawnedBy,
		Model:           ident.Model,
		Summary:         *summary,
	}
	if *payload != "" {
		in.Payload = json.RawMessage(*payload)
	}
	ev, err := svc.RecordEvent(context.Background(), in)
	if err != nil {
		fmt.Fprintf(os.Stderr, "record: %v\n", err)
		return exitFail
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "event": ev}); err != nil {
		fmt.Fprintf(os.Stderr, "record: %v\n", err)
		return exitFail
	}
	return exitOK
}

// cmdTimeline reads the flight-recorder history back, chronological order:
//
//	trace timeline [--task <id>] [--entity-type <t> --entity-id <id>] [--limit N]
func cmdTimeline(root string, args []string) int {
	fs := flag.NewFlagSet("timeline", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	taskID := fs.String("task", "", "only events for this task UUID")
	entityType := fs.String("entity-type", "", "entity type (with --entity-id)")
	entityID := fs.String("entity-id", "", "entity id (with --entity-type)")
	limit := fs.Int("limit", 0, "max entries (default 50, cap 500)")
	asJSON := fs.Bool("json", false, "JSON output (default: one human-readable line per event)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace timeline [--task <id>] [--entity-type <t> --entity-id <id>] [--limit N] [--json]\n")
		return exitUsage
	}

	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "timeline: %v\n", err)
		return exitFail
	}
	st, err := store.Open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "timeline: %v\n", err)
		return exitFail
	}
	defer st.Close()
	svc := domain.New(st)

	events, err := svc.Timeline(context.Background(), domain.TimelineInput{
		TaskID:     *taskID,
		EntityType: *entityType,
		EntityID:   *entityID,
		Limit:      *limit,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "timeline: %v\n", err)
		return exitFail
	}
	if events == nil {
		events = []domain.RecordedEvent{}
	}
	if *asJSON {
		resp := map[string]any{"ok": true, "events": events, "count": len(events)}
		if err := json.NewEncoder(os.Stdout).Encode(resp); err != nil {
			fmt.Fprintf(os.Stderr, "timeline: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	for _, ev := range events {
		var payload map[string]any
		_ = json.Unmarshal(ev.Payload, &payload)
		actor, _ := payload["actor"].(string)
		detail, _ := payload["summary"].(string)
		if detail == "" {
			detail, _ = payload["title"].(string)
		}
		if why, _ := payload["why"].(string); why != "" && detail != "" {
			detail += " — " + why
		}
		line := ev.TS + "  " + ev.Type
		if actor != "" {
			line += "  " + actor
		}
		if detail != "" {
			line += "  " + detail
		}
		fmt.Println(line)
	}
	return exitOK
}
