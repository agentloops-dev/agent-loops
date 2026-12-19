---
name: go2lean-proofs
description: Go functions with //lean: contracts live in Go/internal/verified/<pkg> (and sizewords); go2lean v0.6.0 puts Lean next to the Go source
metadata:
  type: project
---

go2lean (#8913) proves the `//lean:` contracts of Go/internal/verified/<pkg> and Go/internal/sizewords; the Lean project is Go/, checked by .github/workflows/go2lean.yml.

**Why:** in place, go2lean v0.6.0 puts Lean next to the Go source (an interface method call in code no contract uses), and in packages that import bleve or the MCP SDK the model pulls in Lean models of those packages. A small package with no imports translates alone. In the #9276 probe, v0.6.0 translated FanTook in the production controlplane package and needs reported no missing models or unsupported constructs for that contract.

**How to apply:** put a new pure function with a contract in Go/internal/verified/<pkg> and call it from the real code. Contracts have no `&`: write a byte test as a range. Run `go tool go2lean gen ./...` in Go/ (seconds, no lease), then `check ./...` under the "build" lease with `export PATH="$HOME/.elan/bin:$PATH"` (see [[lean-elan-on-this-mac]]). A go2lean bump also sets `rev` in Go/lakefile.toml. When `go_verify` times out, probe each `vcN` alone (`case vcN => go_auto; done`, rest `sorry`); go_auto does not see into `min`/`max` (write an `if`), `<<<` (write `*1024`) or `default` strings, and `omega` fails on `… ∨ True` (`simp only [or_true]` first). Split a division by a variable into the cases of its constant values. The *_proofs.lean files next to the Go sources have worked examples.

Hand theorems (#9311, `forgenext_proofs.lean`): write them after the `go_spec` lines; `gen` keeps them. Get the value from a contract with `GoM.ok_of_triple (F.correct …) trivial`. There is no Mathlib, so no `split_ifs`: use `repeat' split` and `rcases Int.lt_trichotomy`. `omega` times out on a contract with many `→` clauses: take each clause by name (`obtain ⟨_, p1, …⟩`) and apply the one the case needs.
