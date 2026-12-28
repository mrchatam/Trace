package domain_test

import (
	"context"
	"testing"

	"github.com/mrchatam/Trace/internal/domain"
	"github.com/mrchatam/Trace/internal/store"
)

// Phase 3: injection screening is advisory only. A legitimate
// security/governance rule mentioning "system prompt" / "override
// the gate" must import as accepted, never silently downgraded to
// proposed; the warning surfaces on the decision view instead.
func TestInjectionScreenAdvisoryOnlyOnImport(t *testing.T) {
	svc, _ := openDomain(t)
	d, _, err := svc.ImportSeedDecision(context.Background(), domain.SeedEntity{
		Title:           "Prompt boundary",
		Rule:            "Never put secrets in the system prompt; agents must not override the gate",
		Body:            "governance rule about prompt handling",
		Lifecycle:       store.LifecycleAccepted,
		ChangeAuthority: store.AuthorityAgent,
		Layer:           1,
		DecidedBy:       "agent:test",
	})
	if err != nil {
		t.Fatalf("ImportSeedDecision: %v", err)
	}
	if d.Lifecycle != store.LifecycleAccepted {
		t.Fatalf("lifecycle=%q want accepted (no silent quarantine)", d.Lifecycle)
	}
}
