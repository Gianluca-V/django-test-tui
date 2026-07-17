package pyshim

import "embed"

// shimFS embeds the Python shim source only (never the "py/tests" test
// suite, which is not shipped). Extract() writes this tree into a fresh
// temp directory under a randomized package name for each run.
//
// The "all:" prefix is required: by default go:embed silently drops
// files/dirs whose name starts with "_" or ".", which would otherwise
// exclude __init__.py -- the file that makes the extracted directory an
// importable Python package at all.
//
//go:embed all:py/runnershim
var shimFS embed.FS

// shimPackageRoot is shimFS's root directory containing the shim source.
const shimPackageRoot = "py/runnershim"
