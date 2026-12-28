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

func cmdAdd(root string, args []string) int {
	if len(args) < 1 {
		fmt.Fprintf(os.Stderr, "usage: trace add <kind> --title <title> [flags]\n")
		return exitUsage
	}
	kind := args[0]
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	title := fs.String("title", "", "entity title (required)")
	body := fs.String("body", "", "entity body")
	id := fs.String("id", "", "optional UUID; must not already exist unless --replace (decisions: never overwritten)")
	replace := fs.Bool("replace", false, "allow overwriting an existing non-decision entity with the same --id (decisions are never overwritten)")
	sourceType := fs.String("source-type", "", "provenance source_type")
	confidence := fs.Float64("confidence", 0, "provenance confidence")
	status := fs.String("status", "", "provenance status")
	goalID := fs.String("goal-id", "", "goal ref: short id G<n>, UUID/prefix, or exact title (task only)")
	fromDiscovery := fs.String("from-discovery", "", "promote BLOCKING discovery id into a linked task (task only)")
	severity := fs.String("severity", "", "discovery severity: INFO|PLAN_AFFECTING|BLOCKING (default INFO)")
	// Decision governance flags (decision only; delegates to Decide).
	rule := fs.String("rule", "", "enforceable rule statement (decision only, required)")
	why := fs.String("why", "", "rationale (decision only; default: --body)")
	parent := fs.String("parent", "", "parent decision ref: short id D<n>, UUID/prefix, or exact title (decision only)")
	layer := fs.Int("layer", -1, "layer (decision only; default parent+1 or 0)")
	authority := fs.String("authority", "", "user|agent|provisional (decision only)")
	by := fs.String("by", "", "claimed actor: user[:name]|agent[:name] (decision only)")
	var appliesTo stringListFlag
	fs.Var(&appliesTo, "applies-to", "path glob this decision governs (decision only, repeatable)")
	if err := fs.Parse(args[1:]); err != nil {
		return exitUsage
	}
	if strings.TrimSpace(*title) == "" && !(kind == "task" && strings.TrimSpace(*fromDiscovery) != "") {
		fmt.Fprintf(os.Stderr, "add: --title is required\n")
		return exitUsage
	}

	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "add: %v\n", err)
		return exitFail
	}
	st, err := store.Open(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "add: %v\n", err)
		return exitFail
	}
	defer st.Close()
	svc, err := domain.NewForProject(st, abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "add: %v\n", err)
		return exitFail
	}
	ctx := context.Background()

	// Mirror MCP trace_add fail-closed guards (#150/#151): a supplied
	// id must be a UUID, and an existing id is refused unless
	// --replace, instead of silently overwriting via upsert.
	created := true
	if strings.TrimSpace(*fromDiscovery) == "" {
		normalizedKind, err := domain.NormalizeAddKind(kind)
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitUsage
		}
		kind = normalizedKind
		entityID, err := domain.ValidateEntityID("id", *id)
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitUsage
		}
		*id = entityID
		if entityID != "" {
			exists, err := svc.EntityExists(ctx, kind, entityID)
			if err != nil {
				fmt.Fprintf(os.Stderr, "add: %v\n", err)
				return exitFail
			}
			if exists {
				if kind == "decision" {
					fmt.Fprintf(os.Stderr, "add: decision %q already exists; decisions are never overwritten in place (--replace does not apply) — supersede it, propose a change, retire it, or relayer it instead\n", entityID)
					return exitFail
				}
				if !*replace {
					fmt.Fprintf(os.Stderr, "add: %s %q already exists; pass --replace to overwrite it (or omit --id to create a new entity)\n", kind, entityID)
					return exitFail
				}
				created = false
			}
		}
	}

	var outID, outType, outShortID string
	switch kind {
	case "goal":
		g, err := svc.CreateGoal(ctx, domain.GoalInput{
			ID: *id, Title: *title, Body: *body,
			SourceType: *sourceType, Confidence: *confidence, Status: *status,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitFail
		}
		outID, outType, outShortID = g.ID, domain.EntityGoal, g.ShortID
	case "task":
		if strings.TrimSpace(*fromDiscovery) != "" {
			taskID, _, err := svc.PromoteBlockingDiscovery(ctx, *fromDiscovery, *goalID)
			if err != nil {
				fmt.Fprintf(os.Stderr, "add: %v\n", err)
				return exitFail
			}
			outID, outType = taskID, domain.EntityTask
			if t, err := svc.GetTask(ctx, taskID); err == nil {
				outShortID = t.ShortID
			}
			break
		}
		var gid *string
		if *goalID != "" {
			g := *goalID
			gid = &g
		}
		actor := *by
		if actor == "" {
			if cfg, code := loadCaptureConfig(root, "add task"); code == exitOK {
				actor = cfg.Actor
			}
		}
		t, err := svc.CreateTask(ctx, domain.TaskInput{
			ID: *id, GoalID: gid, Title: *title, Body: *body,
			SourceType: *sourceType, Confidence: *confidence, Status: *status,
			Actor: actor,
			// WorkState omitted → PENDING; use transition for DONE
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitFail
		}
		outID, outType, outShortID = t.ID, domain.EntityTask, t.ShortID
	case "decision":
		// Decisions are governed rules, not bare entities: route through
		// Decide so authority/lifecycle/scopes are always recorded.
		if strings.TrimSpace(*rule) == "" {
			fmt.Fprintf(os.Stderr, "add decision: --rule is required; decisions are governed rules — use `trace decide \"<title>\" --rule \"…\" --why \"…\" --by user|agent` (or add decision with --rule/--why/--parent/--layer/--authority/--applies-to/--by)\n")
			return exitUsage
		}
		rationale := *why
		if rationale == "" {
			rationale = *body
		}
		in := domain.DecideInput{
			ID: *id, Title: *title, Rule: *rule, Why: rationale,
			ParentID: *parent, Authority: *authority,
			AppliesTo: appliesTo, Actor: *by,
		}
		if *layer >= 0 {
			in.Layer = layer
		}
		cfg, code := loadCaptureConfig(root, "add decision")
		if code != exitOK {
			return code
		}
		in.Actor, in.Authority, in.AppliesTo = cfg.ApplyDecisionDefaults(in.Actor, in.Authority, in.AppliesTo)
		d, err := svc.Decide(userCtx(root), in)
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitFail
		}
		outID, outType, outShortID = d.ID, domain.EntityDecision, d.ShortID
	case "assumption":
		a, err := svc.CreateAssumption(ctx, domain.AssumptionInput{
			ID: *id, Title: *title, Body: *body,
			SourceType: *sourceType, Confidence: *confidence, Status: *status,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitFail
		}
		outID, outType = a.ID, domain.EntityAssumption
	case "discovery":
		d, err := svc.CreateDiscovery(ctx, domain.DiscoveryInput{
			ID: *id, Title: *title, Body: *body,
			SourceType: *sourceType, Confidence: *confidence, Status: *status,
			Severity: *severity,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitFail
		}
		outID, outType = d.ID, domain.EntityDiscovery
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"ok": true, "type": outType, "id": outID, "created": created, "severity": d.Severity,
		})
		return exitOK
	case "plan-change":
		p, err := svc.CreatePlanChange(ctx, domain.PlanChangeInput{
			ID: *id, Title: *title, Body: *body,
			SourceType: *sourceType, Confidence: *confidence, Status: *status,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitFail
		}
		outID, outType = p.ID, domain.EntityPlanChange
	case "claim":
		c, err := svc.CreateClaim(ctx, domain.ClaimInput{
			ID: *id, Title: *title, Body: *body,
			SourceType: *sourceType, Confidence: *confidence, Status: *status,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitFail
		}
		outID, outType = c.ID, domain.EntityClaim
	case "evidence":
		e, err := svc.CreateEvidence(ctx, domain.EvidenceInput{
			ID: *id, Title: *title, Body: *body,
			SourceType: *sourceType, Confidence: *confidence, Status: *status,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "add: %v\n", err)
			return exitFail
		}
		outID, outType = e.ID, domain.EntityEvidence
	default:
		fmt.Fprintf(os.Stderr, "add: unknown kind %q\n", kind)
		return exitUsage
	}

	out := map[string]any{"ok": true, "type": outType, "id": outID, "created": created}
	if outShortID != "" {
		out["short_id"] = outShortID
	}
	enc := json.NewEncoder(os.Stdout)
	_ = enc.Encode(out)
	return exitOK
}
