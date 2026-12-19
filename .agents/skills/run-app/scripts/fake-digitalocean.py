#!/usr/bin/env python3
"""A fake DigitalOcean for walks of machine groups on a scratch app (#7972): the API v2 paths that
the digitalocean-api preset reads for autoscale pools (Go/internal/workspacecommands/
digitalocean_groups.go). Scratch data only, kept in memory: a walk makes no outside account.

- Any bearer token works. /v2/account says the scratch team.
- Three autoscale pools: ledger-staging (8 members, tag ledger-staging), ledger-test (5) and
  batch-dev (no members). Their droplets have scratch addresses from 192.0.2.0/24
  (TEST-NET-1, RFC 5737), so no install can reach them.
- Each pool's scaling history: two events.
- /v2/droplets with no tag (the preset's own machines, tag agents) lists none.
- /v2/snapshots lists none, so a tested image a walk puts in the store is gone at create (#9620).

Add a provider with the digitalocean-api preset, its option api set to http://127.0.0.1:<port>
and any DIGITALOCEAN_API_TOKEN. By hand:

    python3 .agents/skills/run-app/scripts/fake-digitalocean.py <port>

For a review at scale (#8120): FAKE_DO_SCALE=<pools>x<members> adds that many pools, load-01 …,
of that many members each, in pages of per_page as DigitalOcean gives them; FAKE_DO_CHURN=<n>
replaces n members of each of them at each member list, as a pool that scales does. GET /_calls
says how many times each path was read (the pool ID and page left out), and DELETE /_calls
starts the count again.
"""
import json
import os
import sys
import threading
from collections import Counter
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 8798
START = datetime.now(timezone.utc)


def stamp(minutes):
    return (START - timedelta(minutes=minutes)).strftime("%Y-%m-%dT%H:%M:%SZ")


def pool(pool_id, name, target, low, high):
    return {"id": pool_id, "name": name, "status": "active",
            "config": {"target_number_instances": target, "min_instances": low, "max_instances": high},
            "droplet_template": {"tags": [name]}}


POOLS = [pool("p-staging", "ledger-staging", 8, 4, 12), pool("p-test", "ledger-test", 5, 2, 8),
         pool("p-batch", "batch-dev", 0, 0, 4)]
SIZES = {"p-staging": 8, "p-test": 5, "p-batch": 0}
PREFIX = {"p-staging": "ledger-stg", "p-test": "ledger-tst", "p-batch": "batch-dev"}
BASE_ID = {"p-staging": 41000, "p-test": 42000, "p-batch": 43000}


SCALE = os.environ.get("FAKE_DO_SCALE", "")
CHURN = int(os.environ.get("FAKE_DO_CHURN", "0") or 0)
CALLS = Counter()
LOCK = threading.Lock()
# Each load pool's first member number: churn moves it on, so members leave and join.
FIRST = {}
if SCALE:
    count, size = (int(n) for n in SCALE.split("x"))
    for n in range(1, count + 1):
        pool_id = f"p-load-{n:02d}"
        POOLS.append(pool(pool_id, f"load-{n:02d}", size, size, size * 2))
        SIZES[pool_id], PREFIX[pool_id], BASE_ID[pool_id], FIRST[pool_id] = size, f"load-{n:02d}", 100000 * (n + 1), 1


def droplets(pool_id):
    if pool_id in FIRST:
        first = FIRST[pool_id]
        return [{"id": BASE_ID[pool_id] + n, "name": f"{PREFIX[pool_id]}-{n:04d}", "status": "active",
                 "networks": {"v4": [{"type": "public", "ip_address": f"192.0.2.{(n % 200) + 1}"}]}}
                for n in range(first, first + SIZES[pool_id])]
    rows = []
    for n in range(1, SIZES[pool_id] + 1):
        droplet_id = BASE_ID[pool_id] + n
        stopped = pool_id == "p-staging" and n == 7
        rows.append({"id": droplet_id, "name": f"{PREFIX[pool_id]}-{n:02d}", "status": "off" if stopped else "active",
                     "networks": {"v4": [{"type": "public", "ip_address": f"192.0.2.{(droplet_id % 200) + 1}"}]}})
    return rows


def history(pool_id):
    size = SIZES[pool_id]
    return [
        {"history_event_id": pool_id + "-2", "created_at": stamp(35), "current_instance_count": max(size - 2, 0),
         "desired_instance_count": size, "reason": "Increased to meet load", "status": "success"},
        {"history_event_id": pool_id + "-1", "created_at": stamp(68), "current_instance_count": max(size - 4, 0),
         "desired_instance_count": max(size - 2, 0), "reason": "Increased to meet load", "status": "success"},
    ]


def page(key, rows, query=None):
    """One page of rows, as DigitalOcean pages them: per_page (at most 200) and page."""
    query = query or {}
    per = min(int((query.get("per_page") or ["20"])[0]), 200)
    number = int((query.get("page") or ["1"])[0])
    links = {}
    if number * per < len(rows):
        links = {"pages": {"next": f"http://127.0.0.1:{PORT}/?page={number + 1}&per_page={per}"}}
    return {key: rows[(number - 1) * per:number * per], "links": links, "meta": {"total": len(rows)}}


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def send(self, body, status=200):
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_DELETE(self):
        if self.path == "/_calls":
            with LOCK:
                CALLS.clear()
            return self.send({})
        return self.send({"id": "not_found", "message": "Not in the fake."}, 404)

    def do_GET(self):
        url = urlparse(self.path)
        query = parse_qs(url.query)
        parts = [p for p in url.path.split("/") if p]
        if url.path == "/_calls":
            with LOCK:
                return self.send(dict(CALLS))
        counted = "/".join("{id}" if p.startswith("p-") else p for p in parts)
        if url.path == "/v2/droplets":
            counted += "?tag_name=" + (query.get("tag_name") or [""])[0]
        with LOCK:
            CALLS["/" + counted] += 1
        if url.path == "/v2/account":
            return self.send({"account": {"email": "walk@example.com", "uuid": "walk", "status": "active",
                                          "team": {"name": "Scratch team", "uuid": "team"}}})
        if url.path == "/v2/droplets/autoscale":
            return self.send(page("autoscale_pools", POOLS, query))
        if len(parts) >= 4 and parts[:3] == ["v2", "droplets", "autoscale"]:
            found = next((p for p in POOLS if p["id"] == parts[3]), None)
            if not found:
                return self.send({"id": "not_found", "message": "The pool was not found."}, 404)
            if len(parts) == 4:
                return self.send({"autoscale_pool": found})
            if parts[4] == "members":
                with LOCK:
                    if CHURN and found["id"] in FIRST and (query.get("page") or ["1"])[0] == "1":
                        FIRST[found["id"]] += CHURN
                    members = [{"droplet_id": d["id"], "status": d["status"]} for d in droplets(found["id"])]
                return self.send(page("droplets", members, query))
            if parts[4] == "history":
                return self.send(page("history", history(found["id"])))
        if url.path == "/v2/droplets":
            tag = (query.get("tag_name") or [""])[0]
            with LOCK:
                rows = [d for p in POOLS if tag in ("", p["name"]) for d in droplets(p["id"])] if tag != "agents" else []
            return self.send(page("droplets", rows, query))
        if url.path in ("/v2/sizes", "/v2/regions", "/v2/images", "/v2/ssh_keys", "/v2/snapshots"):
            key = parts[-1]
            return self.send(page(key, []))
        return self.send({"id": "not_found", "message": "Not in the fake."}, 404)


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
