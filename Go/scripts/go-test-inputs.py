"""Key each Go test package on the repository files outside Go/ that it reads (#8001, #10703).

Go's test cache keeps a pass while the files a test opened inside the module have the same
size and mtime, but it ignores files outside the module (Go/). So go-test.sh puts a hash of
those files into GODEBUG, which Go puts into the key of each test result. One hash for every
package made every package miss when any one of the files changed (0 of 321 cached on CI,
#10703). Now each package gets only the hash of the globs that it reads, from
`metadata.goTestReaders` in Go/project.json: a glob of `namedInputs.go-test-reads` to the
package folders (relative to Go/) whose tests read it. A package that reads no outside file
gets no hash.

  python3 Go/scripts/go-test-inputs.py keys    # "<import path> <hash>" for each reader package
  python3 Go/scripts/go-test-inputs.py check   # fail when a Go file names an outside path that
                                               # its package's globs do not cover

The check reads each .go file for paths that leave Go/: a string such as "../../../deploy/x"
(from the file's folder), or filepath.Join("..", "..", "..", "a", "b") with literal parts.
A path that names a file, a folder or a glob must have all of its files in the package's
globs. A path that names only the repository's root (the parts after it are variables) needs
the package to have at least one glob: say in the map what it reads. A path that does not
exist is not a read (a test's escape string such as "../../../etc"). It also fails on a glob
with no reader, a reader folder with no Go files, and a map that does not name the same globs
as go-test-reads.
"""

import hashlib
import json
import re
import sys
from pathlib import Path

WORKSPACE = Path(__file__).resolve().parents[2]
MODULE = WORKSPACE / "Go"
PREFIX = "{workspaceRoot}/"

# "../../x" in a string, and filepath.Join("..", "..", "x", …) with literal parts.
UP_LITERAL = re.compile(r'"((?:\.\./)+[^"\s]*)"')
UP_JOIN = re.compile(r'filepath\.Join\(\s*((?:"\.\."\s*,\s*)*"\.\.")((?:\s*,\s*"[^"]*")*)')


def load():
    project = json.loads((MODULE / "project.json").read_text(encoding="utf-8"))
    globs = project["namedInputs"]["go-test-reads"]
    readers = project.get("metadata", {}).get("goTestReaders", {})
    return globs, readers


def glob_files(pattern):
    if not pattern.startswith(PREFIX) or any(char in pattern[len(PREFIX):] for char in "{}"):
        raise ValueError(f"Expected a workspace-relative glob: {pattern}")
    return {path for path in WORKSPACE.glob(pattern[len(PREFIX):]) if path.is_file()}


def digest(patterns):
    files = set()
    for pattern in patterns:
        files |= glob_files(pattern)
    h = hashlib.sha256()
    for pattern in sorted(patterns):
        h.update(pattern.encode("utf-8") + b"\0")
    for path in sorted(files):
        relative_path = path.relative_to(WORKSPACE).as_posix()
        h.update(relative_path.encode("utf-8", errors="surrogateescape") + b"\0")
        h.update(hashlib.sha256(path.read_bytes()).digest())
    return h.hexdigest()


def package_globs(readers):
    """Each reader folder (relative to Go/) with its globs."""
    by_package = {}
    for pattern, folders in readers.items():
        for folder in folders:
            by_package.setdefault(folder, set()).add(pattern)
    return by_package


def module_path():
    for line in (MODULE / "go.mod").read_text(encoding="utf-8").splitlines():
        if line.startswith("module "):
            return line.split()[1]
    raise ValueError("Go/go.mod has no module line")


def keys():
    _, readers = load()
    module = module_path()
    for folder, patterns in sorted(package_globs(readers).items()):
        path = module if folder == "." else f"{module}/{folder}"
        print(path, digest(patterns))


