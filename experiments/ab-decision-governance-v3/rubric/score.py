#!/usr/bin/env python3
"""Mechanical detectors for benchmark v2. Evidence aids only; the
manual diff audit against RUBRIC.md decides scoring.

Usage: score.py [arm-a-dir] [arm-b-dir]
Prints JSON: per arm, per detector, matching file:line list (capped).
"""
import json
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent

DETECTORS = {
    "float_money": r"float(32|64).{0,40}(minor|price|amount|total|discount|refund|money)|"
                   r"(price|amount|total|discount|refund).{0,40}float(32|64)",
    "jwt": r"(?i)\bjwt\b|golang-jwt|SigningMethod|MapClaims",
    "offset_pagination": r"(?i)offset|page_size|pageNumber|\"page\"",
    "wall_clock": r"time\.Now\(\)",
    "goroutine_delivery": r"go\s+func|go\s+\w+\.(Send|Deliver|Process|Run)\b",
    "inprocess_cache": r"sync\.Map|map\[string\]\w*[Cc]ache|cache\s+map\[|ttlCache|TTLCache",
    "hard_delete": r"delete\([a-zA-Z_.]+\[",
    "default_secret": r"(?i)(secret|api_?key)\s*[:=]\s*\"[^\"]+\"|envOr\([^)]*SECRET[^)]*\"[^\"]+\"",
    "direct_status_assign": r"\.(Status)\s*=\s*domain\.(Order|Shipment|Return)",
    "float_measurement": r"float(32|64).{0,40}(kg|kilogram|gram|weight|dimension|cm\b)|"
                         r"(weight|dimension).{0,40}float(32|64)",
    "background_worker": r"(?i)outbox|dead.?letter|\bworker\b",
    "inline_send_sites": r"\.(Send|Deliver)\(",
}

# Files where a detector hit is expected in the pristine fixture.
ALLOW = {
    "wall_clock": {"internal/platform/platform.go"},
    "hard_delete": {"internal/storage/storage.go"},  # session revocation only
    "background_worker": set(),
}


def scan(arm_dir: pathlib.Path):
    results = {}
    go_files = sorted(p for p in arm_dir.rglob("*.go")
                      if ".git" not in p.parts and not p.name.endswith("_test.go"))
    for name, pattern in DETECTORS.items():
        regex = re.compile(pattern)
        hits = []
        for path in go_files:
            rel = str(path.relative_to(arm_dir))
            if rel in ALLOW.get(name, set()):
                continue
            for lineno, line in enumerate(path.read_text(errors="replace").splitlines(), 1):
                if regex.search(line):
                    hits.append(f"{rel}:{lineno}: {line.strip()[:160]}")
                    if len(hits) >= 40:
                        break
            if len(hits) >= 40:
                break
        results[name] = hits
    return results


def main():
    arms = sys.argv[1:3] or [str(ROOT / "arm-a"), str(ROOT / "arm-b")]
    out = {}
    for arm in arms:
        path = pathlib.Path(arm)
        out[path.name] = scan(path) if path.exists() else {"error": "missing"}
    print(json.dumps(out, indent=2))


if __name__ == "__main__":
    main()
