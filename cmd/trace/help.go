package main

import (
	"fmt"
	"io"
)

func printHelp(w io.Writer) {
	fmt.Fprint(w, `trace — decision record + flight recorder for AI coding agents

Usage:
  trace [-C <root>] <command> [args]

Global:
  -C, --project <dir>   Project root (default: cwd). Resolved with filepath.Abs only
                        (no parent .trace walk-up). One open store per root
                        (.trace/trace.lock; single-writer intentional). Serialize
                        CLI↔MCP (or parallel Trace) on one root, or use separate
                        -C / worktree roots.

Refs:
  Decisions/tasks/goals have human short ids (D1, T1, G1, …) assigned at
  creation and shown alongside their UUIDs. Everywhere a command takes
  an id it also accepts a short id, a UUID prefix of at least 6 chars,
  or an exact title (ambiguous refs error listing candidates).

Commands:
  help | -h | --help    Show this help (exit 0)
  version | --version   Print build identity (version[+commit]; exit 0)
  init                  Create/open .trace/trace.db (not project-root trace.db);
                        print DB path
  index [--force] [paths...]  Index supported files (file-local incremental; empty argv walks tree, skips unchanged content_hash unless --force; stderr: indexed / hash_skipped / skipped / removed)
  index status          JSON: head, last_indexed_commit, stale, hook_installed,
                        supported_languages (see docs/INDEX_LANG_POLICY.md)
  index watch [--debounce 300ms] [paths...]
                        Foreground fsnotify watcher; debounced IndexFile per change;
                        SIGINT exits (not a daemon). Git-hook remains primary freshness.
  reindex [paths...]    Alias of index (same file-local IndexFile path)
  add <kind> …          Create entity via domain (goal|task|decision|assumption|
                        discovery|plan-change|claim|evidence)
                        Promotion path: after a BLOCKING discovery, run
                        add task --from-discovery <id> [--goal-id <id>]
                        add decision requires --rule (governed rule; same
                        flags as decide: --why/--parent/--layer/--authority/
                        --applies-to/--by) — bare decisions are refused.
  link <rel> …          Link via domain (goal-task|decision-task|
                        discovery-plan-change|discovery-mentions-task|claim-evidence|
                        scope-member|scope_member|api-contract|api_contract|
                        implements|blocks)
  graph infer [--dry-run]
                        Opt-in scope-membership inference (R-PATH/R-TITLE).
                        Writes scope_member with source_type=INFERRED (confidence 0.4).
                        Does not run on trace index / watch; no daemon.
  transition …          Transition task work_state via domain.TransitionTask
                        (DONE needs Review PASS + --as-operator, or --allow-done hatch;
                        linked FAIL blocks DONE even with sibling PASS; --evidence alone
                        ≠ DONE; --as-operator is a conscious claim, flag≠identity / not
                        verified operator identity; Actor string ≠ auth;
                        --allow-done prints a loud WARNING on success).
                        Optional --enforce runs the gate (for=done) before
                        DONE; exit 1 when blocked. Without --enforce, behavior unchanged.
                        --enforce does not bypass review PASS/--as-operator domain checks
                        when gate allows.
  review create|set|get|show|list|residual …
                        Create review (+optional --task), set result,
                        get|show by --id, list [--task], or residual add|list
  impact …              Decision impact (finding add|list; alternative add|list|recommend;
                        report; walk --seed file:<id>|symbol:<id> [--depth 1|2])
  seed import [--merge] <file>
                        Import seed JSON v1 through domain APIs. Relative <file> resolves
                        under -C project root; absolute paths unchanged. Import does
                        not auto-spawn tasks. Plain import upserts (same UUID replaces).
                        --merge unions into an existing store without overwriting:
                        identical records skip, differing same-id records are reported
                        as conflicts with the differing fields (stored row unchanged,
                        exit 2), new records insert preserving short ids (collision
                        remaps reported), links/relations/scopes/applies_to union,
                        events idempotent by id. Summary JSON carries per-kind
                        inserted/skipped/conflicts/remaps counts.
  seed export [-o <file>] [--strict] [--enforce] [--task <id>]
                        Export seed JSON v1 (entities, links, scopes, reconsiderations,
                        findings/alternatives when present) to stdout or -o.
                        Recommended commit path: trace/graph.json (.trace/ stays local).
                        Sets exported_at_commit (git SHA evidence, not identity)
                        when -C root is a git repo.
                        Default export omits reviews, transitions, and task work_state;
                        flight-recorder events are included (--no-events opts out).
                        After seed import, clone tasks are PENDING until the clone
                        operator transitions them.
                        --strict validates export honesty (export gate per active
                        task, or --task only). --enforce requires --strict; exit 1 and
                        no write on violation. --strict alone warns on stderr, exit 0.
                        Without --strict, thin graphs (discoveries=0 decisions=0) still
                        emit a stderr warn (write-before-export nudge); exit stays 0.
  tasks [--goal <id>] [--limit N] [--cursor C] [--all] [--work-state S]
                        List tasks as JSON page {items,count,truncated,next_cursor?};
                        default limit 50 (max 500); --all unbounded; optional --goal / --work-state
  tasks conflicts [--task <id>]
                        Advisory overlaps between active tasks (JSON ok + conflicts[])
  why <type> <id>       Causal explanation (JSON WhyResult on stdout)
  context <task-id>     Rules-first context packet: governing rules,
                        linked provenance, decisions-first hits, impact
                        (json|markdown|both; no graph expansion)
  gate --task <id> [--for edit|done|export] [--path <p>] [--session <id>]
                        Gate check: task exists, not terminal (edit), index
                        not drifted (done); governing rules returned,
                        needs_review blocks, other sessions' overlapping
                        actor claims warn. JSON {allowed,violations} on
                        stdout. Exit 0 allowed, 1 blocked (default --for edit)
  config [--json]       Show effective .trace/config.json + path.
  config set <field> <value>
                        Set a capture default (empty value clears):
                        actor (decide/add decision/record claimed actor),
                        default_applies_to (comma-separated globs),
                        default_model, default_authority (user|agent|provisional),
                        enforce (off|warn|strict; default off).
                        Explicit flags win over config, config over
                        built-in defaults. Invalid config is an error
                        naming the file/field, never silently ignored.
                        Example: trace config set actor agent:claude
  session start|end|show|lineage
                        Spawn lineage: register session + parent/spawner;
                        show session decisions/events/children; lineage
                        traces a decision to actor/model/session chain.
  whoami                Effective actor/model/session (env > config)
  actors [--for <path>] [--task <ref>] [--since 168h] [--json]
                        Relevance-scoped view of other actors: active
                        claims overlapping the path/task (or its
                        subsystem) + recent decisions governing it.
                        Unscoped = presence only (active claims).
  claim --path <p>|--task <ref> [--ttl 2h] [--note …] [--json]
                        Advisory presence claim with expiry: announce
                        what this session is working on. Overlapping
                        claims warn at the gate, never block. Renew
                        by claiming again; session end releases.
  claim list [--all]    Active claims (--all: incl. expired/released)
  claim release <id>    Release own claim early
  migrate status        Report applied / embed migration versions
  backup -o <path>      Snapshot .trace/trace.db (optional --include-token)
  restore <path>        Install snapshot into .trace/trace.db ([--force])
  auth keygen [--key <path>] [--force]
                        Create user ed25519 keypair: private key outside
                        repo (~/.config/trace/user.key), public key in
                        .trace/config.json. Commit the config so clones
                        enforce it (keygen warns if git ignores it and
                        names local-only fields to remove first); keep
                        the rest of .trace/ local. Then user-authority
                        actions require a signature; unsigned --by user
                        is rejected (agents propose). Without a key,
                        actor is a claimed string (claim mode).
  auth set|clear|status Local .trace/access.token gate (TRACE_ACCESS_TOKEN);
                        status also reports user-identity mode
  install detect|uninstall <target>|cursor|claude|cursor-hook|git-hook|merge-driver …
                        Marker-gated install registry: detect (JSON, no writes);
                        install cursor [--write] [--bin] [--mcp-json]
                        (MCP + project enforcement rules .cursor/rules/trace-enforcement.mdc
                        + AGENTS.md block; print: MCP JSON stdout, rules hint stderr);
                        install claude [--write] (CONDITIONAL: needs .claude/ or
                        CLAUDE.md; MCP + claude rules + AGENTS.md block);
                        install cursor-hook [--write] (CONDITIONAL: needs .cursor/;
                        preToolUse hook → trace gate --for edit; TRACE_TASK_ID);
                        install git-hook [--write] (CONDITIONAL: needs
                        git work tree; post-commit + pre-push fragments, never wraps
                        git commit); uninstall <target>. Environment: TRACE_TASK_ID,
                        TRACE_PROJECT_ROOT. Cursor print/--write keeps DF-22 reload tip;
                        confirm with trace_version.
  decide "<title>" [--rule …] [--why …] [--parent <id>] [--layer N]
                        [--authority user|agent|provisional] [--applies-to <glob>]…
                        [--rel kind:<decision-id>]… [--by user[:name]|agent[:name]]
                        [--propose] [--json]
                        Record a layered decision as a binding rule. Authority
                        defaults to user when the decider (--by) is the user
                        (any layer); for agents layer 0=user, deeper agent.
                        An agent
                        recording a user-authority decision gets a proposal.
                        --by is a claimed actor; with a user key configured
                        (trace auth keygen) user-authority actions require
                        a signature and unsigned --by user is rejected.
                        --by/--authority/--applies-to default from
                        .trace/config.json (trace config) when omitted.
  decide --from-file decisions.md [--dry-run] [--json]
                        Batch-capture a skeleton from markdown
                        (## Title + - rule:/- why:/- parent:/… fields;
                        parent may name an earlier heading by title).
                        All-or-nothing; --dry-run validates and shows
                        the authority/lifecycle outcome, writes nothing.
                        Format: trace decide --help
  extract --from-git <range> | --from-file <path> | --stdin [--json]
                        Extract decision candidates (deterministic
                        heuristics, no LLM) from commit messages+diff
                        stats, a markdown/ADR/AGENTS.md file, or
                        transcript text, as batch-capture markdown
                        with source/confidence comments. Never writes
                        decisions: review, then decide --from-file
                        --dry-run. Format: trace extract --help
  rules --for <path> [--task <id>] [--budget <chars|Nt>] [--json]
                        Governing accepted decisions for a path/task,
                        ancestors first, with pending proposals + warnings.
                        Read this BEFORE editing governed paths.
                        --budget trims low-relevance rules to fit
                        (N chars, or Nt ~tokens); layer-0/user/
                        needs_review always kept, dropped[] explains
                        each trim with its relevance score, and
                        sufficiency signals full|sufficient|partial|
                        over_budget_core.
  rules --core [--write|--check] [--agents <path>] [--json]
                        Always-on core rules (layer 0 / user-authority) as
                        a markdown block. --write splices it into AGENTS.md
                        between trace:core-rules markers (idempotent);
                        --check exits nonzero if stale/missing (CI).
  decisions [--json]    Decision skeleton tree by layer; flags
                        [provisional — undecided], [needs_review], [proposed]
  decisions reconfirm <id> [--by <actor>] [--json]
                        Clear needs_review after re-checking vs ancestors
  decisions retire <id> --why "…" [--by <actor>] [--json]
                        Stop governing (leaves rules/core/gate) without a
                        successor; history kept, descendants needs_review.
                        User-authority decisions retire only by the user.
  decisions relayer <id> --layer N [--parent <ref>|-] --why "…" [--by <actor>]
                        Move a mis-filed decision to another layer/parent;
                        audited (decision.relayered), rule untouched
  decisions relate <from> <kind> <to> [--why "…"] [--by <actor>]
                        Record refines|constrains|depends_on|conflicts_with
                        between existing decisions. Compose pairs use
                        refines/depends_on; constrains means true
                        governance (expands rules packets).
  decisions unrelate <from> <kind> <to> [--why "…"] [--by <actor>]
                        Remove a relation (audited)
  decisions retype <from> <old> <new> <to> --why "…" [--by <actor>]
                        Change a relation kind (audited)
  decisions conflicts [--json]
                        List possible-conflict pairs: same layer,
                        overlapping applies_to, no relation (advisory)
  decisions sweep [--json]
                        Deterministic contradiction sweep: rule-text
                        polarity/antonym opposition + shared subject +
                        scope overlap across all layers, plus active
                        discoveries/assumptions vs governing rules.
                        Ranked advisory findings with evidence;
                        writes nothing. No LLM.
  stale [--json] [--assumption-age-days N]
                        Deterministic staleness scan: accepted decisions
                        whose observed files changed in git since they
                        were made/reconfirmed, dependency versions in
                        go.mod/package.json that no longer match the
                        versions decision/assumption text mentions, and
                        old active assumptions whose linked files moved
                        (age threshold N days, default 90). Ranked
                        advisory findings, remedy reconfirm vs
                        supersede; writes nothing. No network/LLM.
  route --task <ref> | --text <description> | --for <path>…
                        [--limit N] [--record] [--record-decision] [--json]
                        Deterministic skill/tool routing (#50): ranked
                        recommendations (trace tools, test/build, search,
                        review, domain skills) with reasons, from task
                        text + touched paths + governing decisions +
                        custom routes in .trace/config.json ("routes":
                        [{name,kind,when,paths,command,reason,priority}]).
                        Positional words count as --text. Advisory;
                        writes nothing unless --record (route.recommended
                        event) and/or --record-decision (agent decision).
  decisions export-files <dir> [--json]
                        One markdown file per decision
                        (<shortid>-<slug>.md, frontmatter + Rule/Why/
                        Status) for reviewable git diffs. Deterministic:
                        re-export of an unchanged store is byte-identical;
                        stale decision files in <dir> are removed.
                        Relative <dir> resolves under the project root.
                        Decision files carry decisions only (no tasks/
                        links/events) — trace/graph.json stays canonical.
  decisions import-files <dir> [--dry-run] [--by <actor>] [--json]
                        Merge decision files back, never overwriting:
                        match by uuid then short_id; identical skips,
                        differing is a reported conflict (stored row
                        unchanged, exit nonzero), new records insert
                        preserving uuid/short_id. Creating an accepted
                        user-authority decision requires a user actor
                        (--by, else config actor); agents get proposals
                        for fresh captures. --dry-run writes nothing.
  propose <decision-id> --why "…" [--title …] [--rule …] [--by <actor>] [--json]
                        Propose a successor; current rule binds until accepted
  supersede <decision-id> --why "…" [--title …] [--rule …] [--by <actor>] [--json]
                        Direct successor (agent/provisional authority, or user
                        actor). Refused for user-authority decisions by agents.
  accept|reject <proposal-id> --by <actor> [--why "…"] [--json]
                        Decide a proposal (user actor required when it touches
                        a user-authority decision); rejection reason recorded
  record --type <type> (--task <id> | --entity-type <t> --entity-id <id> | --session <id>)
                        Flight recorder: append one agent action (tool.call|
                        command.run|file.edited|session.started|session.ended|
                        agent.note|…) [--actor <a>] [--summary <text>]
                        [--payload '<json object>']; JSON {ok,event} on stdout.
                        --actor defaults from .trace/config.json actor.
                        Explicit reporting only — Trace does not capture
                        transcripts/tool calls by itself.
  timeline [--task <id>] [--entity-type <t> --entity-id <id>] [--limit N] [--json]
                        Flight-recorder history, chronological (insertion)
                        order; one line per event (time, type, actor,
                        summary), --json for {ok,events,count}. Unscoped =
                        most recent across the project (default 50, cap 500).
                        Every command accepts --json; where JSON is already
                        the default output it is a no-op.
  timeline compact [--before YYYY-MM-DD|--keep N] [--dry-run] [--json]
                        Fold old non-governance recorder events into
                        per-entity timeline.compacted summaries (counts by
                        type + covered range) and collapse identical
                        duplicates to the first occurrence. Decision/
                        governance events are NEVER deleted. No flag =
                        retention policy from config
                        (timeline_retention_days/timeline_keep_events);
                        neither flag nor policy is a usage error.
  search <query> [--limit N] [--kind decision|task|symbol|all] [--matcher and|ops]
                        Decisions-first full-text search (decisions rank
                        above code symbols; --kind symbol for code lookup);
                        JSON {ok,hits,count,limit,matcher,kind,query_note?,
                        graph_sync_honesty?} on stdout
Handoff:
  Thin handoff SoT — predecessor task body (+ linked decisions via retrieval) is
  the source of truth (no first-class handoff entity). Successors must Trace-pull
  with trace context / trace why (and trace tasks as needed).

Build note:
  Release archives (both binaries) and checksums:
    https://github.com/mrchatam/Trace/releases   (after the first v* tag)
  Or, once a version is tagged:
    CGO_ENABLED=1 go install github.com/mrchatam/Trace/cmd/trace@latest
    CGO_ENABLED=0 go install github.com/mrchatam/Trace/cmd/trace-mcp@latest
  From a checkout:
    CGO_ENABLED=1 go build -o bin/trace ./cmd/trace
    CGO_ENABLED=0 go build -o bin/trace-mcp ./cmd/trace-mcp
    cp -f bin/trace bin/trace-mcp ~/.local/bin/   # or any dir on PATH
  Then from a Trace project: trace init
  (CGO_ENABLED=1 + a C compiler required for trace — tree-sitter analyzers;
  trace-mcp and the store are pure Go.)
  Note: trace install … configures agents/MCP/hooks — it does not put the
  trace binary on PATH.

Exit codes: 0 success | 1 usage | 2 operational failure
`)
}
