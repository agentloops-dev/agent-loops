"""Hash the repository files that Go's test cache cannot track."""

import hashlib
import json
from pathlib import Path


def main():
    workspace = Path(__file__).resolve().parents[2]
    project = json.loads((workspace / "Go/project.json").read_text(encoding="utf-8"))
    files = set()
    for pattern in project["namedInputs"]["go-test-reads"]:
        prefix = "{workspaceRoot}/"
        if not pattern.startswith(prefix) or any(char in pattern[len(prefix):] for char in "{}"):
            raise ValueError(f"Expected a workspace-relative glob: {pattern}")
        files.update(path for path in workspace.glob(pattern[len(prefix):]) if path.is_file())

    digest = hashlib.sha256()
    for path in sorted(files):
        relative_path = path.relative_to(workspace).as_posix()
        digest.update(relative_path.encode("utf-8", errors="surrogateescape") + b"\0")
        digest.update(hashlib.sha256(path.read_bytes()).digest())
    print(digest.hexdigest())


if __name__ == "__main__":
    main()
