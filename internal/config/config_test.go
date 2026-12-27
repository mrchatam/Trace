package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrchatam/Trace/internal/config"
)

func TestLoadMissingAndValid(t *testing.T) {
	dir := t.TempDir()
	cfg, exists, err := config.Load(dir)
	if err != nil || exists || cfg.Actor != "" {
		t.Fatalf("missing: cfg=%+v exists=%v err=%v", cfg, exists, err)
	}
	writeTraceConfig(t, dir, `{"actor":"agent:claude","default_applies_to":["cmd/**"," internal/** "],"default_authority":"agent","enforce":"warn"}`)
	cfg, exists, err = config.Load(dir)
	if err != nil || !exists {
		t.Fatalf("valid: exists=%v err=%v", exists, err)
	}
	if cfg.Actor != "agent:claude" || cfg.DefaultAuthority != "agent" || cfg.Enforce != "warn" ||
		len(cfg.DefaultAppliesTo) != 2 || cfg.DefaultAppliesTo[1] != "internal/**" {
		t.Fatalf("valid cfg = %+v", cfg)
	}
	// Actor-only config: enforce defaults off, not invalid.
	writeTraceConfig(t, dir, `{"actor":"agent:claude"}`)
	if got := config.LoadEnforceMode(dir); got != config.EnforceOff {
		t.Fatalf("actor-only enforce = %q want off", got)
	}
}

func TestLoadInvalidNamesFileAndField(t *testing.T) {
	dir := t.TempDir()
	cases := []struct{ content, want string }{
		{`{not json`, "config.json"},
		{`{"actorr":"agent:x"}`, "actorr"},
		{`{"default_authority":"root"}`, "default_authority"},
		{`{"enforce":"yolo"}`, "enforce"},
		{`{"default_applies_to":["cmd/**",""]}`, "default_applies_to"},
		{`{"default_applies_to":"cmd/**"}`, "default_applies_to"},
		{`{"actor":42}`, "actor"},
	}
	for _, tc := range cases {
		writeTraceConfig(t, dir, tc.content)
		_, _, err := config.Load(dir)
		if err == nil || !strings.Contains(err.Error(), "config.json") || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("Load(%s) err = %v, want naming config.json and %q", tc.content, err, tc.want)
		}
		// Enforce path must not silently treat it as off either.
		if load := config.LoadEnforceModeDetail(dir); !load.Invalid || load.Mode != config.EnforceWarn {
			t.Fatalf("LoadEnforceModeDetail(%s) = %+v want warn+invalid", tc.content, load)
		}
	}
}

