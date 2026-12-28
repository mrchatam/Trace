package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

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
	if len(args) > 0 && args[0] == "compact" {
		return cmdTimelineCompact(root, args[1:])
	}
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
	st, err := openReadStore(abs)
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

// cmdTimelineCompact implements `trace timeline compact` (#34-36):
// fold old/duplicate non-governance recorder events into per-entity
// timeline.compacted summaries. Decision/governance events are never
// deleted. Without --before/--keep the retention policy from
// .trace/config.json (timeline_retention_days / timeline_keep_events)
// applies; with neither flag nor policy it is a usage error —
// compaction is destructive and never runs on a guessed policy.
func cmdTimelineCompact(root string, args []string) int {
	fs := flag.NewFlagSet("timeline compact", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	beforeFlag := fs.String("before", "", "summarize non-governance events before this date (YYYY-MM-DD or RFC3339)")
	keepFlag := fs.Int("keep", -1, "keep only the newest N non-governance events (governance always kept)")
	dryRun := fs.Bool("dry-run", false, "report what would be compacted; delete/append nothing")
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace timeline compact [--before YYYY-MM-DD|--keep N] [--dry-run] [--json]\n")
		return exitUsage
	}
	if *beforeFlag != "" && *keepFlag >= 0 {
		fmt.Fprintf(os.Stderr, "timeline compact: --before and --keep are mutually exclusive (set both in config for a union policy)\n")
		return exitUsage
	}
	if *keepFlag < -1 {
		fmt.Fprintf(os.Stderr, "timeline compact: --keep must be >= 0\n")
		return exitUsage
	}
	cfg, code := loadCaptureConfig(root, "timeline compact")
	if code != exitOK {
		return code
	}
	in := domain.CompactInput{DryRun: *dryRun, Actor: cfg.Actor}
	switch {
	case *beforeFlag != "":
		before, err := parseCompactBefore(*beforeFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "timeline compact: %v\n", err)
			return exitUsage
		}
		in.Before = &before
	case *keepFlag >= 0:
		in.Keep = keepFlag
	default:
		if cfg.TimelineRetentionDays > 0 {
			before := time.Now().AddDate(0, 0, -cfg.TimelineRetentionDays)
			in.Before = &before
		}
		if cfg.TimelineKeepEvents > 0 {
			keep := cfg.TimelineKeepEvents
			in.Keep = &keep
		}
		if in.Before == nil && in.Keep == nil {
			fmt.Fprintf(os.Stderr, "usage: trace timeline compact [--before YYYY-MM-DD|--keep N] [--dry-run] [--json] (or set timeline_retention_days/timeline_keep_events via trace config set)\n")
			return exitUsage
		}
	}
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "timeline compact: %v\n", err)
		return exitFail
	}
	st, err := store.Open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "timeline compact: %v\n", err)
		return exitFail
	}
	defer st.Close()
	rep, err := domain.New(st).CompactTimeline(context.Background(), in)
	if err != nil {
		fmt.Fprintf(os.Stderr, "timeline compact: %v\n", err)
		return exitFail
	}
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "compact": rep}); err != nil {
			fmt.Fprintf(os.Stderr, "timeline compact: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	verb := "compacted"
	if rep.DryRun {
		verb = "would compact"
	}
	fmt.Printf("%s %d events (%d summarized, %d identical duplicates) into %d summaries; %d governance events protected, %d events remain of %d scanned\n",
		verb, rep.Compacted+rep.Deduped, rep.Compacted, rep.Deduped, rep.SummariesCreated, rep.Protected, rep.Remaining, rep.Scanned)
	for _, sum := range rep.Summaries {
		types := make([]string, 0, len(sum.Types))
		for typ, n := range sum.Types {
			types = append(types, fmt.Sprintf("%s×%d", typ, n))
		}
		sort.Strings(types)
		fmt.Printf("  %s %s: %d removed (%s) %s..%s\n",
			sum.EntityType, sum.EntityID, sum.Removed, strings.Join(types, ", "), sum.FromTS, sum.ToTS)
	}
	if rep.SkippedSingletons > 0 {
		fmt.Printf("  %d lone candidate(s) left as-is (summarizing one event gains nothing)\n", rep.SkippedSingletons)
	}
	fmt.Println(rep.Note)
	return exitOK
}

// parseCompactBefore accepts YYYY-MM-DD (local midnight) or RFC3339.
func parseCompactBefore(v string) (time.Time, error) {
	if t, err := time.ParseInLocation("2006-01-02", v, time.Local); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("--before %q: want YYYY-MM-DD or RFC3339 timestamp", v)
}
