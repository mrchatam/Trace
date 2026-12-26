package domain_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

const (
	mergeGoalID  = "11111111-2222-4333-8444-555555555501"
	mergeGoal2ID = "11111111-2222-4333-8444-555555555502"
	mergeTaskID  = "11111111-2222-4333-8444-555555555503"
	mergeDecID   = "11111111-2222-4333-8444-555555555504"
	mergeDec2ID  = "11111111-2222-4333-8444-555555555505"
	mergeDiscID  = "11111111-2222-4333-8444-555555555506"
	mergeScopeID = "11111111-2222-4333-8444-555555555507"
	mergeFindID  = "11111111-2222-4333-8444-555555555508"
	mergeAltID   = "11111111-2222-4333-8444-555555555509"
	mergeReconID = "11111111-2222-4333-8444-555555555510"
	mergeEventID = "11111111-2222-4333-8444-555555555511"
)

func mergeDoc() domain.SeedDocument {
	return domain.SeedDocument{
		Version: 1,
		Goals:   []domain.SeedEntity{{ID: mergeGoalID, ShortID: "G1", Title: "Goal", Body: "g"}},
		Tasks:   []domain.SeedTask{{ID: mergeTaskID, ShortID: "T1", Title: "Task", Body: "t", GoalID: mergeGoalID}},
		Decisions: []domain.SeedEntity{{
			ID: mergeDecID, ShortID: "D1", Title: "Decision", Body: "why",
			Layer: 1, Rule: "do x", DecidedBy: "ali", ChangeAuthority: "user",
			Lifecycle: "accepted", AppliesTo: []string{"cmd/**"},
		}},
		Discoveries: []domain.SeedEntity{{ID: mergeDiscID, Title: "Disc", Body: "d"}},
		Scopes:      []domain.SeedScope{{ID: mergeScopeID, Slug: "core", Title: "Core", Kind: "layer"}},
		Links: []domain.SeedLink{
			{Rel: domain.RelGoalHasTaskEvent, From: mergeGoalID, To: mergeTaskID},
			{Rel: domain.RelDecisionAffectsTask, From: mergeDecID, To: mergeTaskID},
			{Rel: domain.RelScopeMember, From: mergeTaskID, To: mergeScopeID},
		},
		Findings: []domain.SeedFinding{{
			ID: mergeFindID, DecisionID: mergeDecID, ImpactClass: "SAFE",
			Kind: "AFFECTED_WORK", Uncertainty: "KNOWN", Body: "f",
		}},
		Alternatives: []domain.SeedAlternative{{
			ID: mergeAltID, DecisionID: mergeDecID, Title: "Alt", Body: "a", Recommended: true,
		}},
		DecisionReconsiderations: []domain.SeedDecisionReconsideration{{
			ID: mergeReconID, DecisionID: mergeDecID, Trigger: store.ReconsiderTriggerNewEvidence,
			Status: store.ReconsiderStatusOpen, Reason: "r",
		}},
		Events: []domain.SeedEvent{{
			ID: mergeEventID, TS: "2026-01-01T00:00:00Z", Type: "entity.created",
			EntityType: "goal", EntityID: mergeGoalID, Payload: json.RawMessage(`{"title":"Goal"}`),
		}},
	}
}

