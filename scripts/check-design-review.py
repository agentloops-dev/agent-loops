#!/usr/bin/env python3
"""Require Alex's approval of a pull request's design changes (#8626)."""

import json
import os
import subprocess
from pathlib import Path

PATH_LIST = "design/review-paths.txt"
IGNORE = "design-token-ignore"


def git(*args):
    return subprocess.check_output(["git", *args])


def review_paths(base, head):
    # Keep paths from the base when a PR removes them from the list.
    paths = {PATH_LIST}
    for commit in (base, head):
        if git("ls-tree", commit, "--", PATH_LIST):
            lines = git("show", f"{commit}:{PATH_LIST}").decode().splitlines()
            paths.update(line for line in lines if line and not line.startswith("#"))
    return sorted(paths)


def changed_paths(before, after, paths):
    diff = ("diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color")
    changes = set(git(*diff, "--name-only", "-z", before, after, "--", *paths).split(b"\0"))
    changes.discard(b"")
    candidates = git(*diff, "--name-only", "-z", "-G", IGNORE, before, after, "--").split(b"\0")
    for path in filter(None, candidates):
        if path in changes:
            continue
        patch = git("--literal-pathspecs", *diff, "-U0", before, after, "--", os.fsdecode(path))
        # Match an added patch line, but exclude the +++ file header.
        hunks = patch.split(b"\n@@ ")
        if any(line.startswith(b"+") and IGNORE.encode() in line
               for hunk in hunks[1:] for line in hunk.split(b"\n")):
            changes.add(path)
    return changes


def approved_commit(reviews):
    # The API returns reviews in order. A comment leaves the reviewer decision in effect.
    for review in reversed(reviews):
        if (review.get("user") or {}).get("login") != "alexec":
            continue
        if review["state"] in ("APPROVED", "CHANGES_REQUESTED", "DISMISSED"):
            return review["commit_id"] if review["state"] == "APPROVED" else None
    return None


def approval_is_current(approved, base, head, paths):
    # Walk the PR's first parents. This rejects approval of a replaced history and
    # catches design edits made after the review even if a later commit reverts them.
    if not approved:
        return False
    if approved == head:
        return True
    commits = git("rev-list", "--first-parent", f"{base}..{head}").decode().splitlines()
    if approved not in commits:
        return False
    newer = commits[:commits.index(approved)]
    return not any(changed_paths(parent, commit, paths)
                   for commit, parent in zip(newer, commits[1:]))


def main():
    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())
    pr = event["pull_request"]
    head = pr["head"]["sha"]
    base = git("merge-base", pr["base"]["sha"], head).decode().strip()
    paths = review_paths(base, head)
    changed = changed_paths(base, head, paths)
    if not changed:
        print("No design system changes.")
        return 0

    pages = json.loads(subprocess.check_output([
        "gh", "api", "--paginate", "--slurp",
        f"repos/{os.environ['GITHUB_REPOSITORY']}/pulls/{pr['number']}/reviews?per_page=100",
    ]))
    approved = approved_commit([review for page in pages for review in page])
    if approval_is_current(approved, base, head, paths):
        print("Alex approved the current design changes.")
        return 0

    names = ", ".join(repr(os.fsdecode(path)) for path in sorted(changed))
    print(f"::error::This PR waits for Alex to approve the design system changes in {names}.")
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