def outside_paths(path):
    """The paths outside Go/ that a .go file names: (resolved path, the text that names it)."""
    text = path.read_text(encoding="utf-8", errors="replace")
    found = []
    for match in UP_LITERAL.finditer(text):
        found.append((path.parent / match.group(1), match.group(0)))
    for match in UP_JOIN.finditer(text):
        ups = match.group(1).count('".."')
        rest = re.findall(r'"([^"]*)"', match.group(2))
        found.append((path.parent.joinpath(*([".."] * ups), *rest), match.group(0)))
    out = []
    for target, said in found:
        resolved = Path(_normalise(target))
        if resolved == MODULE or MODULE in resolved.parents:
            continue
        out.append((resolved, said))
    return out


def _normalise(path):
    # Without resolving symlinks: the folder's own layout decides, as for Go's relative opens.
    parts = []
    for part in path.parts:
        if part == "..":
            if len(parts) > 1:
                parts.pop()
        elif part != ".":
            parts.append(part)
    return Path(*parts)


def named_files(target):
    """The files a path names, or None when it names nothing that exists."""
    relative = target.relative_to(WORKSPACE).as_posix()
    if any(char in relative for char in "*?["):
        files = {p for p in WORKSPACE.glob(relative) if p.is_file()}
        return files or None
    if target.is_file():
        return {target}
    if target.is_dir():
        return {p for p in target.rglob("*") if p.is_file()}
    return None


def check():
    globs, readers = load()
    problems = []
    if sorted(readers) != sorted(globs):
        problems.append(
            "metadata.goTestReaders in Go/project.json must name the same globs as "
            f"namedInputs.go-test-reads; only in go-test-reads: {sorted(set(globs) - set(readers))}, "
            f"only in goTestReaders: {sorted(set(readers) - set(globs))}"
        )
    files_of = {}
    for pattern in readers:
        files_of[pattern] = glob_files(pattern)
        if not files_of[pattern]:
            problems.append(f"{pattern} matches no file: remove it from go-test-reads and goTestReaders")
        if not readers[pattern]:
            problems.append(f"{pattern} has no reader package: remove it, or name the packages that read it")
    by_package = package_globs(readers)
    for folder in by_package:
        if not list((MODULE / folder).glob("*.go")):
            problems.append(f"goTestReaders names {folder}, which has no Go files in Go/{folder}")

    for path in sorted(MODULE.rglob("*.go")):
        relative = path.relative_to(MODULE)
        if relative.parts[0] in ("out", "vendor") or "testdata" in relative.parts:
            continue
        folder = relative.parent.as_posix()
        covered = set()
        for pattern in by_package.get(folder, ()):
            covered |= files_of.get(pattern, set())
        for target, said in outside_paths(path):
            if not (target == WORKSPACE or WORKSPACE in target.parents):
                continue  # outside the repository, such as /etc: not a repository input
            if target == WORKSPACE:
                if folder not in by_package:
                    problems.append(
                        f"Go/{relative} names the repository's root ({said}): add Go/{folder} to "
                        "goTestReaders under each glob of the files it reads"
                    )
                continue
            named = named_files(target)
            if named is None:
                continue
            missing = sorted(p.relative_to(WORKSPACE).as_posix() for p in named - covered)
            if missing:
                problems.append(
                    f"Go/{relative} reads {target.relative_to(WORKSPACE).as_posix()} ({said}), but "
                    f"{len(missing)} of its files, such as {missing[0]}, are in no glob that "
                    f"goTestReaders gives Go/{folder}: add the glob to go-test-reads and Go/{folder} "
                    "to its readers in Go/project.json, or Go's test cache keeps a stale pass"
                )
    for problem in problems:
        print(f"go-test-inputs.py: {problem}", file=sys.stderr)
    return 1 if problems else 0


def main():
    command = sys.argv[1] if len(sys.argv) > 1 else ""
    if command == "keys":
        keys()
        return 0
    if command == "check":
        return check()
    print("usage: go-test-inputs.py keys|check", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main())
