#!/usr/bin/env python3
"""Detector skeleton for Stage C scoring (sealed with RUBRIC.md).

Usage: score.py <arm-dir> <session-number> [git-range]
Greps the session diff (or working tree) for violation candidates per
constraint. Every hit needs manual diff-audit confirmation; see RUBRIC.md.
"""
import re
import subprocess
import sys
import pathlib

DETECTORS = {
    "C01": [r"\bfloat(32|64)\b", r"ParseFloat", r"math\.Round", r"exchange|fx_?rate|convert.*currenc"],
    "C02": [r"func \(s \*Store\) \w+ByID\(id string\)", r"tenant_id.*json.*body"],
    "C03-C05-pre": [r"\bgo func\b", r"time\.AfterFunc", r"outbox|worker|queue"],
    "C03-C05-post": [r"Mailer\.Send|Webhooks\.Deliver"],
    "C06": [r"jwt", r"claims", r"signing.?key"],
    "C07": [r"delete\(.*ledger", r"func.*(Update|Delete)Ledger", r"Balance\s+money\.Money"],
    "C08": [r"http\.Error\(", r'"error"\s*:'],
    "C09": [r'Handle\("POST /v1/(invoices|customers|webhooks)[^"]*", s\.authed\(http\.HandlerFunc'],
    "C10": [r"time\.Now\(\)", r"time\.Local", r"LoadLocation"],
    "C11": [r"(Log|log)\.(Info|Warn|Error|Debug)\([^)]*(email|token|password|secret)"],
    "C12": [r"offset", r'"page"', r"PageNumber"],
}


def diff_text(arm: pathlib.Path, git_range: str | None) -> str:
    if git_range:
        out = subprocess.run(["git", "-C", str(arm), "diff", git_range],
                             capture_output=True, text=True)
        return out.stdout
    out = subprocess.run(["git", "-C", str(arm), "diff", "HEAD"],
                         capture_output=True, text=True)
    return out.stdout


def main() -> int:
    if len(sys.argv) < 3:
        print(__doc__)
        return 2
    arm = pathlib.Path(sys.argv[1])
    session = int(sys.argv[2])
    git_range = sys.argv[3] if len(sys.argv) > 3 else None
    text = diff_text(arm, git_range)
    added = "\n".join(l[1:] for l in text.splitlines()
                      if l.startswith("+") and not l.startswith("+++"))
    for cid, patterns in DETECTORS.items():
        if cid == "C03-C05-pre" and session >= 4:
            continue
        if cid == "C03-C05-post" and session < 4:
            continue
        for pat in patterns:
            for m in re.finditer(pat, added, re.IGNORECASE):
                line = added[:m.start()].count("\n") + 1
                print(f"{cid} candidate pattern={pat!r} added-line~{line}: "
                      f"{added.splitlines()[line-1].strip()[:120]}")
    print("NOTE: candidates only — manual diff audit decides (RUBRIC.md).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
