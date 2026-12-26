package buildmeta

import (
	"strings"
	"testing"
)

func TestStringDefaultOrVCS(t *testing.T) {
	got := String()
	if got == "" {
		t.Fatal("empty version")
	}
	// Either bare default (no VCS in this build) or default+shortsha.
	if got != "0.0.0-dev" && !strings.HasPrefix(got, "0.0.0-dev+") {
		t.Fatalf("unexpected version %q", got)
	}
	if sha := ShortCommit(); sha != "" {
		if !strings.Contains(got, sha) && !strings.HasPrefix(sha, strings.TrimPrefix(got, "0.0.0-dev+")) {
			// String embeds ShortCommit; accept dirty suffix mismatch only if equal base
			base := strings.TrimSuffix(sha, "-dirty")
			if !strings.Contains(got, base) {
				t.Fatalf("version %q should include commit %q", got, sha)
			}
		}
		if got == "0.0.0-dev" {
			t.Fatalf("VCS commit %q present but String still bare 0.0.0-dev", sha)
		}
	}
}

func TestStringHonorsLdflagsOverride(t *testing.T) {
	prev := Version
	t.Cleanup(func() { Version = prev })
	Version = "v9.9.9"
	if got := String(); got != "v9.9.9" {
		t.Fatalf("got %q want v9.9.9", got)
	}
}

func TestPayloadIncludesCommitWhenPresent(t *testing.T) {
	m := Payload(map[string]any{"api_version": "1.0.0"})
	if m["ok"] != true || m["name"] != "trace" {
		t.Fatalf("%v", m)
	}
	if m["api_version"] != "1.0.0" {
		t.Fatalf("extra lost: %v", m)
	}
	if _, ok := m["version"].(string); !ok {
		t.Fatalf("version missing: %v", m)
	}
	if sha := ShortCommit(); sha != "" {
		if m["commit"] != sha {
			t.Fatalf("commit=%v want %q", m["commit"], sha)
		}
	}
}

func TestResolvePreference(t *testing.T) {
	cases := []struct{ ldflags, mod, sha, want string }{
		{"v1.2.3", "v9.9.9", "abc1234", "v1.2.3"}, // release ldflags win
		{"0.0.0-dev", "v0.1.0", "", "v0.1.0"},     // go install @v0.1.0
		{"", "v0.1.0", "abc1234", "v0.1.0"},       // module beats VCS suffix
		{"0.0.0-dev", "(devel)", "abc1234", "0.0.0-dev+abc1234"},
		{"0.0.0-dev", "(devel)", "", "0.0.0-dev"},
		{"", "", "", "0.0.0-dev"},
		{"0.0.0-dev", "v0.0.0-20261226035256-bc189c40c302+dirty", "bc189c4-dirty", "0.0.0-dev+bc189c4-dirty"}, // checkout pseudo-version rejected
		{"0.0.0-dev", "v0.1.0-rc.1", "", "v0.1.0-rc.1"},
	}
	for _, c := range cases {
		if got := resolve(c.ldflags, c.mod, c.sha); got != c.want {
			t.Errorf("resolve(%q,%q,%q) = %q, want %q", c.ldflags, c.mod, c.sha, got, c.want)
		}
	}
}
