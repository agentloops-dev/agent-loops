#!/bin/sh
# The component gallery's snapshot tests (#8629; epic #8625): AgentsHostTests, hosted by the Mac
# app's Debug build, draws each entry of Shared/UI/Gallery light and dark and compares it with
# its picture in App/Tests/Gallery/Snapshots. Take the "build" lease first.
#
#   scripts/gallery-snapshots.sh check    run the tests (Nx's mac:test); a picture that differs
#                                         fails, and the new and stored ones go to
#                                         build/gallery-snapshots
#   scripts/gallery-snapshots.sh record   draw every picture again into App/Tests/Gallery/Snapshots.
#                                         Commit them: they are a design-system path
#                                         (design/review-paths.txt), so the PR waits for Alex (#8626)
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

mode=${1:-check}
case "$mode" in
check) ;;
record) export TEST_RUNNER_GALLERY_RECORD=1 ;;
*)
	echo "usage: scripts/gallery-snapshots.sh check|record" >&2
	exit 64
	;;
esac

# The tests read and write the checkout by this path: the build cache maps #filePath away.
export TEST_RUNNER_GALLERY_ROOT="$root"
rm -rf build/gallery-snapshots
xcodegen generate --quiet
mkdir -p App/Resources/servers
scripts/build-cache.sh xcodebuild test -project Agents.xcodeproj -scheme AgentsHost -destination 'platform=macOS' \
	-only-testing:AgentsHostTests -skipPackagePluginValidation CODE_SIGNING_ALLOWED=NO
