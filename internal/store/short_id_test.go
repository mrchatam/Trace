package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const (
	uuidA = "abcdef00-0000-4000-8000-000000000001"
	uuidB = "abcdef11-0000-4000-8000-000000000002"
	uuidC = "12345678-0000-4000-8000-000000000003"
	uuidD = "12345699-0000-4000-8000-000000000004"
)

func TestShortIDAssignmentOrder(t *testing.T) {
	s, _ := openTempStore(t)
	d1, err := s.UpsertDecision(Decision{ID: uuidA, Title: "First decision"})
	if err != nil {
		t.Fatal(err)
	}
	t1, err := s.UpsertTask(Task{ID: uuidB, Title: "First task"})
	if err != nil {
		t.Fatal(err)
	}
	g1, err := s.UpsertGoal(Goal{ID: uuidC, Title: "First goal"})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := s.UpsertDecision(Decision{ID: uuidD, Title: "Second decision"})
	if err != nil {
		t.Fatal(err)
	}
	if d1.ShortID != "D1" || t1.ShortID != "T1" || g1.ShortID != "G1" || d2.ShortID != "D2" {
		t.Fatalf("short ids: %q %q %q %q", d1.ShortID, t1.ShortID, g1.ShortID, d2.ShortID)
	}
	// Upsert of an existing row never clobbers its short id, even when a
	// different one is requested.
	again, err := s.UpsertDecision(Decision{ID: uuidA, ShortID: "D9", Title: "First decision renamed"})
	if err != nil {
		t.Fatal(err)
	}
	if again.ShortID != "D1" {
		t.Fatalf("clobbered: %q", again.ShortID)
	}
}

func TestShortIDRequestedPreservedAndCollision(t *testing.T) {
	s, _ := openTempStore(t)
	// Seed-style requested id is kept and the counter advances past it.
	d, err := s.UpsertDecision(Decision{ID: uuidA, ShortID: "D10", Title: "Imported"})
	if err != nil {
		t.Fatal(err)
	}
	if d.ShortID != "D10" {
		t.Fatalf("requested not kept: %q", d.ShortID)
	}
	next, err := s.UpsertDecision(Decision{ID: uuidB, Title: "Next"})
	if err != nil {
		t.Fatal(err)
	}
	if next.ShortID != "D11" {
		t.Fatalf("counter did not advance: %q", next.ShortID)
	}
	// Collision with a different UUID assigns fresh.
	collide, err := s.UpsertDecision(Decision{ID: uuidC, ShortID: "D10", Title: "Colliding import"})
	if err != nil {
		t.Fatal(err)
	}
	if collide.ShortID != "D12" {
		t.Fatalf("collision: %q", collide.ShortID)
	}
	// Invalid requested short id errors.
	if _, err := s.UpsertTask(Task{ID: uuidD, ShortID: "D1", Title: "Wrong kind"}); err == nil {
		t.Fatal("want error for wrong-kind short id")
	}
}

func TestResolveRefForms(t *testing.T) {
	s, _ := openTempStore(t)
	if _, err := s.UpsertDecision(Decision{ID: uuidA, Title: "Alpha rule"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertDecision(Decision{ID: uuidB, Title: "Beta rule"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTask(Task{ID: uuidC, Title: "Alpha rule"}); err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{
		"D1": uuidA, "d2": uuidB, uuidA: uuidA,
		"abcdef00":  uuidA, // prefix disambiguates
		"Beta rule": uuidB,
	} {
		got, err := s.ResolveRef("decision", ref)
		if err != nil || got != want {
			t.Fatalf("ResolveRef(decision,%q)=%q,%v want %q", ref, got, err, want)
		}
	}
	// Wrong-kind short id is unknown, not a title.
	if _, err := s.ResolveRef("task", "D1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong kind: %v", err)
	}
	// Unknown ref errors clearly.
	if _, err := s.ResolveRef("decision", "D99"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	// Prefix shorter than 6 does not resolve as a prefix.
	if _, err := s.ResolveRef("decision", "abcde"); err == nil {
		t.Fatal("short prefix must not resolve")
	}
	// Ambiguous prefix lists candidates with short id + title.
	_, err := s.ResolveRef("decision", "abcdef")
	if !IsAmbiguousRef(err) {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	for _, want := range []string{"D1", "Alpha rule", "D2", "Beta rule"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("ambiguous error missing %q: %v", want, err)
		}
	}
	// Ambiguous title.
	if _, err := s.UpsertDecision(Decision{ID: uuidD, Title: "Alpha rule"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.ResolveRef("decision", "Alpha rule")
	if !IsAmbiguousRef(err) || !strings.Contains(err.Error(), "D1") || !strings.Contains(err.Error(), "D3") {
		t.Fatalf("ambiguous title: %v", err)
	}
	// ResolveRefAny: short-id letter picks the kind.
	kind, id, err := s.ResolveRefAny([]string{"decision", "task", "goal"}, "T1")
	if err != nil || kind != "task" || id != uuidC {
		t.Fatalf("any T1: %q %q %v", kind, id, err)
	}
}

func TestShortIDBackfillMigration031(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "trace.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(migrationTableSQL); err != nil {
		t.Fatal(err)
	}
	migs, err := listEmbeddedMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migs {
		if m.version > 30 {
			continue
		}
		body, err := schemaFS.ReadFile("schema/" + m.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatalf("migration %d: %v", m.version, err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations(version) VALUES(?)`, m.version); err != nil {
			t.Fatal(err)
		}
	}
	// Rows out of id order; backfill order is (created_at, id).
	rows := []struct{ table, id, title, created string }{
		{"decisions", uuidB, "Later decision", "2026-01-02T00:00:00Z"},
		{"decisions", uuidA, "Earlier decision", "2026-01-01T00:00:00Z"},
		{"decisions", uuidC, "Same-time decision", "2026-01-01T00:00:00Z"},
		{"tasks", uuidD, "Only task", "2026-01-01T00:00:00Z"},
		{"goals", "99999999-0000-4000-8000-000000000005", "Only goal", "2026-01-01T00:00:00Z"},
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO `+r.table+`(id,title,created_at,updated_at) VALUES(?,?,?,?)`,
			r.id, r.title, r.created, r.created); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(db); err != nil {
		t.Fatalf("migrate to 31: %v", err)
	}
	want := map[string]string{uuidC: "D1", uuidA: "D2", uuidB: "D3", uuidD: "T1",
		"99999999-0000-4000-8000-000000000005": "G1"}
	for _, table := range []string{"decisions", "tasks", "goals"} {
		rs, err := db.Query(`SELECT id, short_id FROM ` + table)
		if err != nil {
			t.Fatal(err)
		}
		for rs.Next() {
			var id, short string
			if err := rs.Scan(&id, &short); err != nil {
				t.Fatal(err)
			}
			if want[id] != short {
				t.Fatalf("%s %s short=%q want %q", table, id, short, want[id])
			}
		}
		rs.Close()
	}
	var counter int
	if err := db.QueryRow(`SELECT last_value FROM short_id_counters WHERE kind='decision'`).Scan(&counter); err != nil || counter != 3 {
		t.Fatalf("decision counter=%d err=%v", counter, err)
	}
}
