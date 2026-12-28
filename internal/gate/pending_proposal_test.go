package gate_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/gate"
)

// Benchmark failure point 1 (S2 replay at the gate): a pending
// proposal targeting a governing decision blocks edit/done until
// accepted, rejected, or withdrawn by its author. Export warns only;
// unrelated paths are unaffected.
func TestGatePendingProposalBlocksEditAndDone(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	svc := domain.New(st)
	layer1 := 1
	rule, err := svc.Decide(ctx, domain.DecideInput{
		Title: "Session lifetime", Rule: "sessions expire after fixed 12h",
		Why: "bounded exposure", Layer: &layer1, Authority: "user", Actor: "user:ali",
		AppliesTo: []string{"auth/**"},
	})
	if err != nil {
		t.Fatal(err)
	}
	prop, err := svc.ProposeChange(ctx, domain.ChangeInput{
		DecisionID: rule.ID, Rule: "12h, or 30d with remember-me",
		Why: "remember-me feature", Actor: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range []gate.For{gate.ForEdit, gate.ForDone} {
		res, err := gate.Evaluate(ctx, st, gate.Input{For: f, Paths: []string{"auth/login.go"}})
		if err != nil {
			t.Fatal(err)
		}
		if res.Allowed || len(res.Violations) != 1 || res.Violations[0].ReasonCode != "pending_proposal_blocks" {
			t.Fatalf("%s under pending proposal: %+v", f, res)
		}
		if !strings.Contains(res.Violations[0].Message, prop.ShortID) ||
			!strings.Contains(res.Violations[0].Remedy, "withdraw") {
			t.Fatalf("%s violation must name proposal + withdraw remedy: %+v", f, res.Violations[0])
		}
	}
	// Export: warning only, still allowed.
	res, err := gate.Evaluate(ctx, st, gate.Input{For: gate.ForExport, Paths: []string{"auth/login.go"}})
	if err != nil || !res.Allowed || len(res.Warnings) == 0 {
		t.Fatalf("export under pending proposal: %+v err=%v", res, err)
	}
	// Unrelated path: unaffected.
	res, err = gate.Evaluate(ctx, st, gate.Input{For: gate.ForEdit, Paths: []string{"billing/invoice.go"}})
	if err != nil || !res.Allowed {
		t.Fatalf("unrelated path: %+v err=%v", res, err)
	}

	// Author withdraws -> edit allowed again.
	if _, err := svc.WithdrawProposal(ctx, prop.ID, "agent:claude", "not ready"); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(ctx, st, gate.Input{For: gate.ForEdit, Paths: []string{"auth/login.go"}})
	if err != nil || !res.Allowed {
		t.Fatalf("after withdraw: %+v err=%v", res, err)
	}

	// Propose again -> blocked; user accepts -> allowed under new rule.
	prop2, err := svc.ProposeChange(ctx, domain.ChangeInput{
		DecisionID: rule.ID, Rule: "12h, or 30d with remember-me",
		Why: "remember-me feature", Actor: "agent:claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(ctx, st, gate.Input{For: gate.ForEdit, Paths: []string{"auth/login.go"}})
	if err != nil || res.Allowed {
		t.Fatalf("re-proposed must block: %+v err=%v", res, err)
	}
	if _, err := svc.AcceptProposal(ctx, prop2.ID, "user:ali", "approved"); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(ctx, st, gate.Input{For: gate.ForEdit, Paths: []string{"auth/login.go"}})
	if err != nil || !res.Allowed {
		t.Fatalf("after accept: %+v err=%v", res, err)
	}
}
