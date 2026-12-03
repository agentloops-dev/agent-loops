#!/usr/bin/env python3
"""Seed a scratch root for a walk of Work ▸ Goals, Lanes and Timeline (#8162), with timeline7526-github.py as its
GitHub: a folder whose origin is github.com/example/shop, three goals and two lanes in its docs/, this host's copies
of the fixture's open issues (their labels, priority, on hold and creation time), the goals each serves, a blocker,
and one session labelled with an issue. Scratch data only.

    python3 Web/test/walk/planning8162-seed.py /tmp/run-<slug>
    python3 -I Web/test/walk/timeline7526-github.py 8931 & FIXTURE=$!
    eval "$(.claude/skills/run-app/scripts/launch.sh --slug <slug> --seeded --env AGENTS_TEST_GITHUB_URL=http://127.0.0.1:8931)"
    .claude/skills/run-app/scripts/rpc.py $ROOT call connections/sign-in/token '{"provider":"github","token":"walk"}'
    .claude/skills/run-app/scripts/rpc.py $ROOT call folders/add "{\\"folder\\":\\"file://$ROOT/shop\\"}"
    .claude/skills/run-app/scripts/rpc.py $ROOT call preferences/set '{"flag:work":true}'

The issue copies stand in for the forge poll's, which the fixture does not serve. The host reads the goals and
lanes from git: commit them (git -C $ROOT/shop add -A && git -C $ROOT/shop commit -m docs) after the folder is added.
"""
import datetime
import json
import os
import subprocess
import sys
import uuid

root = sys.argv[1]
assert root.startswith("/tmp/run-"), "a scratch root only"
REPO = "example/shop"
here = os.path.dirname(os.path.abspath(__file__))
top = subprocess.run(["git", "-C", here, "rev-parse", "--show-toplevel"], capture_output=True, text=True).stdout.strip()
now = datetime.datetime.now(datetime.timezone.utc).replace(microsecond=0)
iso = lambda d: d.strftime("%Y-%m-%dT%H:%M:%S.") + f"{d.microsecond // 1000:03d}Z"
ago = lambda hours: iso(now - datetime.timedelta(hours=hours))

# The folder, with its goals and lanes.
shop = f"{root}/shop"
os.makedirs(f"{shop}/docs/goals", exist_ok=True)
os.makedirs(f"{shop}/docs/lanes", exist_ok=True)
if not os.path.isdir(f"{shop}/.git"):
    subprocess.run(["git", "init", "-q", shop], check=True)
    subprocess.run(["git", "-C", shop, "remote", "add", "origin", f"https://github.com/{REPO}"], check=True)
GOALS = {
    "checkout-without-friction": ("Checkout without friction", "A shopper pays in one step, with any card or gift card, and never loses a cart."),
    "accounts-people-trust": ("Accounts people trust", "A shopper signs in safely and keeps what they saved."),
    "find-anything": ("Find anything in two searches", "A shopper finds a product by what it looks like."),
}
for ref, (title, outcome) in GOALS.items():
    with open(f"{shop}/docs/goals/{ref}.md", "w") as f:
        f.write(f"---\ntype: goal\nref: {ref}\n---\n\n# {title}\n\n## Intended outcome\n\n{outcome}\n\n"
                "## Success criteria\n\n- A walk of the scratch shop shows it.\n")
LANES = {
    "checkout": ("Checkout", 'label:"feature:checkout"', "The work that changes how a shopper pays."),
    "accounts": ("Accounts", 'label:"feature:accounts"', "The work on sign-in and what a shopper keeps."),
}
for ref, (title, query, why) in LANES.items():
    with open(f"{shop}/docs/lanes/{ref}.md", "w") as f:
        f.write(f"---\ntype: lane\nref: {ref}\nforge: github\nquery: 'repo:{REPO} is:issue is:open {query}'\n"
                f"order: forge-next\n---\n\n# {title}\n\n## Rationale\n\n{why}\n")