func TestSeedMergeInsertThenIdenticalSkip(t *testing.T) {
	ctx := context.Background()
	svc, st := openDomain(t)
	doc := mergeDoc()

	sum, err := svc.MergeSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if sum.HasConflicts() || len(sum.ShortIDRemaps) != 0 {
		t.Fatalf("first merge conflicts/remaps: %+v", sum)
	}
	for kind, want := range map[string]int{
		"goal": 1, "task": 1, "decision": 1, "discovery": 1, "scope": 1,
		"link":                     2, // goal_has_task already satisfied by the task insert "finding": 1, "alternative": 1,
		"decision_reconsideration": 1, "event": 1,
	} {
		if got := sum.Counts[kind].Inserted; got != want {
			t.Fatalf("inserted %s = %d want %d (%+v)", kind, got, want, sum.Counts)
		}
	}
	if st.ShortIDFor("decision", mergeDecID) != "D1" {
		t.Fatalf("short id not preserved: %q", st.ShortIDFor("decision", mergeDecID))
	}

	// Merging the same document again: everything identical -> skipped,
	// including the event (idempotent by id) and union links.
	sum, err = svc.MergeSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if sum.HasConflicts() {
		t.Fatalf("re-merge conflicts: %+v", sum.Conflicts)
	}
	for kind, c := range sum.Counts {
		if c.Inserted != 0 {
			t.Fatalf("re-merge inserted %s: %+v", kind, c)
		}
	}
	if sum.Counts["decision"].Skipped != 1 || sum.Counts["link"].Skipped != 3 ||
		sum.Counts["event"].Skipped != 1 {
		t.Fatalf("re-merge skip counts: %+v", sum.Counts)
	}
	events, err := st.ListAllEvents()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.ID == mergeEventID {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("event duplicated: %d copies", n)
	}

	// Merging the store's own export back is also all skips.
	exported, err := domain.BuildSeedDocument(ctx, st, domain.ExportOpts{IncludeEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	sum, err = svc.MergeSeedDocument(ctx, exported)
	if err != nil {
		t.Fatal(err)
	}
	if sum.HasConflicts() {
		t.Fatalf("own-export merge conflicts: %+v", sum.Conflicts)
	}
	for kind, c := range sum.Counts {
		if c.Inserted != 0 {
			t.Fatalf("own-export merge inserted %s: %+v", kind, c)
		}
	}
}

func TestSeedMergeConflictNoOverwrite(t *testing.T) {
	ctx := context.Background()
	svc, st := openDomain(t)
	if _, err := svc.MergeSeedDocument(ctx, mergeDoc()); err != nil {
		t.Fatal(err)
	}

	doc := mergeDoc()
	doc.Goals[0].Body = "changed"
	doc.Decisions[0].Title = "Renamed"
	doc.Decisions[0].Rule = "do y"
	doc.Decisions[0].AppliesTo = []string{"internal/**"} // must NOT union into conflicted decision
	doc.Findings[0].Body = "changed"
	doc.Alternatives[0].Recommended = false
	doc.DecisionReconsiderations[0].Reason = "changed"
	doc.Events[0].Payload = json.RawMessage(`{"title":"Other"}`)
	// A non-conflicting new record still applies.
	doc.Discoveries = append(doc.Discoveries, domain.SeedEntity{
		ID: "11111111-2222-4333-8444-555555555512", Title: "New disc",
	})

	sum, err := svc.MergeSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if !sum.HasConflicts() {
		t.Fatal("want conflicts")
	}
	byKind := map[string]domain.SeedMergeConflict{}
	for _, c := range sum.Conflicts {
		byKind[c.Kind] = c
	}
	if c := byKind["goal"]; c.ID != mergeGoalID || c.ShortID != "G1" ||
		strings.Join(c.Fields, ",") != "body" {
		t.Fatalf("goal conflict: %+v", c)
	}
	if c := byKind["decision"]; c.ShortID != "D1" ||
		strings.Join(c.Fields, ",") != "rule,title" {
		t.Fatalf("decision conflict: %+v", c)
	}
	for _, kind := range []string{"finding", "alternative", "decision_reconsideration", "event"} {
		if _, ok := byKind[kind]; !ok {
			t.Fatalf("missing %s conflict in %+v", kind, sum.Conflicts)
		}
		if sum.Counts[kind].Conflicts != 1 {
			t.Fatalf("%s conflict count: %+v", kind, sum.Counts[kind])
		}
	}
	if sum.Counts["discovery"].Inserted != 1 || sum.Counts["discovery"].Skipped != 1 {
		t.Fatalf("discovery counts: %+v", sum.Counts["discovery"])
	}

	// Stored rows untouched.
	g, _ := st.GetGoal(mergeGoalID)
	if g.Body != "g" {
		t.Fatalf("goal overwritten: %+v", g)
	}
	d, _ := st.GetDecision(mergeDecID)
	if d.Title != "Decision" || d.Rule != "do x" {
		t.Fatalf("decision overwritten: %+v", d)
	}
	scopes, _ := st.DecisionScopesFor(mergeDecID)
	if len(scopes) != 1 || scopes[0] != "cmd/**" {
		t.Fatalf("conflicted decision applies_to mutated: %v", scopes)
	}
	f, _ := st.GetDecisionImpactFinding(mergeFindID)
	if f.Body != "f" {
		t.Fatalf("finding overwritten: %+v", f)
	}
}

func TestSeedMergeUnionLinksScopesAppliesTo(t *testing.T) {
	ctx := context.Background()
	svc, st := openDomain(t)
	if _, err := svc.MergeSeedDocument(ctx, mergeDoc()); err != nil {
		t.Fatal(err)
	}
	// Same decision, extra applies_to pattern; new decision + relation;
	// existing links repeated (skip) plus one new link.
	doc := domain.SeedDocument{
		Version: 1,
		Decisions: []domain.SeedEntity{
			{
				ID: mergeDecID, ShortID: "D1", Title: "Decision", Body: "why",
				Layer: 1, Rule: "do x", DecidedBy: "ali", ChangeAuthority: "user",
				Lifecycle: "accepted", AppliesTo: []string{"cmd/**", "internal/**"},
			},
			{ID: mergeDec2ID, Title: "Second", Layer: 1, Rule: "do z", ChangeAuthority: "agent", Lifecycle: "accepted"},
		},
		Links: []domain.SeedLink{
			{Rel: domain.RelDecisionAffectsTask, From: mergeDecID, To: mergeTaskID},
			{Rel: domain.RelDecisionAffectsTask, From: mergeDec2ID, To: mergeTaskID},
		},
		DecisionRelations: []domain.SeedDecisionRelation{
			{FromID: mergeDec2ID, ToID: mergeDecID, Kind: "refines"},
		},
	}
	sum, err := svc.MergeSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if sum.HasConflicts() {
		t.Fatalf("conflicts: %+v", sum.Conflicts)
	}
	if sum.Counts["decision"].Skipped != 1 || sum.Counts["decision"].Inserted != 1 ||
		sum.Counts["link"].Inserted != 1 || sum.Counts["link"].Skipped != 1 ||
		sum.Counts["decision_relation"].Inserted != 1 {
		t.Fatalf("counts: %+v", sum.Counts)
	}
	scopes, _ := st.DecisionScopesFor(mergeDecID)
	if len(scopes) != 2 {
		t.Fatalf("applies_to not unioned: %v", scopes)
	}
	// Relation union is idempotent.
	sum, err = svc.MergeSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Counts["decision_relation"].Skipped != 1 || sum.Counts["link"].Inserted != 0 {
		t.Fatalf("re-merge counts: %+v", sum.Counts)
	}
}

func TestSeedMergeShortIDRemapAndScopeSlugConflict(t *testing.T) {
	ctx := context.Background()
	svc, st := openDomain(t)
	// Occupy D1 with a different decision.
	if _, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Local", Rule: "r", Why: "w", Authority: "agent",
	}); err != nil {
		t.Fatal(err)
	}
	doc := domain.SeedDocument{
		Version: 1,
		Decisions: []domain.SeedEntity{{
			ID: mergeDecID, ShortID: "D1", Title: "Imported", Layer: 1,
			Rule: "do x", ChangeAuthority: "agent", Lifecycle: "accepted",
		}},
		Scopes: []domain.SeedScope{{ID: mergeScopeID, Slug: "core", Title: "Core", Kind: "layer"}},
	}
	sum, err := svc.MergeSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.ShortIDRemaps) != 1 || sum.ShortIDRemaps[0].Requested != "D1" ||
		sum.ShortIDRemaps[0].Assigned == "D1" || sum.Counts["decision"].Remaps != 1 {
		t.Fatalf("remaps: %+v counts %+v", sum.ShortIDRemaps, sum.Counts["decision"])
	}
	if st.ShortIDFor("decision", mergeDecID) != sum.ShortIDRemaps[0].Assigned {
		t.Fatal("assigned short id not stored")
	}

	// Same slug, different UUID -> conflict, stored scope untouched.
	doc2 := domain.SeedDocument{Version: 1, Scopes: []domain.SeedScope{{
		ID: "11111111-2222-4333-8444-555555555513", Slug: "core", Title: "Other", Kind: "feature",
	}}}
	sum, err = svc.MergeSeedDocument(ctx, doc2)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Conflicts) != 1 || sum.Conflicts[0].Kind != "scope" ||
		strings.Join(sum.Conflicts[0].Fields, ",") != "slug" {
		t.Fatalf("scope slug conflict: %+v", sum.Conflicts)
	}
	sc, _ := st.GetScope(mergeScopeID)
	if sc.Title != "Core" {
		t.Fatalf("scope overwritten: %+v", sc)
	}
}

