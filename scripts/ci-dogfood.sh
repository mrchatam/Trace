#!/usr/bin/env bash
# CI dogfood checks, run from the repo root with a built trace binary:
#   bash scripts/ci-dogfood.sh ./bin/trace
#
# Blocking:
#   1. trace/graph.json imports into a fresh store.
#   2. `rules --core --write` then `--check` is idempotent on a scratch
#      AGENTS.md (the generation mechanism works end to end).
#   3. Seed round-trip: export -> import into a second fresh store ->
#      export yields canonically identical JSON (list order in exports is
#      not deterministic, so compare canonicalized, ignoring
#      exported_at_commit).
# Advisory (warns, never fails):
#   4. `rules --core --check` against this repo's committed AGENTS.md,
#      using the graph.json-imported store. This currently reports stale:
#      graph.json carries legacy layer-0 decisions from the removed HTTP
#      surface (and rendering now prefixes short ids), which the committed
#      core-rules block does not list. Regenerating AGENTS.md from that
#      graph is a curation decision, not a CI fix — once it is made, drop
#      the `|| true` below and make this blocking.
set -euo pipefail

TRACE="${1:-./bin/trace}"
ROOT="$PWD"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/a" "$TMP/b"
cp AGENTS.md "$TMP/a/AGENTS.md"

echo "ci-dogfood: seed import trace/graph.json"
"$TRACE" -C "$TMP/a" seed import "$ROOT/trace/graph.json" > "$TMP/import-a.json"

echo "ci-dogfood: rules --core --write + --check (scratch AGENTS.md)"
"$TRACE" -C "$TMP/a" rules --core --write
"$TRACE" -C "$TMP/a" rules --core --check

echo "ci-dogfood: seed export -> import -> export round-trip"
"$TRACE" -C "$TMP/a" seed export -o "$TMP/out1.json"
"$TRACE" -C "$TMP/b" seed import "$TMP/out1.json" > "$TMP/import-b.json"
"$TRACE" -C "$TMP/b" seed export -o "$TMP/out2.json"
python3 - "$TMP/out1.json" "$TMP/out2.json" <<'PY'
import json, sys
def canon(x):
    if isinstance(x, dict):
        return {k: canon(v) for k, v in sorted(x.items()) if k != "exported_at_commit"}
    if isinstance(x, list):
        return sorted((canon(i) for i in x), key=lambda i: json.dumps(i, sort_keys=True))
    return x
a = canon(json.load(open(sys.argv[1])))
b = canon(json.load(open(sys.argv[2])))
if a != b:
    for k in sorted(set(a) | set(b)):
        if a.get(k) != b.get(k):
            print(f"ci-dogfood: seed round-trip differs in {k!r}", file=sys.stderr)
    sys.exit(1)
print("ci-dogfood: seed round-trip canonically identical")
PY

echo "ci-dogfood: rules --core --check against repo AGENTS.md (advisory)"
if "$TRACE" -C "$TMP/a" rules --core --check --agents "$ROOT/AGENTS.md"; then
  echo "ci-dogfood: repo AGENTS.md core rules are current"
else
  echo "::warning::AGENTS.md core-rules block is stale vs trace/graph.json (known legacy layer-0 decisions); curate/regenerate, then make this check blocking in scripts/ci-dogfood.sh"
fi

echo "ci-dogfood: OK"
