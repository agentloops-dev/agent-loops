#!/usr/bin/env python3
"""A fixture GitHub for Work ▸ Next's Fix column (#8278): forge5691-github.py's example/shop with an epic
for each reason a row waits for. #40 Team billing (over budget, with the walk's seeded cost ledger),
#41 Search v2 (blocked by the epic #10), #42 Themes (on hold), #43 Calendar import, #44 Offline sync,
#45 Reports, #46 Dark mode, #47 Notifications and #48 Import, whose reasons come from the walk's seeded
autopilot-status.json. It answers the aliased blockedBy read forge/next makes for epics, and takes a
label off an issue (Take off hold). Scratch data only. Run it as forge5691:

    python3 -I Web/test/walk/forge8278-github.py <port>
"""
import importlib.util
import io
import json
import os
import re
import sys
from http.server import ThreadingHTTPServer
from urllib.parse import unquote

spec = importlib.util.spec_from_file_location("forge5691", os.path.join(os.path.dirname(os.path.abspath(__file__)), "forge5691-github.py"))
next5691 = importlib.util.module_from_spec(spec)
spec.loader.exec_module(next5691)
base = next5691.base

EPICS = {
    40: ("Team billing", "priority:high"),
    41: ("Search v2", "priority:medium"),
    42: ("Themes", None),
    43: ("Calendar import", "priority:high"),
    44: ("Offline sync", "priority:high"),
    45: ("Reports", "priority:medium"),
    46: ("Dark mode", None),
    47: ("Notifications", "priority:medium"),
    48: ("Import from CSV", "priority:medium"),
}
for n, (title, priority) in EPICS.items():
    labels = ["epic"] + ([priority] if priority else [])
    base.ITEMS[n] = {"title": title, "state": "OPEN", "labels": labels, "author": "kai", "at": (60 - n) * 60}
base.ITEMS[42]["labels"].append("on hold")
# An epic's own blocker (#8263): Search v2 waits for Checkout.
BLOCKED = {41: [10]}


class Handler(base.Handler):
    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        b = json.loads(raw or b"{}")
        q = b.get("query", "")
        if self.path.split("?")[0] == "/api/graphql" and "blockedBy(first: 50)" in q and ": issue(number:" in q:
            repo = {}
            for alias, n in re.findall(r"(i\d+): issue\(number: (\d+)\)", q):
                n = int(n)
                repo[alias] = None if n not in base.ITEMS else {"blockedBy": {"nodes": [
                    {"number": k, "state": base.ITEMS[k]["state"], "repository": {"nameWithOwner": base.REPO}} for k in BLOCKED.get(n, [])]}}
            return self.answer(200, {"data": {"repository": repo}})
        # The open issues with a label, as forge/next lists epics: repository { l: issues(labels: [...]) }.
        m = re.search(r"(\w+): issues\(first: \d+[^)]*labels: \[([^\]]*)\]", q)
        if self.path.split("?")[0] == "/api/graphql" and m:
            want = re.findall(r'"([^"]+)"', m.group(2).replace('\\"', '"'))
            ns = [k for k, i in base.ITEMS.items() if not i.get("pr") and i["state"] == "OPEN" and all(l in i["labels"] for l in want)]
            ns.sort(key=lambda k: base.ITEMS[k]["at"])
            edges = [{"cursor": f"c{k}", "node": base.node(k)} for k in ns]
            return self.answer(200, {"data": {"repository": {m.group(1): {"totalCount": len(ns), "pageInfo": {"hasNextPage": False, "endCursor": None}, "edges": edges}}}})
        # Give the base handler the body it would have read.
        self.rfile = io.BytesIO(raw)
        return super().do_POST()

    def do_DELETE(self):
        m = re.fullmatch(rf"/api/repos/{base.REPO}/issues/(\d+)/labels/(.+)", self.path.split("?")[0])
        if m and int(m.group(1)) in base.ITEMS:
            n, name = int(m.group(1)), unquote(m.group(2))
            base.ITEMS[n]["labels"] = [l for l in base.ITEMS[n]["labels"] if l != name]
            return self.answer(200, [{"name": l, "color": base.LABELS.get(l, "ededed")} for l in base.ITEMS[n]["labels"]])
        self.answer(404, {"message": "Not Found"})


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