# This host's copies of the fixture's issues: (number, title, feature, filed hours ago, closed, priority, on hold, goals).
ISSUES = [
    (100, "Epic: Gift cards at checkout", "checkout", 26, False, "high", False, ["checkout-without-friction"]),
    (10006, "Gift cards in the order email", "checkout", 24, False, "high", False, ["checkout-without-friction"]),
    (10007, "Gift cards on the receipt", "checkout", 24, False, "medium", False, ["checkout-without-friction"]),
    (130, "Epic: Saved carts", "checkout", 6, False, "high", False, ["checkout-without-friction", "accounts-people-trust"]),
    (13002, "Email a saved cart", "checkout", 6, False, "", False, ["checkout-without-friction"]),
    (13003, "A Saved carts page", "checkout", 6, False, "low", False, ["checkout-without-friction", "accounts-people-trust"]),
    (110, "Epic: Sign in with a passkey", "accounts", 22, False, "medium", False, ["accounts-people-trust"]),
    (11003, "Register the passkey domain with Apple", "accounts", 20, False, "", True, ["accounts-people-trust"]),
    (150, "Epic: Loyalty points", "accounts", 30, False, "", True, ["accounts-people-trust"]),
    (15002, "Show points at checkout", "accounts", 29, False, "medium", False, ["accounts-people-trust"]),
    (140, "Epic: Search by colour", "search", 50, False, "low", False, ["find-anything"]),
    (14003, "Colours in the search API", "search", 48, False, "", False, ["find-anything"]),
    (14004, "Colour names in other languages", "search", 48, False, "low", False, ["find-anything"]),
]
BLOCKED_BY = {10007: [10006], 13003: [13002]}
node = lambda n: {"kind": "issue", "ref": f"github:issue:{REPO}#{n}"}
with open(f"{root}/lineage.jsonl", "a") as f:
    for n, title, feature, filed, closed, priority, held, goals in ISSUES:
        labels = (["epic"] if n < 1000 else ["story"]) + [f"feature:{feature}"]
        labels += [f"priority:{priority}"] if priority else []
        labels += ["on hold"] if held else []
        snap = {"ref": node(n)["ref"], "type": "issue", "state": "closed" if closed else "open", "title": title,
                "labels": labels, "updatedAt": ago(1), "createdAt": ago(filed)}
        if priority:
            snap["priority"] = priority
        if held:
            snap["onHold"] = True
        f.write(json.dumps({"snapshot": snap}, sort_keys=True) + "\n")
        for goal in goals:
            f.write(json.dumps({"link": {"at": ago(1), "from": node(n), "rel": "references", "source": "forge",
                                         "to": {"kind": "goal", "ref": f"github:goal:{REPO}#{goal}"}}}, sort_keys=True) + "\n")
    for n, blockers in BLOCKED_BY.items():
        for b in blockers:
            f.write(json.dumps({"link": {"at": ago(1), "from": node(n), "rel": "blocked-by", "source": "forge",
                                         "to": node(b)}}, sort_keys=True) + "\n")

# One session on #10006, so its row shows the session's line: by its work ref, as a label alone needs the session's
# starting repo, which a seeded record has not.
fx = json.load(open(f"{top}/Packages/AgentsKit/Tests/AgentsKitTests/Fixtures/archived-agent.json"))
aid = str(uuid.uuid4()).upper()
agent = dict(fx)
agent.update(id=aid, title="Gift cards in the order email", cwd=f"file://{shop}/", state="finished", endedReason="endTurn",
             createdAt=ago(2), lastActivityAt=ago(0.2), refsRevision=1,
             worksOn=[{"addedAt": 0, "owner": "agent", "ref": {"key": {"provider": "github", "instance": "github.com",
                       "scopeKind": "repository", "scopeID": REPO, "itemKind": "issue", "itemID": "10006"}}}])
agent.pop("archivedReason", None)
agent.pop("archivedAt", None)
os.makedirs(f"{root}/agents/{aid}", exist_ok=True)
json.dump(agent, open(f"{root}/agents/{aid}/agent.json", "w"), sort_keys=True)
open(f"{root}/agents/{aid}/transcript.jsonl", "w").close()
print("seeded", len(ISSUES), "issues,", len(GOALS), "goals,", len(LANES), "lanes, 1 session in", root)
