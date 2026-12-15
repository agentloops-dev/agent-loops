"""Keep a scratch launch within the lifetime of its checkout and session."""

import json
import os
import subprocess
import sys
import time
from pathlib import Path


def identity(path):
    try:
        entry = path.stat()
        return entry.st_dev, entry.st_ino
    except FileNotFoundError:
        return None


def session_ended(record):
    if not record:
        return False
    try:
        with open(record, encoding="utf-8") as source:
            return json.load(source)["state"] == "archived"
    except FileNotFoundError:
        return True
    except (OSError, ValueError, KeyError) as error:
        print(f"Could not read session state: {error}", file=sys.stderr, flush=True)
        return False


def monitor(root, checkout, record, launcher):
    original_root = identity(root)
    original_checkout = identity(checkout)
    if original_root is None:
        return
    while identity(root) == original_root and not (root / "lifecycle/stopped").exists():
        try:
            os.kill(launcher, 0)
        except ProcessLookupError:
            if (original_checkout is None or identity(checkout) != original_checkout
                    or session_ended(record)):
                subprocess.run(["/bin/bash", str(root / "lifecycle/stop.sh"), str(root)],
                               check=True)
                return
        time.sleep(2)


if __name__ == "__main__":
    root, checkout, record, launcher = sys.argv[1:]
    monitor(Path(root), Path(checkout), record, int(launcher))
