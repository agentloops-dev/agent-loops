#!/usr/bin/env python3
"""Seed a scratch root with a full Sessions list, for the sidebar's measures (#9849, #9850).

    scripts/seed-sidebar.py ROOT FOLDER [--count 500] [--leads 20] [--needs-you 20]

Writes COUNT live sessions in FOLDER with scripts/seed-archived.swift (small transcripts),
then makes the list look like a real one: varied titles of realistic length, LEADS leads
with the other sessions spread under them as a tree (a lead's children indent), NEEDS-YOU
sessions that ask to be archived (the yellow Needs you rows), one in ten unread, and one in
twenty-five stopped with an error. The same seed (random.seed 9849) gives the same list
every run, so the before (#9849) and after (#9850) measures draw the same rows.

Run it before run-app's launch.sh, on a root of its own. It prints the lead titles and one
needs-you title, for the walk to find.
"""
import argparse
import json
import os
import random
import subprocess
import sys
from datetime import datetime, timedelta, timezone

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

VERBS = ["Fix", "Add", "Measure", "Move", "Remove", "Rename", "Speed up", "Test", "Document", "Port",
         "Settle", "Split", "Quarantine", "Review", "Show", "Hide", "Keep", "Bound", "Retry", "Wire"]
THINGS = ["the sidebar rows", "the prompt bar", "agentsd's start-up", "the web page's first list",
          "the Remote's pairing", "machine set-up", "the control plane's backup", "the scroll position",
          "flaky TestSessionRefs", "the design tokens", "the Work list", "the Settings rail",
          "the archive sweep", "the transcript loader", "the ci lease", "Dependabot alerts",
          "the forge search", "the help tags", "voice mode", "the iPad split view", "the lock card",
          "the connector list", "commit trailers", "the gallery snapshots", "the fold chevron"]
TAILS = ["", "", "", " on the Mac", " on the web", " on the Remote", " (#{n})", " when offline",
         " after a restart", " for 1,000 machines", " in dark mode", " without a lease"]


def title(rng, n):
    return f"{rng.choice(VERBS)} {rng.choice(THINGS)}{rng.choice(TAILS).format(n=rng.randint(1000, 9999))}"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("root")
    parser.add_argument("folder")
    parser.add_argument("--count", type=int, default=500)
    parser.add_argument("--leads", type=int, default=20)
    parser.add_argument("--needs-you", type=int, default=20)
    args = parser.parse_args()
    root = os.path.abspath(args.root)
    if not root.startswith("/tmp/") and not root.startswith("/private/tmp/"):
        sys.exit("seed-sidebar: seeds a scratch root under /tmp only")
    os.makedirs(args.folder, exist_ok=True)
    ids = subprocess.run(["swift", os.path.join(REPO, "scripts/seed-archived.swift"), "--root", root, "--live",
                          "--count", str(args.count), "--folder", args.folder, "--transcript-bytes", "4000"],
                         check=True, capture_output=True, text=True).stdout.split()
    rng = random.Random(9849)
    now = datetime.now(timezone.utc)
    stamp = lambda t: t.isoformat(timespec="milliseconds").replace("+00:00", "Z")
    leads = ids[:args.leads]
    needs = set(rng.sample(ids[args.leads:], args.needs_you))
    shown = {}
    for index, agent in enumerate(ids):
        path = os.path.join(root, "agents", agent, "agent.json")
        with open(path) as f:
            record = json.load(f)
        name = ("Lead: " if agent in leads else "") + title(rng, index)
        record["title"] = name
        # Newest first, a minute apart, so the order is the same every run.
        record["lastActivityAt"] = stamp(now - timedelta(minutes=index))
        if agent not in leads and rng.random() < 0.8:
            record["parent"] = {"id": rng.choice(leads), "setAt": stamp(now), "setBy": "person"}
        if agent in needs:
            record["archiveRequest"] = {"requested": {"at": stamp(now - timedelta(minutes=index)),
                                                      "reason": "The work is merged."}}
            shown.setdefault("needs-you", name)
        elif rng.random() < 0.1:
            record["isUnread"] = True
        elif rng.random() < 0.04:
            record["state"] = "stopped"
            record["endedReason"] = "processDied"
            record["endedMessage"] = "The runtime stopped: exit status 1."
        if agent in leads:
            shown.setdefault("lead", name)
        with open(path, "w") as f:
            json.dump(record, f, indent=2, sort_keys=True)
    print(json.dumps({"count": len(ids), "leads": len(leads), "needsYou": len(needs), **shown}))


if __name__ == "__main__":
    main()
