#!/usr/bin/env bash
set -euo pipefail

package=Packages/AgentsKit
core=$package/Sources/AgentsKitCore/Model/WorkPlan.swift
caller=$package/Sources/AgentsKit/AgentsKit.swift
scratch=$(mktemp -d)
cp -p "$core" "$scratch/WorkPlan.swift"
cp -p "$caller" "$scratch/AgentsKit.swift"
restore() {
  cp -p "$scratch/WorkPlan.swift" "$core"
  cp -p "$scratch/AgentsKit.swift" "$caller"
  rm -rf "$scratch"
}
trap restore EXIT

swift_probe() {
  scripts/build-cache.sh swift test --package-path "$package" \
    --experimental-maximum-parallelization-width 3 --filter '^AgentsKitControlTests\.'
}
epoch() {
  python3 -c 'import runpy; from pathlib import Path; runpy.run_path("scripts/normalize-metaltoolchain-cache.py")["normalize_source_timestamps"](Path("Packages/AgentsKit"))' "$package/.build"
}
printf '\npublic func cacheProbeOld9503() -> Int { 1 }\n' >> "$core"
printf '\nfunc cacheProbeCaller9503() -> Int { AgentsKitCore.cacheProbeOld9503() }\n' >> "$caller"
epoch
swift_probe > "$scratch/seed.log" 2>&1 || { cat "$scratch/seed.log"; exit 1; }
sed -i '' 's/cacheProbeOld9503/cacheProbeNew9503/g' "$core" "$caller"
printf '\n' >> "$caller"
epoch
if swift_probe > "$scratch/changed.log" 2>&1; then
  awk '/Build complete!|Test run with/ { print }' "$scratch/changed.log"
  find "$package/.build/out/Intermediates.noindex/AgentsKit.build" -name WorkPlan.o \
    -exec nm {} + | awk '/cacheProbe(Old|New)9503/ { print }'
else
  cat "$scratch/changed.log"
fi
