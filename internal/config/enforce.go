package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type EnforceMode string

const (
	EnforceOff    EnforceMode = "off"
	EnforceWarn   EnforceMode = "warn"
	EnforceStrict EnforceMode = "strict"
)

// EnforceLoad describes LoadEnforceModeDetail outcome.
type EnforceLoad struct {
	Mode EnforceMode
	// Invalid is true when .trace/config.json exists but is invalid.
	Invalid bool
	// Warning is a human-readable honesty note when Invalid.
	Warning string
}

// LoadEnforceMode reads <root>/.trace/config.json.
// Missing file (or no enforce field) → EnforceOff. An invalid config
// (malformed JSON, unknown field, bad enforce/default value) →
// EnforceWarn (not silent Off) so agents cannot skip the gate via a
// broken config; capture commands refuse outright instead (see Load).
func LoadEnforceMode(projectRoot string) EnforceMode {
	return LoadEnforceModeDetail(projectRoot).Mode
}

// LoadEnforceModeDetail returns mode plus invalid-config honesty metadata.
func LoadEnforceModeDetail(projectRoot string) EnforceLoad {
	cfg, _, err := Load(projectRoot)
	if err != nil {
		return EnforceLoad{
			Mode:    EnforceWarn,
			Invalid: true,
			Warning: fmt.Sprintf("trace: %v — treating enforce as warn (fix it via `trace config set …` or edit the file)", err),
		}
	}
	if cfg.Enforce == "" {
		return EnforceLoad{Mode: EnforceOff}
	}
	return EnforceLoad{Mode: EnforceMode(cfg.Enforce)}
}

// WarnInvalidEnforce writes load.Warning when Invalid.
func WarnInvalidEnforce(load EnforceLoad, w io.Writer) {
	if w == nil || !load.Invalid || load.Warning == "" {
		return
	}
	fmt.Fprintln(w, load.Warning)
}

// DoneGateAction decides whether to run GateForDone and whether failure rejects the transition.
// explicitEnforce mirrors CLI --enforce / MCP enforce=true (always reject on fail).
func DoneGateAction(explicitEnforce bool, mode EnforceMode) (run bool, rejectOnFail bool) {
	if explicitEnforce {
		return true, true
	}
	switch mode {
	case EnforceStrict:
		return true, true
	case EnforceWarn:
		return true, false
	default:
		return false, false
	}
}

// WarnIfTraceDirWithoutConfig emits a one-time stderr nudge when .trace/ exists but config is missing/invalid.
func WarnIfTraceDirWithoutConfig(projectRoot string, w io.Writer) {
	if w == nil {
		return
	}
	traceDir := filepath.Join(projectRoot, ".trace")
	if st, err := os.Stat(traceDir); err != nil || !st.IsDir() {
		return
	}
	path := filepath.Join(traceDir, "config.json")
	if _, err := os.Stat(path); err == nil {
		return
	}
	fmt.Fprintf(w, "trace: .trace/ exists without config.json — set capture defaults with `trace config set actor agent:<name>` (see `trace config --help`); e.g. `trace config set enforce warn`\n")
}
