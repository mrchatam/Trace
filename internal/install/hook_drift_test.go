package install_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/install"
)

// INT-11 / Phase 4: hooks.json wires preToolUse -> trace hook
// pre-edit and postToolUse/afterFileEdit -> trace hook post-edit,
// stdin JSON untouched, failClosed false.
func TestHookDriftHooksJSONShape(t *testing.T) {
	root := setupProjectWithCursor(t)
	tgt := cursorHookTarget(t)
	if err := tgt.Install(install.InstallOpts{
		Write:       true,
		ProjectRoot: root,
		TraceBin:    "/opt/trace",
		ErrOut:      os.Stderr,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, ".cursor", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("hooks.json: %v", err)
	}
	hooks, _ := doc["hooks"].(map[string]any)
	for event, verb := range map[string]string{
		"preToolUse": "hook pre-edit", "postToolUse": "hook post-edit", "afterFileEdit": "hook post-edit",
	} {
		list, _ := hooks[event].([]any)
		var entry map[string]any
		for _, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if cmd, _ := m["command"].(string); strings.Contains(cmd, verb) {
				entry = m
			}
		}
		if entry == nil {
			t.Fatalf("missing %s entry (%s): %s", event, verb, raw)
		}
		for _, key := range []string{"command", "matcher", "failClosed"} {
			if _, ok := entry[key]; !ok {
				t.Fatalf("%s entry missing %q: %#v", event, key, entry)
			}
		}
		if fc, ok := entry["failClosed"].(bool); !ok || fc {
			t.Fatalf("failClosed must be false, got %#v", entry["failClosed"])
		}
		cmd := entry["command"].(string)
		if !strings.Contains(cmd, "/opt/trace") || !strings.Contains(cmd, "-C "+root) {
			t.Fatalf("%s command must pin binary + root: %q", event, cmd)
		}
		if strings.Contains(cmd, "trace-loop-gate.sh") {
			t.Fatalf("legacy script still wired: %q", cmd)
		}
	}
	// Legacy script must not be written.
	if _, err := os.Stat(filepath.Join(root, ".cursor", "hooks", "trace-loop-gate.sh")); !os.IsNotExist(err) {
		t.Fatalf("legacy script written: %v", err)
	}
}
