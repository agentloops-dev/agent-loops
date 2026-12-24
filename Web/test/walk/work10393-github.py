#!/usr/bin/env python3
"""A fixture GitHub for Work's one row (#10393): forge8278-github.py's example/shop (issues with
priorities, sizes and On hold; pull requests in every state, with checks and reviews), with sizes
on the open issues and three releases (v1.25.0 the latest, v1.24.0, and a draft v1.26.0). Scratch
data only. Run it as forge8278:

    python3 -I Web/test/walk/work10393-github.py <port>
"""
import importlib.util
import io
import json
import os
import re
import sys
from http.server import ThreadingHTTPServer

spec = importlib.util.spec_from_file_location("forge8278", os.path.join(os.path.dirname(os.path.abspath(__file__)), "forge8278-github.py"))
fix8278 = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fix8278)
base = fix8278.base

base.LABELS.update({"size:S": "c2e0c6", "size:M": "c2e0c6", "size:L": "c2e0c6", "size:XS": "c2e0c6"})
# No epics since #10151: the issues forge8278 made epics are stories here.
for n in list(base.ITEMS):
    base.ITEMS[n]["labels"] = [l for l in base.ITEMS[n].get("labels", []) if l != "epic"]
for n, size in {12: "size:M", 13: "size:S", 15: "size:L", 16: "size:S", 17: "size:XS", 30: "size:S",
                40: "size:M", 41: "size:L", 42: "size:S", 43: "size:XS", 44: "size:M", 45: "size:S"}.items():
    if n in base.ITEMS:
        base.ITEMS[n]["labels"].append(size)

RELEASES = [
    {"tag_name": "v1.26.0", "name": "v1.26.0", "draft": True, "prerelease": False, "days": 0},
    {"tag_name": "v1.25.0", "name": "v1.25.0 Faster checkout", "draft": False, "prerelease": False, "days": 2},
    {"tag_name": "v1.24.0", "name": "v1.24.0 Search", "draft": False, "prerelease": False, "days": 9},
]


def release_json(r):
    import datetime
    at = (datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=r["days"])).strftime("%Y-%m-%dT%H:%M:%SZ")
    return {"tag_name": r["tag_name"], "name": r["name"], "body": "", "draft": r["draft"], "prerelease": r["prerelease"],
            "created_at": at, "published_at": None if r["draft"] else at, "author": {"login": "sam", "avatar_url": ""},
            "assets": [], "html_url": f"https://github.com/{base.REPO}/releases/tag/{r['tag_name']}"}


def page(ns):
    ns = sorted(ns, key=lambda k: base.ITEMS[k]["at"])
    return {"totalCount": len(ns), "pageInfo": {"hasNextPage": False, "endCursor": None},
            "edges": [{"cursor": f"c{k}", "node": base.node(k)} for k in ns]}


class Handler(fix8278.Handler):
    def do_POST(self):
        # The lists as the host reads them now: repository { l: issues(… states: [OPEN]) } and
        # pullRequests(…), with labels: [...] when a filter is set.
        raw = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        q = json.loads(raw or b"{}").get("query", "")
        if os.environ.get("WALK_LOG"):
            print("Q", q[:400].replace("\n", " "), file=sys.stderr, flush=True)
        lists = re.findall(r"(\w+): (issues|pullRequests)\(first: \d+([^)]*)\)", q)
        searches = re.findall(r"(\w+): search\(query: \$(\w+)", q)
        if self.path.split("?")[0] == "/api/graphql" and (lists or searches) and "blockedBy" not in q:
            v = json.loads(raw or b"{}").get("variables", {})
            repo, top = {}, {}
            for alias, kind, args in lists:
                states = re.findall(r"states: \[([A-Z, ]+)\]", args)
                want_states = [x.strip() for x in states[0].split(",")] if states else None
                lm = re.search(r"labels: \[([^\]]*)\]", args)
                labels = re.findall(r'"([^"]+)"', lm.group(1).replace('\\"', '"')) if lm else []
                pr = kind == "pullRequests"
                ns = [k for k, i in base.ITEMS.items() if bool(i.get("pr")) == pr
                      and (want_states is None or i["state"] in want_states) and all(l in i["labels"] for l in labels)]
                repo[alias] = page(ns)
            for alias, var in searches:
                words = v.get(var, "")
                no = re.findall(r'-label:"?([^"\s]+(?: [^"\s]+)?)"?', words)
                ns = [k for k in base.ITEMS if base.wanted(k, re.sub(r'-label:"[^"]*"|-label:\S+', "", words))
                      and not any(l in base.ITEMS[k]["labels"] for l in no)]
                top[alias] = {"issueCount": len(ns), **page(ns)}
                del top[alias]["totalCount"]
            data = dict(top)
            if lists:
                data["repository"] = repo
            return self.answer(200, {"data": data})
        self.rfile = io.BytesIO(raw)
        return super().do_POST()

    def answer(self, code, body):
        if os.environ.get("WALK_LOG") or code == 404:
            print(code, self.command, self.path, file=sys.stderr, flush=True)
        return super().answer(code, body)

    def do_GET(self):
        if self.path.split("?")[0] == f"/api/repos/{base.REPO}/releases":
            return self.answer(200, [release_json(r) for r in RELEASES])
        if self.path.split("?")[0] == f"/api/repos/{base.REPO}/actions/runs":
            return self.answer(200, {"total_count": 0, "workflow_runs": []})
        return super().do_GET()


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
