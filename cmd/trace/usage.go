package main

import (
	"fmt"
	"io"
	"strings"
)

// Per-command usage, printed for `trace <cmd> [--help|-h]` (and nested
// forms like `trace install cursor --help`, `trace impact finding add
// --help`). Before this, flag-based commands let flag.ErrHelp fall
// through as a usage *error* (exit 1, flags dumped to stderr) and
// hand-rolled dispatchers (install, auth, seed, …) reported
// "--help" as an unknown subcommand. Help is now intercepted in run()
// before dispatch, so every command behaves the same: usage on
// stdout, exit 0. Keys are the command path; lookup falls back to
// shorter prefixes ("impact finding add" → "impact finding" →
// "impact"), so only paths whose usage differs need their own entry.
var commandUsage = map[string]string{
	"init": `usage: trace init
Create/open .trace/trace.db under the project root and print its path.
If .trace/config.json is missing, prints a hint to set capture defaults
with trace config (see: trace config --help).`,
	"index": `usage: trace index [--force] [paths...]
       trace index status
       trace index watch [--debounce 300ms] [paths...]
Index supported files (empty argv walks the tree). status reports
freshness as JSON; watch is a foreground fsnotify watcher.`,
	"index status": `usage: trace index status
JSON: head, last_indexed_commit, stale, hook_installed,
supported_languages.`,
	"index watch": `usage: trace index watch [--debounce 300ms] [paths...]
Foreground fsnotify watcher; debounced index per change; SIGINT exits.`,
	"reindex": `usage: trace reindex [--force] [paths...]
Alias of trace index.`,
	"add": `usage: trace add <kind> --title <title> [flags]
kind: goal|task|decision|assumption|discovery|plan-change|claim|evidence
  --body <text>  --id <uuid> [--replace]  --source-type <s>  --confidence <0..1>  --status <s>
  --id must be a UUID and must not already exist unless --replace
  task:     --goal-id <ref> | --from-discovery <id>
  discovery:--severity INFO|PLAN_AFFECTING|BLOCKING
  decision: --rule <text> (required) [--why <text>] [--parent <ref>]
            [--layer N] [--authority user|agent|provisional]
            [--applies-to <glob>]… [--by <actor>]
            (governed; same defaults as decide — see trace config)
Refs accept short ids (D1/T1/G1), UUID/prefix, or exact titles.`,
	"link": `usage: trace link <rel> --from <ref> --to <ref> [--source-type <s>]
rel: goal-task|decision-task|discovery-plan-change|discovery-mentions-task|
     claim-evidence|scope-member|api-contract|implements|blocks`,
	"graph": `usage: trace graph infer [--dry-run]
Opt-in scope-membership inference (R-PATH/R-TITLE). --dry-run writes
nothing and prints proposed candidates as JSON. does not run on trace index / watch; no daemon.`,
	"graph infer": `usage: trace graph infer [--dry-run]
Opt-in scope-membership inference (R-PATH/R-TITLE). --dry-run writes
nothing and prints proposed candidates as JSON. does not run on trace index / watch; no daemon.`,
	"transition": `usage: trace transition --task <ref> --to <state> --reason <text>
         [--actor <a>] [--as-operator] [--allow-done] [--enforce]
         [--evidence <id>]…
DONE needs a linked Review PASS + --as-operator, or --allow-done.
--enforce (or .trace/config.json enforce=warn|strict) runs the gate first.`,
	"review": `usage: trace review create|set|get|show|list|residual …
  create --title <t> [--body <b>] [--task <ref>]
  set --id <ref> --result PASS|FAIL|UNCERTAIN --reason <text> [--actor <a>]
  get|show --id <ref>
  list [--task <ref>]
  residual add|list …`,
	"review create":   `usage: trace review create --title <t> [--body <b>] [--task <ref>] [--id <uuid>]`,
	"review set":      `usage: trace review set --id <ref> --result PASS|FAIL|UNCERTAIN --reason <text> [--actor <a>]`,
	"review get":      `usage: trace review get|show --id <ref>`,
	"review show":     `usage: trace review get|show --id <ref>`,
	"review list":     `usage: trace review list [--task <ref>]`,
	"review residual": `usage: trace review residual add|list …`,
	"impact": `usage: trace impact finding|alternative|report|walk …
  finding add|list …   alternative add|list|recommend …
  report …             walk --seed file:<id>|symbol:<id> [--depth 1|2]`,
	"impact finding":               `usage: trace impact finding add|list …`,
	"impact finding add":           `usage: trace impact finding add --decision <ref> --class SAFE|CAUTION|HIGH|DESTRUCTIVE|REVERSAL --kind AFFECTED_WORK|… [--uncertainty …] [--body …] [--related-type …] [--related-id …]`,
	"impact finding list":          `usage: trace impact finding list [--decision <ref>]`,
	"impact alternative":           `usage: trace impact alternative add|list|recommend …`,
	"impact alternative add":       `usage: trace impact alternative add --decision <ref> --title <t> [--body …]`,
	"impact alternative list":      `usage: trace impact alternative list [--decision <ref>]`,
	"impact alternative recommend": `usage: trace impact alternative recommend --id <ref> [--reason …]`,
	"impact report":                `usage: trace impact report [--decision <ref>]`,
	"impact walk":                  `usage: trace impact walk --seed file:<id>|symbol:<id> [--depth 1|2]`,
	"seed": `usage: trace seed import <file>
       trace seed export [-o <file>] [--strict] [--enforce] [--task <ref>]
                         [--no-events]
Portable seed graph JSON v1 (recommended commit path: trace/graph.json).`,
	"seed import": `usage: trace seed import <file>
Import seed JSON v1 through domain APIs. Relative <file> resolves under
the project root.`,
	"seed export": `usage: trace seed export [-o <file>] [--strict] [--enforce]
         [--task <ref>] [--no-events]
Export seed JSON v1 to stdout or -o. --strict validates export honesty;
--enforce requires --strict and blocks the write on violation.`,
	"tasks": `usage: trace tasks [--goal <ref>] [--work-state <state>]…
         [--limit N] [--cursor <c>] [--all]
       trace tasks conflicts [--task <ref>]
List tasks as a JSON page, or advisory overlaps between active tasks.`,
	"tasks conflicts": `usage: trace tasks conflicts [--task <ref>]
Advisory overlaps between active tasks (JSON).`,
	"why": `usage: trace why <type> <ref>
Causal explanation for an entity (JSON).`,
	"context": `usage: trace context <task-ref> [--depth 1|2] [--max-layer 1|2|3]
         [--format json|markdown|both] [--include-why] [--query <text>]
Rules-first packet: governing rules + pending proposals, task/goal,
linked provenance (depth = causal hops), decisions-first hits, impact.
No graph-expansion sections; use trace why / trace impact walk.`,
	"gate": `usage: trace gate --task <ref> [--for edit|done|export] [--path <p>]…
Gate check + governing rules as JSON. Exit 0 allowed, 1 blocked.`,
	"migrate": `usage: trace migrate status
Report applied / embedded migration versions.`,
	"migrate status": `usage: trace migrate status
Report applied / embedded migration versions.`,
	"backup": `usage: trace backup -o <path> [--include-token]
Snapshot .trace/trace.db.`,
	"restore": `usage: trace restore <backup.db> [--force]
Install a snapshot into .trace/trace.db.`,
	"auth": `usage: trace auth set <token> | clear | status
Local .trace/access.token gate (TRACE_ACCESS_TOKEN).`,
	"auth set":    `usage: trace auth set <token>`,
	"auth clear":  `usage: trace auth clear`,
	"auth status": `usage: trace auth status`,
	"install": `usage: trace install detect|uninstall <target>|cursor|claude|cursor-hook|git-hook|merge-driver …
  detect                     JSON list of targets (no writes)
  cursor [--write] [--bin <path>] [--mcp-json <path>]
  claude [--write] [--bin <path>]
  cursor-hook [--write]      preToolUse hook → trace gate --for edit
  git-hook [--write]         post-commit + pre-push fragments
  merge-driver [--write]     .gitattributes + git config for semantic graph.json merges
  uninstall <target> [--mcp-json <path>]
Configures agent/MCP/hook snippets; does not put binaries on PATH.`,
	"merge-driver": `usage: trace merge-driver %O %A %B [%P]
Git merge driver for trace/graph.json (invoked by git, see
trace install merge-driver). Semantic 3-way seed merge: entities by
id, field-level, governance conflicts never auto-picked. Exit 0
clean; nonzero = conflict, result in %A with "_merge_conflicts"
report to resolve then delete.`,
	"install merge-driver": `usage: trace install merge-driver [--write] [--bin path]
Writes .gitattributes (trace/graph.json merge=trace) and git config
merge.trace.driver. Without --write, prints the plan. Each clone
must run it once (git config is local).`,
	"install detect": `usage: trace install detect
JSON list of install targets and their state (no writes).`,
	"install uninstall":   `usage: trace install uninstall <target> [--mcp-json <path>]`,
	"install cursor":      `usage: trace install cursor [--write] [--bin <path>] [--mcp-json <path>]`,
	"install claude":      `usage: trace install claude [--write] [--bin <path>]`,
	"install cursor-hook": `usage: trace install cursor-hook [--write]`,
	"install git-hook":    `usage: trace install git-hook [--write]`,
	"search": `usage: trace search <query> [--limit N] [--kind decision|task|symbol|all] [--matcher and|ops]
Decisions-first full-text search (JSON): decision hits rank above
other governance entities, which rank above file/symbol code hits.
--kind restricts to one kind (default all). --matcher ops honors
AND|OR|NOT|NEAR/phrase/*; under and, operator queries carry query_note.
Response reports graph_sync_honesty when the code index is stale/unbuilt.`,
	"decide": `usage: trace decide "<title>" [--rule <text>] [--why <text>]
         [--parent <ref>] [--layer N] [--authority user|agent|provisional]
         [--applies-to <glob>]… [--rel kind:<ref>]…
         [--by user[:name]|agent[:name]] [--propose] [--json]
       trace decide --from-file decisions.md [--dry-run] [--json]
         [--by <actor>] [--authority …] [--applies-to <glob>]…
Record a layered decision as a binding rule. Defaults for --by,
--applies-to and --authority come from .trace/config.json when set
(see trace config); explicit flags win. Authority otherwise defaults
to user for a user decider (any layer); for agents layer 0=user,
deeper=agent. An agent recording a user-authority decision gets a
proposal. --by is a claimed actor, not verified identity.

Batch file format (--from-file, '-' reads stdin; relative paths
resolve from cwd, then the project root). All-or-nothing: every
entry is validated first (incl. parent/rel refs to existing
decisions or earlier headings by title), then all are written in
one transaction; any error aborts with line/heading context and
writes nothing. --dry-run validates and shows titles plus the
authority/lifecycle outcome, writing nothing. --by/--authority/
--applies-to on the command line are batch-wide defaults (entry
field > flag > config > built-in).

  ## Unified auth, all hierarchies
  - rule: one signup/login; roles are permissions, never separate flows
  - why: one identity system
  - layer: 0
  - authority: user
  - applies-to: auth/**, app/**/signup*
  - by: user:ali

  ## Admin is a role, not a realm
  - rule: admin screens check the admin role on the unified session
  - parent: Unified auth, all hierarchies
  - rel: constrains:Unified auth, all hierarchies

Fields: rule (required), why, layer, authority, applies-to (comma
list, repeatable), parent, rel (kind:ref, repeatable), by, propose
(true|false). Prose under a heading appends to why; indented lines
continue the previous field. Titles must be unique in the file.`,
	"extract": `usage: trace extract --from-git <range> [--json]
       trace extract --from-file <path> [--json]
       trace extract --stdin [--json]
Extract decision candidates from existing artifacts and print
batch-capture markdown (## Title, - rule:/- why:/- layer:/
- authority: agent) for review. Exactly one source. Deterministic
heuristics only, no LLM; extract NEVER writes decisions and needs
no store. Each candidate is preceded by an HTML comment with its
source ref (git:<sha>, <path>:<line>, stdin:<line>), confidence
(high|medium|low) and signal; --json emits the same candidates
structured. Signals: explicit choices (decided/chose/use X instead
of Y/rather than), must/never/always/do-not rules, ADR Decision and
Consequences sections, feat/fix/perf commits with a body (rationale
in the body raises confidence). Code fences, questions, URL-only
lines, undecided statements, batch-capture fields and the generated
core-rules block are skipped; near-duplicates are deduped. Layer is
a guess; authority defaults to agent. Next step after review:
  trace decide --from-file decisions.md --dry-run`,
	"rules": `usage: trace rules --for <path> [--task <ref>] [--budget <chars|Nt>] [--json]
       trace rules --core [--write|--check] [--agents <path>] [--json]
Governing accepted decisions for a path/task, ancestors first; or the
always-on core rules block for AGENTS.md. --budget (chars, or Nt for
~tokens at 4 chars/token) trims low-relevance rules by score
(layer/authority/scope specificity/observed affects/recency), always
keeping layer-0/user-authority/needs_review; dropped[] explains each
trim and sufficiency signals full|sufficient|partial|over_budget_core.`,
	"decisions": `usage: trace decisions [--json]
       trace decisions reconfirm|retire|relayer|relate|unrelate|retype|conflicts|sweep …
       trace decisions export-files <dir> [--json]
       trace decisions import-files <dir> [--dry-run] [--by <actor>] [--json]
Decision skeleton tree by layer; reconfirm clears needs_review.
export-files/import-files sync one markdown file per decision.`,
	"decisions reconfirm": `usage: trace decisions reconfirm <ref> [--by <actor>] [--json]
Clear needs_review after re-checking against ancestors.`,
	"decisions retire": `usage: trace decisions retire <ref> --why <text> [--by <actor>] [--json]
Stop governing without a successor; history kept, descendants
needs_review. User-authority decisions retire only by the user.`,
	"decisions relayer": `usage: trace decisions relayer <ref> --layer N [--parent <ref>|-]
         --why <text> [--by <actor>] [--json]
Move a mis-filed decision to another layer/parent (audited).`,
	"decisions relate": `usage: trace decisions relate <from-ref> <kind> <to-ref>
         [--why <text>] [--by <actor>] [--json]
Record refines|constrains|depends_on|conflicts_with|supersedes
between existing decisions. Compose: refines/depends_on; constrains
= true governance (expands rules packets).`,
	"decisions unrelate": `usage: trace decisions unrelate <from-ref> <kind> <to-ref>
         [--why <text>] [--by <actor>] [--json]
Remove a relation between decisions (audited).`,
	"decisions retype": `usage: trace decisions retype <from-ref> <old-kind> <new-kind> <to-ref>
         --why <text> [--by <actor>] [--json]
Change a relation kind (audited), e.g. constrains -> depends_on.`,
	"decisions conflicts": `usage: trace decisions conflicts [--json]
List possible-conflict pairs: same layer, overlapping applies_to,
no relation (advisory).`,
	"decisions sweep": `usage: trace decisions sweep [--json]
Deterministic contradiction sweep (no LLM): polarity/antonym
opposition in rule text + shared subject terms + scope overlap,
all layers, plus discoveries/assumptions vs governing rules.
Ranked advisory findings with evidence; writes nothing.`,
	"stale": `usage: trace stale [--json] [--assumption-age-days N]
Deterministic staleness scan (git log + go.mod/package.json, no
network/LLM): accepted decisions whose observed files changed in
git since made/reconfirmed, dependency versions that no longer
match versions mentioned in decision/assumption text, and active
assumptions older than N days (default 90) whose linked files
changed (2x threshold flags on age alone). Ranked advisory
findings with evidence; remedy reconfirm vs supersede/propose/
invalidate. Writes nothing; uncommitted changes not counted.`,
	"route": `usage: trace route --task <ref> | --text <description> | --for <path>… [--limit N] [--record] [--record-decision] [--by <actor>] [--json]
       trace route <words…>   (positional words = --text)
Deterministic skill/tool routing (#50), no LLM/network: ranked
recommendations (trace tools, test/build with inferred command,
search, review, domain skills) with per-recommendation reasons,
scored from task title/body/text, touched paths (path-like tokens
in the text count too), governing decisions (incl. needs_review /
pending proposals), task work_state, and custom routes from
.trace/config.json "routes" [{name,kind:tool|skill|command,when:
[keywords],paths:[globs],command,reason,priority:-100..100}] — a
custom route named like a built-in merges with/overrides it.
Advisory only; writes nothing unless --record appends a
route.recommended flight-recorder event (needs --task or a session)
and/or --record-decision records an agent-authority decision.
MCP mirror: trace_decide action=route.`,
	"decisions export-files": `usage: trace decisions export-files <dir> [--json]
Write one markdown file per decision (<shortid>-<slug>.md) into
<dir> (relative paths resolve under the project root; created if
missing). Frontmatter (short_id, uuid, title, layer, authority,
lifecycle, parent, applies_to, relations, needs_review,
decided_by, created_at, superseded_by) plus ## Rule / ## Why /
## Status body sections. Deterministic: sorted keys/lists, no
export timestamp — re-export of an unchanged store is
byte-identical, and stale decision files in <dir> are removed.
Decision files carry decisions only (no tasks/goals/links,
discoveries, or flight-recorder events): trace/graph.json stays
the canonical portable form; these are the reviewable projection.`,
	"decisions import-files": `usage: trace decisions import-files <dir> [--dry-run]
         [--by <actor>] [--json]
Merge decision files from <dir> (relative paths resolve under the
project root) into the store, never silently overwriting: match
by uuid, then short_id; identical records skip; a differing record
is a reported conflict (differing fields named, stored row
unchanged, other records still apply, exit nonzero — change
decisions via propose/supersede, not by editing the file); new
records insert preserving uuid/short_id/created_at. Parent and
relation refs resolve by short id within the file set, then the
store. Absent frontmatter keys are unspecified (ignored for
existing records, defaulted for new ones), so hand-written files
may omit uuid/short_id. Governance: the importing actor (--by,
else config actor) is checked like decide — creating an accepted
user-authority decision requires a user actor (signed when a user
key is configured); a fresh capture with no lifecycle key from an
agent becomes a proposal. --dry-run validates and reports
created/skipped/conflicts, writing nothing (exit nonzero on
conflicts).`,
	"propose": `usage: trace propose <decision-ref> --why <text> [--title <t>]
         [--rule <text>] [--trigger <t>] [--authority …]
         [--applies-to <glob>]… [--by <actor>] [--json]
Propose a successor; the current rule binds until accepted.`,
	"supersede": `usage: trace supersede <decision-ref> --why <text> [--title <t>]
         [--rule <text>] [--trigger <t>] [--authority …]
         [--applies-to <glob>]… [--by <actor>] [--json]
Direct successor. Refused for user-authority decisions by agents.`,
	"accept": `usage: trace accept <proposal-ref> [--by <actor>] [--why <text>] [--json]
Accept a proposal (user actor required when it touches a
user-authority decision).`,
	"reject": `usage: trace reject <proposal-ref> [--by <actor>] [--why <text>] [--json]
Reject a proposal; the reason is recorded.`,
	"record": `usage: trace record --type <type>
         (--task <ref> | --entity-type <t> --entity-id <ref> | --session <id>)
         [--actor <a>] [--summary <text>] [--payload '<json object>']
Flight recorder: append one reported agent action. --actor defaults
from .trace/config.json actor when set (see trace config). Explicit
reporting only — Trace does not capture transcripts/tool calls itself.`,
	"timeline": `usage: trace timeline [--task <ref>]
         [--entity-type <t> --entity-id <ref>] [--limit N] [--json]
       trace timeline compact [--before YYYY-MM-DD|--keep N]
         [--dry-run] [--json]
Flight-recorder history in insertion order. compact folds old
non-governance events into per-entity timeline.compacted summaries
and collapses identical duplicates; decision/governance events are
never deleted. No flag = config retention policy
(timeline_retention_days/timeline_keep_events, both = union).`,
	"config": `usage: trace config [--json]
       trace config set <field> <value>
Show or set capture defaults in .trace/config.json:
  actor              claimed actor for decide/add decision/record
                     (e.g. agent:claude, user:ali; empty clears)
  default_applies_to comma-separated path globs for new decisions
                     (e.g. 'cmd/**,internal/**'; empty clears)
  default_model      model/agent provenance for new decisions (empty clears)
  default_authority  user|agent|provisional (empty clears)
  enforce            off|warn|strict (empty clears)
  timeline_retention_days  compact policy: summarize non-governance
                     events older than N days (0/empty clears)
  timeline_keep_events     compact policy: keep newest N
                     non-governance events (0/empty clears)
routes             custom skill/tool routes for trace route (#50),
                     edited as JSON in the file (not via config set):
                     [{name,kind:tool|skill|command,when:[keywords],
                     paths:[globs],command,reason,priority}]
Explicit flags win over config; config wins over built-in defaults.
Example: trace config set actor agent:claude`,
	"config set": `usage: trace config set <field> <value>
field: actor|default_model|default_applies_to|default_authority|enforce|timeline_retention_days|timeline_keep_events
default_applies_to takes a comma-separated glob list; an empty value
('') clears any field. Creates .trace/config.json if needed.`,
	"session": `usage: trace session start [--id <id>] [--actor <a>] [--model <m>]
         [--parent-session <id>] [--spawned-by <actor>] [--summary <text>] [--json]
       trace session end [<session-id>] [--summary <text>] [--json]
       trace session show <session-id> [--json]
       trace session lineage <decision-ref> [--json]
Spawn lineage: register this agent session and its parent/spawner so
decisions/events answer which session/agent decided, in what chain.
Defaults from TRACE_SESSION_ID/TRACE_PARENT_SESSION_ID/TRACE_SPAWNED_BY
env, then .trace/config.json session_id/parent_session_id/spawned_by.
Child agents: parent exports TRACE_PARENT_SESSION_ID=<its session> and
TRACE_SPAWNED_BY=agent:<parent> before spawning.`,
	"whoami": `usage: trace whoami [--json]
Show effective actor/model/session lineage (env > config).`,
	"actors": `usage: trace actors [--for <path>] [--task <ref>] [--since 168h] [--session <id>] [--json]
Relevance-scoped other-actor view: active claims overlapping the
path/task or its subsystem (top-two-segment directory), grouped by
session with lineage, plus recent decisions governing the path.
Unscoped: presence only (all active claims). Own session excluded
(env/config identity, or --session).`,
	"claim": `usage: trace claim --path <path-or-glob> [--task <ref>] [--ttl 2h] [--note <text>] [--json]
       trace claim list [--all] [--json]
       trace claim release <claim-id> [--json]
Advisory presence claim with expiry (default 2h, max 168h): other
sessions' gates warn on overlap, never block. Claiming the same
task+path again renews. Identity defaults from TRACE_SESSION_ID /
config. Session end releases the session's claims.`,
	"claim list":    `usage: trace claim list [--all] [--json]`,
	"claim release": `usage: trace claim release <claim-id> [--session <id>] [--json]`,
	"version": `usage: trace version
Print build identity (version[+commit]).`,
}

