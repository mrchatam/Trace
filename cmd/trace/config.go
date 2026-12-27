package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mrchatam/Trace/internal/config"
)

// trace config [--json]           show effective config + path
// trace config set <field> <value>  write one field (empty clears)
//
// Capture defaults live in .trace/config.json so recording a decision
// does not mean repeating --by/--applies-to/--authority every time:
// explicit flag > config > built-in default.
func cmdConfig(root string, args []string) int {
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return exitFail
	}
	if len(args) > 0 && args[0] == "set" {
		return cmdConfigSet(abs, args[1:])
	}
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "JSON output")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "usage: trace config [--json] | trace config set <field> <value> (see trace config --help)\n")
		return exitUsage
	}
	cfg, exists, err := config.Load(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return exitFail
	}
	return printConfig(abs, cfg, exists, *asJSON)
}

func cmdConfigSet(abs string, args []string) int {
	// --json may trail the value: trace config set actor agent:x --json
	asJSON := false
	rest := args[:0:0]
	for _, a := range args {
		if a == "--json" || a == "-json" {
			asJSON = true
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) != 2 {
		fmt.Fprintf(os.Stderr, "usage: trace config set <actor|default_model|default_applies_to|default_authority|enforce|session_id|parent_session_id|spawned_by|timeline_retention_days|timeline_keep_events> <value> (empty value '' clears; see trace config --help)\n")
		return exitUsage
	}
	cfg, err := config.SetField(abs, rest[0], rest[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		// Unknown field / bad list is usage; invalid existing file or
		// invalid value names the file/field and is operational.
		if strings.Contains(err.Error(), "unknown field") || strings.Contains(err.Error(), "empty entry") || strings.Contains(err.Error(), "non-negative integer") {
			return exitUsage
		}
		return exitFail
	}
	return printConfig(abs, cfg, true, asJSON)
}

func printConfig(abs string, cfg config.Config, exists, asJSON bool) int {
	path := config.Path(abs)
	if asJSON {
		out := map[string]any{"ok": true, "path": path, "exists": exists, "config": cfg}
		if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "config: %v\n", err)
			return exitFail
		}
		return exitOK
	}
	fmt.Printf("path: %s\n", path)
	if !exists {
		fmt.Println("(no config file yet — set one with: trace config set actor agent:<name>)")
	}
	actor := cfg.Actor
	if actor == "" {
		actor = "(unset)"
	}
	applies := strings.Join(cfg.DefaultAppliesTo, ", ")
	if applies == "" {
		applies = "(unset)"
	}
	authority := cfg.DefaultAuthority
	if authority == "" {
		authority = "(unset — built-in: user decider=user; agent layer 0=user, deeper=agent)"
	}
	enforce := cfg.Enforce
	if enforce == "" {
		enforce = "off (default)"
	}
	fmt.Printf("actor: %s\n", actor)
	model := cfg.DefaultModel
	if model == "" {
		model = "(unset)"
	}
	fmt.Printf("default_model: %s\n", model)
	fmt.Printf("default_applies_to: %s\n", applies)
	fmt.Printf("default_authority: %s\n", authority)
	fmt.Printf("enforce: %s\n", enforce)
	identity := "claim mode (no user_public_key)"
	if cfg.UserPublicKey != "" {
		identity = "enforced (user_public_key set)"
	}
	fmt.Printf("user_identity: %s\n", identity)
	retention := "(unset — timeline compact needs --before/--keep)"
	if cfg.TimelineRetentionDays > 0 || cfg.TimelineKeepEvents > 0 {
		retention = fmt.Sprintf("retention_days=%d keep_events=%d (0 = unset; both set = union)", cfg.TimelineRetentionDays, cfg.TimelineKeepEvents)
	}
	fmt.Printf("timeline_retention: %s\n", retention)
	if len(cfg.Routes) > 0 {
		names := make([]string, len(cfg.Routes))
		for i, r := range cfg.Routes {
			names[i] = r.Name
		}
		fmt.Printf("routes: %d custom (%s) — trace route\n", len(cfg.Routes), strings.Join(names, ", "))
	} else {
		fmt.Println("routes: (none — add custom skill/tool routes as JSON; see trace route --help)")
	}
	ident := cfg.ResolveSessionIdentity()
	fmt.Printf("session_id: %s\nparent_session_id: %s\nspawned_by: %s\n", orUnset(ident.SessionID), orUnset(ident.ParentSessionID), orUnset(ident.SpawnedBy))
	return exitOK
}

// loadCaptureConfig reads config defaults for a capture command.
// Invalid config is a hard error (printed here, exitFail): never
// silently record under the wrong actor/authority.
func loadCaptureConfig(root, cmd string) (config.Config, int) {
	abs, err := resolveRoot(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
		return config.Config{}, exitFail
	}
	cfg, _, err := config.Load(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
		return config.Config{}, exitFail
	}
	return cfg, exitOK
}
