---
name: go-test-reader-map
description: A Go test that reads a file outside Go/ needs its glob and package in Go/project.json's goTestReaders, or go:test fails its first check
metadata:
  type: project
---

Go's test cache ignores files outside the module (Go/). `Go/scripts/go-test.sh` keys each package only on the outside files that it reads (#10703): `metadata.goTestReaders` in `Go/project.json` maps each glob of `namedInputs.go-test-reads` to the package folders that read it, and each key group is its own `go test` process with its own `GODEBUG=agentsgotestinputs=<hash>`. A package that reads no outside file has no hash and stays cached.

**Why:** one hash in every package's key (#8001) made all 321 packages miss on CI whenever any of deploy/, the Fixtures or Capabilities.generated.swift changed.

**How to apply:** a new test that opens `../../../x` or `filepath.Join("..", "..", "..", …)` needs its glob in `go-test-reads` and its package under that glob in `goTestReaders`. `python3 Go/scripts/go-test-inputs.py check` (the first step of go:test) says what to add. A path built from variables after the repository's root is not checked beyond "the package has a glob": name its files by hand. See [[go-test-cache-reads-mtimes]].
