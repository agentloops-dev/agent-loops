#!/usr/bin/env python3
"""AGENTS.md stays small (it is read into every agent's context).

The hard limit is 32 KB; the aim is 16 KB. This fails above 20 KB, so a rule that
needs room is added by cutting or moving detail to docs/ or a skill, not by growing
the file. `--selftest` checks the check.
"""
import pathlib
import sys

LIMIT = 20_000
root = pathlib.Path(__file__).resolve().parent.parent


def check(size, limit=LIMIT):
    if size > limit:
        return (f"AGENTS.md is {size} bytes, over {limit}. Aim for 16 KB: move detail to "
                "docs/ or a skill, and drop rationale and examples.")
    return None


if "--selftest" in sys.argv:
    assert check(LIMIT) is None
    assert check(LIMIT + 1) is not None
    sys.exit(0)

msg = check((root / "AGENTS.md").stat().st_size)
if msg:
    print(msg, file=sys.stderr)
    sys.exit(1)