func TestSetFieldRoundTripPreservesAndClears(t *testing.T) {
	dir := t.TempDir()
	// Creates .trace if needed.
	if _, err := config.SetField(dir, "actor", "agent:claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := config.SetField(dir, "default_applies_to", "cmd/**, internal/**"); err != nil {
		t.Fatal(err)
	}
	if _, err := config.SetField(dir, "default_authority", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := config.SetField(dir, "enforce", "strict"); err != nil {
		t.Fatal(err)
	}
	cfg, exists, err := config.Load(dir)
	if err != nil || !exists || cfg.Actor != "agent:claude" || cfg.DefaultAuthority != "user" ||
		cfg.Enforce != "strict" || len(cfg.DefaultAppliesTo) != 2 {
		t.Fatalf("round-trip cfg=%+v exists=%v err=%v", cfg, exists, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".trace", "config.json"))
	if err != nil || !strings.Contains(string(raw), `"default_applies_to"`) {
		t.Fatalf("file: %v %s", err, raw)
	}
	// Empty clears one field, preserves the rest.
	if _, err := config.SetField(dir, "default_applies_to", ""); err != nil {
		t.Fatal(err)
	}
	cfg, _, _ = config.Load(dir)
	if len(cfg.DefaultAppliesTo) != 0 || cfg.Actor != "agent:claude" || cfg.Enforce != "strict" {
		t.Fatalf("after clear cfg=%+v", cfg)
	}
	if _, err := config.SetField(dir, "bogus", "x"); err == nil {
		t.Fatal("unknown field must error")
	}
	if _, err := config.SetField(dir, "default_authority", "root"); err == nil ||
		!strings.Contains(err.Error(), "default_authority") {
		t.Fatalf("bad authority err = %v", err)
	}
	// Invalid existing file is not silently overwritten.
	writeTraceConfig(t, dir, `{broken`)
	if _, err := config.SetField(dir, "actor", "agent:x"); err == nil {
		t.Fatal("set over invalid config must error")
	}
}

func TestApplyDefaultsPrecedence(t *testing.T) {
	cfg := config.Config{Actor: "agent:claude", DefaultAuthority: "agent", DefaultAppliesTo: []string{"cmd/**"}}
	actor, authority, applies := cfg.ApplyDecisionDefaults("", "", nil)
	if actor != "agent:claude" || authority != "agent" || len(applies) != 1 {
		t.Fatalf("config defaults: %q %q %v", actor, authority, applies)
	}
	actor, authority, applies = cfg.ApplyDecisionDefaults("user:ali", "user", []string{"docs/**"})
	if actor != "user:ali" || authority != "user" || len(applies) != 1 || applies[0] != "docs/**" {
		t.Fatalf("explicit must win: %q %q %v", actor, authority, applies)
	}
	if got := cfg.ApplyActorDefault(""); got != "agent:claude" {
		t.Fatalf("record actor default = %q", got)
	}
	if got := cfg.ApplyActorDefault("agent:other"); got != "agent:other" {
		t.Fatalf("record actor explicit = %q", got)
	}
}

func TestTimelineRetentionConfig(t *testing.T) {
	dir := t.TempDir()
	if _, err := config.SetField(dir, "timeline_retention_days", "90"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.SetField(dir, "timeline_keep_events", "500")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TimelineRetentionDays != 90 || cfg.TimelineKeepEvents != 500 {
		t.Fatalf("retention set: %+v", cfg)
	}
	loaded, _, err := config.Load(dir)
	if err != nil || loaded.TimelineRetentionDays != 90 || loaded.TimelineKeepEvents != 500 {
		t.Fatalf("retention load: %+v err=%v", loaded, err)
	}
	if _, err := config.SetField(dir, "timeline_keep_events", "-1"); err == nil {
		t.Fatal("negative keep accepted")
	}
	if _, err := config.SetField(dir, "timeline_retention_days", "soon"); err == nil {
		t.Fatal("non-integer retention accepted")
	}
	cfg, err = config.SetField(dir, "timeline_retention_days", "")
	if err != nil || cfg.TimelineRetentionDays != 0 || cfg.TimelineKeepEvents != 500 {
		t.Fatalf("retention clear preserves other: %+v err=%v", cfg, err)
	}
	writeTraceConfig(t, dir, `{"timeline_keep_events":-2}`)
	if _, _, err := config.Load(dir); err == nil || !strings.Contains(err.Error(), "timeline_keep_events") {
		t.Fatalf("negative in file: %v", err)
	}
}

// Custom routes (#50): valid routes load; malformed ones are errors
// naming the routes field, never silently dropped.
func TestRoutesConfig(t *testing.T) {
	dir := t.TempDir()
	writeTraceConfig(t, dir, `{"routes":[{"name":"payments-skill","kind":"skill","when":["checkout"],"paths":["billing/**"],"reason":"regulated","priority":10}]}`)
	cfg, _, err := config.Load(dir)
	if err != nil || len(cfg.Routes) != 1 || cfg.Routes[0].Name != "payments-skill" {
		t.Fatalf("routes load: %+v err=%v", cfg.Routes, err)
	}
	for name, raw := range map[string]string{
		"empty name":    `{"routes":[{"when":["x"]}]}`,
		"duplicate":     `{"routes":[{"name":"a","when":["x"]},{"name":"a","when":["y"]}]}`,
		"bad kind":      `{"routes":[{"name":"a","kind":"magic","when":["x"]}]}`,
		"no trigger":    `{"routes":[{"name":"a"}]}`,
		"empty keyword": `{"routes":[{"name":"a","when":[""]}]}`,
		"priority":      `{"routes":[{"name":"a","when":["x"],"priority":101}]}`,
	} {
		writeTraceConfig(t, dir, raw)
		if _, _, err := config.Load(dir); err == nil || !strings.Contains(err.Error(), `"routes"`) {
			t.Fatalf("%s: err=%v", name, err)
		}
	}
	// SetField preserves routes while changing another field.
	writeTraceConfig(t, dir, `{"routes":[{"name":"a","when":["x"]}]}`)
	cfg, err = config.SetField(dir, "actor", "agent:z")
	if err != nil || len(cfg.Routes) != 1 {
		t.Fatalf("set preserves routes: %+v err=%v", cfg, err)
	}
}
