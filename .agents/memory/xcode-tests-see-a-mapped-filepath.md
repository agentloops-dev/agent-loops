---
name: xcode-tests-see-a-mapped-filepath
description: In an xcodebuild test run through scripts/build-cache.sh, #filePath is /^worktree/…; pass the checkout's path by TEST_RUNNER_ env
metadata:
  type: project
---

scripts/build-cache.sh turns on Xcode's prefix mapping (SWIFT_OTHER_PREFIX_MAPPINGS), so in a test bundle built through it `#filePath` is `/^worktree/App/Tests/…`, which does not exist ("read-only file system" on write). #8629's gallery snapshot tests read the checkout from `GALLERY_ROOT`, which scripts/gallery-snapshots.sh sets as `TEST_RUNNER_GALLERY_ROOT` (xcodebuild hands `TEST_RUNNER_X` to the tests as `X`).

**Why:** the first run of AgentsHostTests could not find design/components.json nor write its pictures.

**How to apply:** a new Xcode test that reads repo files gets the root by a `TEST_RUNNER_` variable, not `#filePath`. SwiftPM tests (`swift test`) are not mapped. See also [[go-tests-on-the-mac-host]].
