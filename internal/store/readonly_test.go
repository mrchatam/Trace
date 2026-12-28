package store

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

// Phase 3: parallel readers never fail ErrLocked, even while the
// single writer holds trace.lock. WAL + mode=ro handles read
// concurrently; a second writer still fails ErrLocked.
func TestOpenReadOnlyParallelReadersWithWriter(t *testing.T) {
	root := t.TempDir()
	writer, err := Open(root)
	if err != nil {
		t.Fatalf("Open writer: %v", err)
	}
	defer writer.Close()

	var mode string
	if err := writer.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode=%q want wal", mode)
	}
	var busy int
	if err := writer.db.QueryRow(`PRAGMA busy_timeout`).Scan(&busy); err != nil {
		t.Fatalf("busy_timeout: %v", err)
	}
	if busy != 5000 {
		t.Fatalf("busy_timeout=%d want 5000", busy)
	}

	const readers = 16
	const rounds = 25
	var wg sync.WaitGroup
	errs := make(chan error, readers*rounds)
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				ro, err := OpenReadOnly(root)
				if err != nil {
					errs <- fmt.Errorf("OpenReadOnly: %w", err)
					return
				}
				if errors.Is(err, ErrLocked) {
					errs <- fmt.Errorf("reader got ErrLocked")
					_ = ro.Close()
					return
				}
				if !ro.ReadOnly() {
					errs <- fmt.Errorf("ReadOnly()=false")
					_ = ro.Close()
					return
				}
				var n int
				if err := ro.db.QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&n); err != nil {
					errs <- fmt.Errorf("read projects: %w", err)
					_ = ro.Close()
					return
				}
				if n != 1 {
					errs <- fmt.Errorf("projects=%d want 1", n)
					_ = ro.Close()
					return
				}
				if err := ro.Close(); err != nil {
					errs <- fmt.Errorf("close reader: %w", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Writes through a read-only handle fail; WithTx refuses up front.
	ro, err := OpenReadOnly(root)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer ro.Close()
	if err := ro.WithTx(func(*Store) error { return nil }); err == nil {
		t.Fatal("WithTx on read-only store must fail")
	}
	if _, err := ro.db.Exec(`INSERT INTO projects(id, root_path, created_at) VALUES ('x','y','z')`); err == nil {
		t.Fatal("write through read-only handle must fail")
	}

	// Second writer still excluded.
	if _, err := Open(root); !errors.Is(err, ErrLocked) {
		t.Fatalf("second writer: want ErrLocked, got %v", err)
	}
}

func TestOpenReadOnlyMissingNotInitialized(t *testing.T) {
	root := t.TempDir()
	if _, err := OpenReadOnly(root); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("want ErrNotInitialized, got %v", err)
	}
}