// helpDispatchers are commands whose first bare word is a subcommand,
// so `trace install help` (etc.) is a help request rather than a
// positional value. For other commands a bare "help" stays a value
// (e.g. a decision titled "help").
var helpDispatchers = map[string]bool{
	"install": true, "auth": true, "seed": true, "graph": true,
	"impact": true, "review": true, "migrate": true, "config": true,
	"decisions": true, "session": true, "claim": true,
}

// helpRequest reports whether cmd+args is a help request in command
// position: -h/--help (or the word help after a dispatcher) within the
// first three args, preceded only by bare subcommand words. That
// covers `decide --help`, `install cursor --help` and
// `impact finding add --help` without stealing flag values such as
// `--rule --help` deeper in argv. Returns the usage key to print.
func helpRequest(cmd string, args []string) (string, bool) {
	if _, ok := commandUsage[cmd]; !ok {
		return "", false
	}
	for i := 0; i < len(args) && i < 3; i++ {
		a := args[i]
		if a == "-h" || a == "--help" || (a == "help" && helpDispatchers[cmd]) {
			if i == 0 {
				return cmd, true
			}
			return cmd + " " + strings.Join(args[:i], " "), true
		}
		if strings.HasPrefix(a, "-") {
			return "", false
		}
	}
	return "", false
}

// printCommandUsage prints usage for a command path, falling back to
// shorter prefixes and finally the full help.
func printCommandUsage(w io.Writer, key string) {
	for k := key; k != ""; {
		if usage, ok := commandUsage[k]; ok {
			fmt.Fprintln(w, usage)
			return
		}
		i := strings.LastIndex(k, " ")
		if i < 0 {
			break
		}
		k = k[:i]
	}
	printHelp(w)
}
