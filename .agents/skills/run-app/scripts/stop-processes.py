"""Stop processes with an exact scratch root or walk name."""

import os
import re
import signal
import subprocess
import sys
import time
from pathlib import Path


def processes(pids=None):
    command = ["/bin/ps", "-ww", "-o", "pid=,ppid=,stat=,lstart=,command="]
    command += ["-p", ",".join(map(str, pids))] if pids else ["-x", "-U", str(os.getuid())]
    result = subprocess.run(command, text=True, stdout=subprocess.PIPE, check=not pids)
    rows = {}
    for line in result.stdout.splitlines():
        pid, parent, status, day, month, date, clock, year, args = line.split(None, 8)
        if not status.startswith("Z"):
            rows[int(pid)] = (int(parent), (day, month, date, clock, year), args)
    return rows


def has_root(pid, root):
    # Read only the environment of a named scratch helper candidate. Never print it.
    result = subprocess.run(["/bin/ps", "eww", "-p", str(pid), "-o", "command="],
                            text=True, stdout=subprocess.PIPE)
    return f"AGENTS_ROOT={root}" in result.stdout.split()


def owned(rows, root):
    path = re.escape(str(root))
    walk = re.escape(root.name)
    control = re.compile(rf"^/[^\n]*/agents-control serve --home {path}/control(?: |$)")
    window = re.compile(rf"^/[^\n]*/(?:Dragon Rider|Agent Loops|Agents)\.app/Contents/MacOS/"
                        rf"Agents(?: Host)? --walk {walk}(?: |$)")
    walk_script = re.compile(rf"^[^ ]*Python(?:3)? [^\n]*/walk\.py {path}(?: |$)", re.I)
    helper = re.compile(r"^/.*?/(?:agentsd|agents-watch)(?: |$)|"
                        r"^[^ ]*Python(?:3)? [^\n]*/fake-(?:azure-devops|bitbucket|forgejo)\.py ", re.I)
    selected = set()
    for pid, (_, _, args) in rows.items():
        if (control.match(args) or window.match(args) or walk_script.match(args)
                or (helper.match(args) and has_root(pid, root))):
            selected.add(pid)
    while True:
        children = {pid for pid, (parent, _, _) in rows.items() if parent in selected}
        if children <= selected:
            return selected
        selected.update(children)


def stop(root):
    rows = processes()
    selected = owned(rows, root)
    # A caller in the scratch environment may be running this script.
    pid = os.getpid()
    while pid in rows:
        selected.discard(pid)
        pid = rows[pid][0]
    for sig in (signal.SIGTERM, signal.SIGKILL):
        deadline = time.monotonic() + 3
        while selected:
            current = processes(selected)
            selected = {pid for pid in selected
                        if pid in current and current[pid][1:] == rows[pid][1:]}
            if not selected or time.monotonic() >= deadline:
                break
            for pid in sorted(selected):
                try:
                    os.kill(pid, sig)
                except ProcessLookupError:
                    pass
            time.sleep(0.1)
    if selected or owned(processes(), root):
        sys.exit(f"Scratch processes still running for {root}")


if __name__ == "__main__":
    stop(Path(sys.argv[1]))
