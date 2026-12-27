package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func mergeDocs(t *testing.T, base, ours, theirs string) (map[string]any, SeedMergeResult) {
	t.Helper()
	res, err := MergeSeedDocuments([]byte(base), []byte(ours), []byte(theirs))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(res.Merged, &doc); err != nil {
		t.Fatalf("merged not JSON: %v\n%s", err, res.Merged)
	}
	return doc, res
}

const mdBase = `{"version":1,"goals":[],"tasks":[],"decisions":[
 {"id":"d1","short_id":"D1","title":"Auth","body":"why","rule":"unified auth","lifecycle":"accepted","change_authority":"user","applies_to":["auth/**"]},
 {"id":"d2","short_id":"D2","title":"Login page","body":"","rule":"one login form","parent_id":"d1","lifecycle":"accepted","applies_to":["auth/login"]}
],"events":[{"id":"e1","ts":"2026-01-01T00:00:00Z","type":"session.started","entity_type":"","entity_id":"","payload":{}}]}`

func TestMergeDriverDisjointDecisionsClean(t *testing.T) {
	ours := strings.Replace(mdBase, `],"events"`, `,{"id":"d3","short_id":"D3","title":"Ours","rule":"r3","lifecycle":"accepted"}],"events"`, 1)
	theirs := strings.Replace(mdBase, `],"events"`, `,{"id":"d4","short_id":"D3","title":"Theirs","rule":"r4","lifecycle":"accepted"}],"events"`, 1)
	doc, res := mergeDocs(t, mdBase, ours, theirs)
	if len(res.Conflicts) != 0 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	decs := doc["decisions"].([]any)
	if len(decs) != 4 {
		t.Fatalf("decisions=%d", len(decs))
	}
	// Short-id collision D3/D3 renumbered, note recorded.
	ids := map[string]bool{}
	for _, d := range decs {
		ids[d.(map[string]any)["short_id"].(string)] = true
	}
	if !ids["D3"] || !ids["D4"] || len(res.Notes) != 1 {
		t.Fatalf("short ids %v notes %v", ids, res.Notes)
	}
}

func TestMergeDriverSameFieldConflict(t *testing.T) {
	ours := strings.Replace(mdBase, "unified auth", "unified auth v2", 1)
	theirs := strings.Replace(mdBase, "unified auth", "separate auth", 1)
	doc, res := mergeDocs(t, mdBase, ours, theirs)
	if len(res.Conflicts) != 1 || res.Conflicts[0].Field != "rule" {
		t.Fatalf("conflicts %+v", res.Conflicts)
	}
	if doc["_merge_conflicts"] == nil {
		t.Fatal("conflict report not embedded")
	}
	rule := doc["decisions"].([]any)[0].(map[string]any)["rule"]
	if rule != "unified auth v2" {
		t.Fatalf("ours kept expected, got %v", rule)
	}
}

func TestMergeDriverSupersedeVsEditConflict(t *testing.T) {
	ours := strings.Replace(mdBase, `"lifecycle":"accepted","change_authority"`, `"lifecycle":"superseded","superseded_by_id":"d9","change_authority"`, 1)
	theirs := strings.Replace(mdBase, `"body":"why"`, `"body":"why, expanded"`, 1)
	_, res := mergeDocs(t, mdBase, ours, theirs)
	if len(res.Conflicts) != 1 || !strings.Contains(res.Conflicts[0].Reason, "never auto-merged") {
		t.Fatalf("conflicts %+v", res.Conflicts)
	}
}

func TestMergeDriverSupersedeCleanFlagsDescendants(t *testing.T) {
	ours := strings.Replace(mdBase, `"lifecycle":"accepted","change_authority"`, `"lifecycle":"superseded","superseded_by_id":"d9","change_authority"`, 1)
	doc, res := mergeDocs(t, mdBase, ours, mdBase)
	if len(res.Conflicts) != 0 {
		t.Fatalf("conflicts %+v", res.Conflicts)
	}
	child := doc["decisions"].([]any)[1].(map[string]any)
	if child["needs_review"] != true {
		t.Fatalf("descendant not flagged: %v", child)
	}
}

func TestMergeDriverEventsUnionDedupe(t *testing.T) {
	ours := strings.Replace(mdBase, `"payload":{}}]}`, `"payload":{}},{"id":"e2","ts":"2026-01-02T00:00:00Z","type":"tool.call","entity_type":"","entity_id":"","payload":{}}]}`, 1)
	theirs := strings.Replace(mdBase, `"payload":{}}]}`, `"payload":{}},{"id":"e3","ts":"2026-01-01T12:00:00Z","type":"tool.call","entity_type":"","entity_id":"","payload":{}}]}`, 1)
	doc, res := mergeDocs(t, mdBase, ours, theirs)
	if len(res.Conflicts) != 0 {
		t.Fatalf("conflicts %+v", res.Conflicts)
	}
	evs := doc["events"].([]any)
	if len(evs) != 3 || evs[1].(map[string]any)["id"] != "e3" || evs[2].(map[string]any)["id"] != "e2" {
		t.Fatalf("events %v", evs)
	}
}

func TestMergeDriverFieldLevelAndSetMerge(t *testing.T) {
	ours := strings.Replace(mdBase, `"applies_to":["auth/**"]`, `"applies_to":["auth/**","api/**"]`, 1)
	theirs := strings.Replace(mdBase, `"title":"Auth"`, `"title":"Authn"`, 1)
	doc, res := mergeDocs(t, mdBase, ours, theirs)
	if len(res.Conflicts) != 0 {
		t.Fatalf("conflicts %+v", res.Conflicts)
	}
	d1 := doc["decisions"].([]any)[0].(map[string]any)
	if d1["title"] != "Authn" || len(d1["applies_to"].([]any)) != 2 {
		t.Fatalf("merged %v", d1)
	}
}

func TestMergeDriverDeleteVsModifyConflict(t *testing.T) {
	ours := `{"version":1,"decisions":[{"id":"d1","short_id":"D1","title":"Auth","rule":"unified auth","lifecycle":"accepted"}]}`
	theirs := strings.Replace(mdBase, "one login form", "one login form v2", 1)
	_, res := mergeDocs(t, mdBase, ours, theirs)
	if len(res.Conflicts) != 1 || !strings.Contains(res.Conflicts[0].Reason, "deleted by ours") {
		t.Fatalf("conflicts %+v", res.Conflicts)
	}
}
