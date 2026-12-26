// Package retrieval provides decisions-first lookup for decision
// governance — not a general knowledge graph (D6). There is no
// neighborhood/project-graph dump and no explore compose; callers
// compose Search + Why + ImpactWalk explicitly.
//
// Channels: exact ID/path/symbol, SQLite FTS5 lexical search
// (decisions-first ranking; optional kind filter), causal provenance
// expand (default depth 1, hard cap depth <= 2) behind Why and the
// context packet, and the impact walk behind trace impact. Optional
// temporal enrich in Why uses vcs.Repository refs only (no blobs).
//
// Every Hit carries a reason_code from the locked vocabulary in
// types.go. Semantic/embedding match is forbidden (DR-NOSSEM); do not
// emit reason_code semantic_match.
//
// Intent (pre-channel): when SearchOptions.Intent is set, ExtractIntent
// builds a bounded FTS query from task title/body and optional agent
// query before lexical search. Intent does not add a new reason_code —
// hits remain fts_match.
package retrieval
