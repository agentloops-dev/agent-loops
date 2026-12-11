#!/usr/bin/env bash
set -euo pipefail

package=Packages/AgentsKit
core=$package/Sources/AgentsKitCore/Model/WorkPlan.swift
caller=$package/Sources/AgentsKit/AgentsKit.swift
objects=$package/.build/out/Intermediates.noindex/AgentsKit.build
scratch=$(mktemp -d)
cp -p "$core" "$scratch/WorkPlan.swift"
cp -p "$caller" "$scratch/AgentsKit.swift"
restore() {
  cp -p "$scratch/WorkPlan.swift" "$core"
  cp -p "$scratch/AgentsKit.swift" "$caller"
  rm -rf "$scratch"
}
trap restore EXIT

show_object() {
  find "$objects" -name WorkPlan.o -exec strings {} + |
    awk '/Blocked (outside|inside ) the plan/ { print }'
}
echo "Core object before the source edit:"
before=$(show_object)
echo "$before"
[[ $before == *"Blocked outside the plan"* ]]

# Retain the times already in the graph. The legacy normalizer can give
# different revisions the same timestamp; the changed text is the same size.
python3 - "$core" "$caller" <<'PY'
import os
import sys
from pathlib import Path

for name, old, new in zip(sys.argv[1:], (b"outside", b"Mac"), (b"inside ", b"MAC")):
    path = Path(name)
    before = path.stat()
    data = path.read_bytes()
    assert old in data and len(old) == len(new)
    path.write_bytes(data.replace(old, new, 1))
    os.utime(path, ns=(before.st_atime_ns, before.st_mtime_ns))
PY

if scripts/build-cache.sh swift test --package-path "$package" \
  --experimental-maximum-parallelization-width 3 --filter ConsoleLinksTests > "$scratch/changed.log" 2>&1; then
  awk '/Build complete!|Test run with/ { print }' "$scratch/changed.log"
  echo "Core object after the source edit:"
  show_object
else
  cat "$scratch/changed.log"
fi

# Give the caller a new time. Its declaration names the new linker symbol
# directly, so Swift can compile it even when the cached core module is stale.
python3 - "$core" <<'PY'
import os
import sys
from pathlib import Path

path = Path(sys.argv[1])
before = path.stat()
data = path.read_bytes()
assert data.count(b"func moreWords(") == 1
path.write_bytes(data.replace(b"func moreWords(", b"func moreWordz("))
os.utime(path, ns=(before.st_atime_ns, before.st_mtime_ns))
PY
cat >> "$caller" <<'SWIFT'

@_silgen_name("$s13AgentsKitCore8WorkPlanO9moreWordzySSSgSiFZ")
private func cacheProbe9503(_ count: Int) -> String?
func cacheProbeCaller9503() -> String? { cacheProbe9503(20) }
SWIFT

if scripts/build-cache.sh swift test --package-path "$package" \
  --experimental-maximum-parallelization-width 3 --filter ConsoleLinksTests > "$scratch/link.log" 2>&1; then
  echo "The graph linked after the symbol rename."
  awk '/Build complete!|Test run with/ { print }' "$scratch/link.log"
else
  awk '/Undefined symbols|moreWordz|linker command failed|^error:/ { print substr($0, 1, 300) }' "$scratch/link.log"
fi
