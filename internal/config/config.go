package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is .trace/config.json: mostly local, per-checkout defaults.
// It is deliberately not part of the seed graph — who is acting and
// which paths they usually touch are properties of this
// checkout/agent, not of the project's decisions. The exception is
// user_public_key, which is meant to be committed so clones enforce
// the same user identity; committing the file therefore requires a
// .gitignore exception for it (.trace/* + !.trace/config.json, the
// rest of .trace/ stays local) and removing local-only fields
// (actor, default_model, user_key_path, session lineage) first.
// `trace auth keygen` prints both warnings when they apply.
//
// Precedence everywhere these apply: explicit flag/field > config >
// built-in default. A present-but-invalid file is an error naming the
// file and field, never silently ignored: silently dropping a typo'd
// actor would attribute decisions to nobody, and silently dropping a
// typo'd default_authority would mint rules at the wrong authority.
type Config struct {
	// Enforce is the gate mode: off|warn|strict (empty = off).
	Enforce string `json:"enforce,omitempty"`
	// Actor is the claimed actor for decide/add decision/record
	// (user[:name]|agent[:name] by convention; any non-empty string).
	Actor string `json:"actor,omitempty"`
	// DefaultModel is model/agent provenance for new decisions (#49).
	DefaultModel string `json:"default_model,omitempty"`
	// DefaultAppliesTo is the path-glob scope for new decisions that
	// do not pass --applies-to/applies_to explicitly.
	DefaultAppliesTo []string `json:"default_applies_to,omitempty"`
	// DefaultAuthority is user|agent|provisional for new decisions
	// that do not pass --authority/authority explicitly. Empty =
	// built-in rule (user decider → user; agent layer 0 → user,
	// deeper → agent).
	DefaultAuthority string `json:"default_authority,omitempty"`
	// UserPublicKey is the base64 ed25519 public key whose private
	// half must sign user-authority actions (trace auth keygen).
	// Safe to commit with the config; empty = claim mode (actor
	// strings unverified).
	UserPublicKey string `json:"user_public_key,omitempty"`
	// UserKeyPath optionally points at the private key file for
	// transparent CLI signing (default ~/.config/trace/user.key,
	// TRACE_USER_KEY env wins). Never commit the private key.
	UserKeyPath string `json:"user_key_path,omitempty"`
	// Session lineage (#137): this checkout/agent session identity.
	// Env TRACE_SESSION_ID / TRACE_PARENT_SESSION_ID / TRACE_SPAWNED_BY win.
	SessionID       string `json:"session_id,omitempty"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	SpawnedBy       string `json:"spawned_by,omitempty"`
	// TimelineRetentionDays / TimelineKeepEvents are the retention
	// policy `trace timeline compact` applies when neither --before
	// nor --keep is passed (#36): summarize non-governance events
	// older than N days and/or beyond the newest N kept. 0 = unset.
	// Both set = union. Decision/governance events are exempt
	// regardless (domain.CompactTimeline).
	TimelineRetentionDays int `json:"timeline_retention_days,omitempty"`
	TimelineKeepEvents    int `json:"timeline_keep_events,omitempty"`
	// Routes are custom skill/tool routing rules for `trace route`
	// (#50): when task text contains a When keyword or a touched path
	// matches a Paths glob, the named tool/skill is recommended with
	// the given reason. Edited as JSON in this file (no config set
	// form: routes are structured). A custom route with the same name
	// as a built-in recommendation overrides/merges with it.
	Routes []Route `json:"routes,omitempty"`
}

// Route is one custom routing rule (see Config.Routes).
type Route struct {
	// Name is the tool/skill identifier recommended, e.g.
	// "security-review" or "trace_gate".
	Name string `json:"name"`
	// Kind is tool|skill|command (empty = tool).
	Kind string `json:"kind,omitempty"`
	// When lists task-text keywords/phrases that trigger the route
	// (case-insensitive whole-word/phrase match).
	When []string `json:"when,omitempty"`
	// Paths lists path globs that trigger the route.
	Paths []string `json:"paths,omitempty"`
	// Command is the concrete invocation to suggest, if any.
	Command string `json:"command,omitempty"`
	// Reason is shown verbatim as a recommendation reason.
	Reason string `json:"reason,omitempty"`
	// Priority adjusts the route's score (-100..100).
	Priority int `json:"priority,omitempty"`
}

// Path returns the config file path for a project root.
func Path(projectRoot string) string {
	return filepath.Join(projectRoot, ".trace", "config.json")
}

// Load reads and strictly validates <root>/.trace/config.json.
// Missing file → zero Config, exists=false, no error. Unknown fields,
// wrong types, malformed JSON and invalid values are errors naming
// the file (and field where applicable).
func Load(projectRoot string) (cfg Config, exists bool, err error) {
	path := Path(projectRoot)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Config{}, false, nil
		}
		return Config{}, false, fmt.Errorf("config: %s: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		var syn *json.SyntaxError
		if errors.As(err, &syn) {
			return Config{}, true, fmt.Errorf("config: %s: malformed JSON: %v", path, err)
		}
		return Config{}, true, fmt.Errorf("config: %s: %v (fields: actor, default_model, default_applies_to, default_authority, enforce, user_public_key, user_key_path, session_id, parent_session_id, spawned_by, timeline_retention_days, timeline_keep_events, routes)", path, err)
	}
	if dec.More() {
		return Config{}, true, fmt.Errorf("config: %s: trailing data after JSON object", path)
	}
	if err := cfg.validate(path); err != nil {
		return Config{}, true, err
	}
	cfg.Actor = strings.TrimSpace(cfg.Actor)
	cfg.DefaultModel = strings.TrimSpace(cfg.DefaultModel)
	cfg.SessionID = strings.TrimSpace(cfg.SessionID)
	cfg.ParentSessionID = strings.TrimSpace(cfg.ParentSessionID)
	cfg.SpawnedBy = strings.TrimSpace(cfg.SpawnedBy)
	cfg.Enforce = strings.ToLower(strings.TrimSpace(cfg.Enforce))
	cfg.DefaultAuthority = strings.ToLower(strings.TrimSpace(cfg.DefaultAuthority))
	for i := range cfg.DefaultAppliesTo {
		cfg.DefaultAppliesTo[i] = strings.TrimSpace(cfg.DefaultAppliesTo[i])
	}
	return cfg, true, nil
}

func (c Config) validate(path string) error {
	switch strings.ToLower(strings.TrimSpace(c.Enforce)) {
	case "", "off", "warn", "strict":
	default:
		return fmt.Errorf("config: %s: field \"enforce\": %q must be off|warn|strict", path, c.Enforce)
	}
	switch strings.ToLower(strings.TrimSpace(c.DefaultAuthority)) {
	case "", "user", "agent", "provisional":
	default:
		return fmt.Errorf("config: %s: field \"default_authority\": %q must be user|agent|provisional", path, c.DefaultAuthority)
	}
	if strings.TrimSpace(c.UserPublicKey) != "" {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(c.UserPublicKey))
		if err != nil || len(raw) != 32 {
			return fmt.Errorf("config: %s: field \"user_public_key\": must be base64 ed25519 public key (32 bytes); see trace auth keygen", path)
		}
	}
	if c.TimelineRetentionDays < 0 {
		return fmt.Errorf("config: %s: field \"timeline_retention_days\": %d must be >= 0 (0 = unset)", path, c.TimelineRetentionDays)
	}
	if c.TimelineKeepEvents < 0 {
		return fmt.Errorf("config: %s: field \"timeline_keep_events\": %d must be >= 0 (0 = unset)", path, c.TimelineKeepEvents)
	}
	seenRoutes := map[string]bool{}
	for i, r := range c.Routes {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			return fmt.Errorf("config: %s: field \"routes\": entry %d has empty name", path, i)
		}
		if seenRoutes[name] {
			return fmt.Errorf("config: %s: field \"routes\": duplicate name %q", path, name)
		}
		seenRoutes[name] = true
		switch strings.ToLower(strings.TrimSpace(r.Kind)) {
		case "", "tool", "skill", "command":
		default:
			return fmt.Errorf("config: %s: field \"routes\": entry %q kind %q must be tool|skill|command", path, name, r.Kind)
		}
		if len(r.When) == 0 && len(r.Paths) == 0 {
			return fmt.Errorf("config: %s: field \"routes\": entry %q needs when keywords and/or paths globs", path, name)
		}
		for _, w := range r.When {
			if strings.TrimSpace(w) == "" {
				return fmt.Errorf("config: %s: field \"routes\": entry %q has an empty when keyword", path, name)
			}
		}
		for _, g := range r.Paths {
			if strings.TrimSpace(g) == "" {
				return fmt.Errorf("config: %s: field \"routes\": entry %q has an empty paths glob", path, name)
			}
		}
		if r.Priority < -100 || r.Priority > 100 {
			return fmt.Errorf("config: %s: field \"routes\": entry %q priority %d must be -100..100", path, name, r.Priority)
		}
	}
	for i, p := range c.DefaultAppliesTo {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("config: %s: field \"default_applies_to\": entry %d is empty", path, i)
		}
	}
	return nil
}

// Save writes cfg to <root>/.trace/config.json, creating .trace if
// needed. The config is validated first; empty fields are omitted.
func Save(projectRoot string, cfg Config) error {
	path := Path(projectRoot)
	if err := cfg.validate(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("config: %s: %w", path, err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("config: %s: %w", path, err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("config: %s: %w", path, err)
	}
	return nil
}

// SetField sets one field from its CLI string form and saves,
// preserving the other fields already in the file. An empty value
// clears the field. default_applies_to takes a comma-separated list.
// An existing invalid file is an error, not overwritten blindly.
func SetField(projectRoot, field, value string) (Config, error) {
	cfg, _, err := Load(projectRoot)
	if err != nil {
		return Config{}, err
	}
	value = strings.TrimSpace(value)
	switch field {
	case "actor":
		cfg.Actor = value
	case "default_model":
		cfg.DefaultModel = value
	case "default_authority":
		cfg.DefaultAuthority = strings.ToLower(value)
	case "enforce":
		cfg.Enforce = strings.ToLower(value)
	case "user_public_key":
		cfg.UserPublicKey = value
	case "user_key_path":
		cfg.UserKeyPath = value
	case "session_id":
		cfg.SessionID = value
	case "parent_session_id":
		cfg.ParentSessionID = value
	case "spawned_by":
		cfg.SpawnedBy = value
	case "timeline_retention_days", "timeline_keep_events":
		n := 0
		if value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 0 {
				return Config{}, fmt.Errorf("config: field %q: %q must be a non-negative integer (empty or 0 clears)", field, value)
			}
			n = parsed
		}
		if field == "timeline_retention_days" {
			cfg.TimelineRetentionDays = n
		} else {
			cfg.TimelineKeepEvents = n
		}
	case "default_applies_to":
		cfg.DefaultAppliesTo = nil
		if value != "" {
			for _, p := range strings.Split(value, ",") {
				p = strings.TrimSpace(p)
				if p == "" {
					return Config{}, fmt.Errorf("config: field \"default_applies_to\": empty entry in %q (comma-separated globs, e.g. 'cmd/**,internal/**')", value)
				}
				cfg.DefaultAppliesTo = append(cfg.DefaultAppliesTo, p)
			}
		}
	default:
		return Config{}, fmt.Errorf("config: unknown field %q (want actor|default_model|default_applies_to|default_authority|enforce|user_public_key|user_key_path|session_id|parent_session_id|spawned_by|timeline_retention_days|timeline_keep_events)", field)
	}
	if err := Save(projectRoot, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// ApplyDecisionDefaults fills empty decision-capture fields from cfg:
// actor, authority and applies_to. Explicit values always win; an
// explicit empty applies_to slice is indistinguishable from unset and
// also takes the default (pass a glob to override).
func (c Config) ApplyDecisionDefaults(actor, authority string, appliesTo []string) (string, string, []string) {
	if strings.TrimSpace(actor) == "" {
		actor = c.Actor
	}
	if strings.TrimSpace(authority) == "" {
		authority = c.DefaultAuthority
	}
	if len(appliesTo) == 0 && len(c.DefaultAppliesTo) > 0 {
		appliesTo = append([]string(nil), c.DefaultAppliesTo...)
	}
	return actor, authority, appliesTo
}

// ApplyActorDefault fills an empty record actor from cfg.
func (c Config) ApplyActorDefault(actor string) string {
	if strings.TrimSpace(actor) == "" {
		return c.Actor
	}
	return actor
}

// SessionIdentity is the effective spawn lineage for this process.
type SessionIdentity struct {
	SessionID       string `json:"session_id,omitempty"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	SpawnedBy       string `json:"spawned_by,omitempty"`
	Actor           string `json:"actor,omitempty"`
	Model           string `json:"model,omitempty"`
}

// ResolveSessionIdentity: env wins over config (a parent harness
// spawns a child with TRACE_SESSION_ID/TRACE_PARENT_SESSION_ID set;
// config is the per-checkout fallback).
func (c Config) ResolveSessionIdentity() SessionIdentity {
	pick := func(env, cfg string) string {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v
		}
		return cfg
	}
	return SessionIdentity{
		SessionID:       pick("TRACE_SESSION_ID", c.SessionID),
		ParentSessionID: pick("TRACE_PARENT_SESSION_ID", c.ParentSessionID),
		SpawnedBy:       pick("TRACE_SPAWNED_BY", c.SpawnedBy),
		Actor:           c.Actor, Model: c.DefaultModel,
	}
}
