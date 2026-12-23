#!/usr/bin/env python3
"""Scratch seed for #10264: 60 folders in 20 projects, 5000 live sessions, 200 pinned (via pins file later)."""
import json, os, random, subprocess, sys, uuid
from datetime import datetime, timedelta, timezone
root = sys.argv[1]; repo = sys.argv[2]
rng = random.Random(10264)
folders = []
for p in range(20):
    for k in range(3):
        d = f"{root}/f/p{p:02d}-{k}"
        os.makedirs(f"{d}/.agents", exist_ok=True)
        subprocess.run(["git", "init", "-q", d], check=True)
        json.dump({"project": f"proj{p:02d}"}, open(f"{d}/.agents/folder.json", "w"))
        folders.append(d)
ids = subprocess.run(["swift", f"{repo}/scripts/seed-archived.swift", "--root", root, "--live", "--count", sys.argv[3],
                      "--folder", folders[0], "--transcript-bytes", "3000"], check=True, capture_output=True, text=True).stdout.split()
now = datetime.now(timezone.utc)
stamp = lambda t: t.isoformat(timespec="milliseconds").replace("+00:00", "Z")
for i, a in enumerate(ids):
    path = f"{root}/agents/{a}/agent.json"
    r = json.load(open(path))
    f = folders[i % 60]
    r["cwd"] = "file://" + f + "/"
    r["title"] = f"Session {i:04d} in {os.path.basename(f)}"
    r["createdAt"] = stamp(now - timedelta(minutes=i))
    r["lastActivityAt"] = stamp(now - timedelta(minutes=i))
    json.dump(r, open(path, "w"))
print(json.dumps({"folders": folders, "ids": ids[:5]}))
json.dump({"folders": folders, "ids": ids}, open(f"{root}/seed.json", "w"))
