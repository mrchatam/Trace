package gate_test

import (
	"context"
	"testing"

	"github.com/mrchatam/Trace/internal/gate"
	"github.com/mrchatam/Trace/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestGateEditAllowsOpenTaskBlocksTerminalAndMissing(t *testing.T) {
	st := openStore(t)
	task, err := st.UpsertTask(store.Task{Title: "work", WorkState: store.WorkStateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	res, err := gate.Evaluate(context.Background(), st, gate.Input{TaskID: task.ID, For: gate.ForEdit, Paths: []string{"a.go"}})
	if err != nil || !res.Allowed {
		t.Fatalf("open task edit: %+v err=%v", res, err)
	}
	task.WorkState = store.WorkStateDone
	if _, err := st.UpsertTask(task); err != nil {
		t.Fatal(err)
	}
	res, err = gate.Evaluate(context.Background(), st, gate.Input{TaskID: task.ID, For: gate.ForEdit})
	if err != nil || res.Allowed || len(res.Violations) != 1 || res.Violations[0].ReasonCode != "task_terminal" {
		t.Fatalf("terminal task edit: %+v err=%v", res, err)
	}
	res, err = gate.Evaluate(context.Background(), st, gate.Input{TaskID: "nope", For: gate.ForDone})
	if err != nil || res.Allowed || res.Violations[0].ReasonCode != "task_not_found" {
		t.Fatalf("missing task: %+v err=%v", res, err)
	}
	if _, err := gate.Evaluate(context.Background(), st, gate.Input{TaskID: task.ID, For: "orient"}); err == nil {
		t.Fatal("orient must be rejected: phases are gone")
	}
}

func TestGateDoneAndExportAllowExistingTask(t *testing.T) {
	st := openStore(t)
	task, err := st.UpsertTask(store.Task{Title: "work", WorkState: store.WorkStateInProgress})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []gate.For{gate.ForDone, gate.ForExport} {
		res, err := gate.Evaluate(context.Background(), st, gate.Input{TaskID: task.ID, For: f})
		if err != nil || !res.Allowed {
			t.Fatalf("%s: %+v err=%v", f, res, err)
		}
	}
}
