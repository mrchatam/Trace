package domain

// SeedExportHonestyViolation is a document-level graph honesty failure for seed export.
type SeedExportHonestyViolation struct {
	Message string
}

// CollectSeedDocumentHonestyViolations checks export document richness.
//
// Benchmark point 6: decision_affects_task / discovery_mentions_task
// links are NOT required. The task-optional flow (hooks/gate/decide)
// never creates tasks, so requiring task links made canonical
// `seed export --strict --enforce` fail on every honestly-built
// store and agents fell back to plain export. A store with decisions
// is a real graph; only the empty/thin graph is dishonest to export
// as governance. Structural checks (version, goals/tasks presence)
// and the export gate live in the CLI strict path.
func CollectSeedDocumentHonestyViolations(doc SeedDocument) []SeedExportHonestyViolation {
	var out []SeedExportHonestyViolation
	if len(doc.Discoveries) == 0 && len(doc.Decisions) == 0 {
		out = append(out, SeedExportHonestyViolation{
			Message: "graph honesty: thin graph (discoveries=0 decisions=0); require discoveries≥1 OR decisions≥1",
		})
	}
	return out
}