func TestSeedMergeGoalTaskLinkAndTransitionConflicts(t *testing.T) {
	ctx := context.Background()
	svc, st := openDomain(t)
	if _, err := svc.MergeSeedDocument(ctx, mergeDoc()); err != nil {
		t.Fatal(err)
	}
	// Link tries to move the existing task to another goal; transition
	// tries to change the pre-existing task's work_state. Both conflict.
	doc := domain.SeedDocument{
		Version: 1,
		Goals:   []domain.SeedEntity{{ID: mergeGoal2ID, Title: "Other goal"}},
		Links:   []domain.SeedLink{{Rel: domain.RelGoalHasTaskEvent, From: mergeGoal2ID, To: mergeTaskID}},
		Transitions: []domain.SeedTransition{{
			TaskID: mergeTaskID, To: store.WorkStateInProgress, Actor: "seed", Reason: "go",
		}},
	}
	sum, err := svc.MergeSeedDocument(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Conflicts) != 2 {
		t.Fatalf("conflicts: %+v", sum.Conflicts)
	}
	task, _ := st.GetTask(mergeTaskID)
	if task.GoalID == nil || *task.GoalID != mergeGoalID || task.WorkState != store.WorkStatePending {
		t.Fatalf("task mutated: %+v", task)
	}

	// A transition for a task inserted by the same merge applies.
	newTask := "11111111-2222-4333-8444-555555555514"
	doc2 := domain.SeedDocument{
		Version: 1,
		Tasks:   []domain.SeedTask{{ID: newTask, Title: "Fresh", GoalID: mergeGoalID}},
		Transitions: []domain.SeedTransition{{
			TaskID: newTask, To: store.WorkStateInProgress, Actor: "seed", Reason: "go",
		}},
	}
	sum, err = svc.MergeSeedDocument(ctx, doc2)
	if err != nil {
		t.Fatal(err)
	}
	if sum.HasConflicts() || sum.Counts["transition"].Inserted != 1 {
		t.Fatalf("fresh transition: %+v", sum)
	}
	task, _ = st.GetTask(newTask)
	if task.WorkState != store.WorkStateInProgress {
		t.Fatalf("fresh task state: %+v", task)
	}
	// Re-merge: transition already satisfied -> skip.
	sum, err = svc.MergeSeedDocument(ctx, doc2)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Counts["transition"].Skipped != 1 || sum.HasConflicts() {
		t.Fatalf("re-merge transition: %+v", sum)
	}
}

func TestSeedMergeHardErrorRollsBack(t *testing.T) {
	ctx := context.Background()
	svc, st := openDomain(t)
	doc := mergeDoc()
	doc.Links = append(doc.Links, domain.SeedLink{
		Rel: domain.RelDecisionAffectsTask, From: mergeDecID,
		To: "11111111-2222-4333-8444-555555555599", // unknown task
	})
	if _, err := svc.MergeSeedDocument(ctx, doc); err == nil {
		t.Fatal("want error for unknown link endpoint")
	}
	if _, err := st.GetGoal(mergeGoalID); err == nil {
		t.Fatal("merge partially applied despite hard error")
	}
}
