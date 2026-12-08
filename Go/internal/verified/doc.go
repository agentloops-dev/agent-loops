// Package verified holds, in its sub-packages, pure functions of other packages that have
// go2lean contracts (#8913). Each sub-package is named for the package it serves and imports
// nothing, so `go tool go2lean check ./...` translates it alone. Lean proves each contract,
// that nothing panics or overflows, and that each loop ends; CI checks the proofs.
package verified
