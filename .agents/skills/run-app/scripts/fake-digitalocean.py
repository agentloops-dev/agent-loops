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

Add a provider with the digitalocean-api preset, its option api set to http://127.0.0.1:<port>
and any DIGITALOCEAN_API_TOKEN. By hand:

    python3 .agents/skills/run-app/scripts/fake-digitalocean.py <port>
"""
import json
import sys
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


def droplets(pool_id):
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


def page(key, rows):
    return {key: rows, "links": {}, "meta": {"total": len(rows)}}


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

    def do_GET(self):
        url = urlparse(self.path)
        query = parse_qs(url.query)
        parts = [p for p in url.path.split("/") if p]
        if url.path == "/v2/account":
            return self.send({"account": {"email": "walk@example.com", "uuid": "walk", "status": "active",
                                          "team": {"name": "Scratch team", "uuid": "team"}}})
        if url.path == "/v2/droplets/autoscale":
            return self.send(page("autoscale_pools", POOLS))
        if len(parts) >= 4 and parts[:3] == ["v2", "droplets", "autoscale"]:
            found = next((p for p in POOLS if p["id"] == parts[3]), None)
            if not found:
                return self.send({"id": "not_found", "message": "The pool was not found."}, 404)
            if len(parts) == 4:
                return self.send({"autoscale_pool": found})
            if parts[4] == "members":
                members = [{"droplet_id": d["id"], "status": d["status"]} for d in droplets(found["id"])]
                return self.send(page("droplets", members))
            if parts[4] == "history":
                return self.send(page("history", history(found["id"])))
        if url.path == "/v2/droplets":
            tag = (query.get("tag_name") or [""])[0]
            rows = [d for p in POOLS if tag in ("", p["name"]) for d in droplets(p["id"])] if tag != "agents" else []
            return self.send(page("droplets", rows))
        if url.path in ("/v2/sizes", "/v2/regions", "/v2/images", "/v2/ssh_keys"):
            key = parts[-1]
            return self.send(page(key, []))
        return self.send({"id": "not_found", "message": "Not in the fake."}, 404)


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
