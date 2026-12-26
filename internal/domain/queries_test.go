package domain_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mrchatam/Trace/internal/analyzers"
	"github.com/mrchatam/Trace/internal/store"
)

func indexValidatesFixture(t *testing.T, st *store.Store) (fooSymbolID string) {
	t.Helper()
	ctx := context.Background()
	root := st.ProjectRoot()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/mod\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fooGo := analyzersTestdata(t, "foo.go")
	fooTest := analyzersTestdata(t, "foo_test.go")
	if err := analyzers.IndexFile(ctx, st, "pkg/foo.go", fooGo, analyzers.IndexOptions{}); err != nil {
		t.Fatalf("IndexFile foo.go: %v", err)
	}
	if err := analyzers.IndexFile(ctx, st, "pkg/foo_test.go", fooTest, analyzers.IndexOptions{}); err != nil {
		t.Fatalf("IndexFile foo_test.go: %v", err)
	}
	prod, err := st.ListSymbolsByPath("pkg/foo.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range prod {
		if s.Name == "Foo" {
			return s.ID
		}
	}
	t.Fatalf("Foo symbol missing from pkg/foo.go: %v", prod)
	return ""
}

func TestTestsVerifyingQuery(t *testing.T) {
	svc, st := openDomain(t)
	ctx := context.Background()
	fooID := indexValidatesFixture(t, st)

	bySymbol, err := svc.ListTestsValidatingSymbol(ctx, fooID)
	if err != nil {
		t.Fatalf("ListTestsValidatingSymbol: %v", err)
	}
	if len(bySymbol) != 1 {
		t.Fatalf("by symbol: %+v", bySymbol)
	}
	if bySymbol[0].TestFilePath != "pkg/foo_test.go" || bySymbol[0].TestSymbolName != "TestFoo" {
		t.Fatalf("by symbol row: %+v", bySymbol[0])
	}
	if bySymbol[0].EdgeProvenance != store.ImportProvenanceInferred {
		t.Fatalf("provenance=%q", bySymbol[0].EdgeProvenance)
	}

	byFile, err := svc.ListTestsValidatingFile(ctx, "pkg/foo.go")
	if err != nil {
		t.Fatalf("ListTestsValidatingFile: %v", err)
	}
	if len(byFile) != 1 || byFile[0].TestSymbolName != "TestFoo" {
		t.Fatalf("by file: %+v", byFile)
	}

	if _, err := svc.ListTestsValidatingSymbol(ctx, "00000000-0000-0000-0000-000000000000"); err == nil {
		t.Fatal("unknown symbol must fail closed")
	}
	if _, err := svc.ListTestsValidatingFile(ctx, "missing.go"); err == nil {
		t.Fatal("unknown file must fail closed")
	}
}

func analyzersTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "analyzers", "testdata", name))
	if err != nil {
		t.Fatalf("analyzers testdata %s: %v", name, err)
	}
	return b
}
