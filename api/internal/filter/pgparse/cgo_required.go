//go:build !cgo

package pgparse

// The parser library is C, built with cgo. This makes a build without cgo
// fail with a message that says why.
var _ = pgparse_needs_cgo_so_build_with_CGO_ENABLED_1_and_a_C_compiler
