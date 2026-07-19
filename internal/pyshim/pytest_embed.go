package pyshim

import "embed"

// pytestShimFS embeds the pytest plugin source only -- never
// "py/pytestplugin_tests" (the pytester-based test suite for the plugin
// itself, which is not shipped), mirroring how embed.go's shimFS excludes
// "py/tests". ExtractPytest() writes this tree into a fresh temp directory
// under a randomized package name for each run, exactly like Extract()
// does for runnershim (see extract.go's ExtractNamed, reused here
// unchanged).
//
// protocol.py, capture.py, and precedence.py under py/pytestplugin are NOT
// hand-maintained -- they are byte-identical generated copies of
// runnershim's modules of the same name (see design: "Capture reuse").
// Run `go generate ./internal/pyshim/...` (or `go run
// py/gen/copy_shared.go` from this package's directory) to regenerate them
// after editing runnershim's originals; TestPytestPlugin_SharedModules_
// ByteIdenticalToRunnershim in pytest_embed_test.go asserts they never
// drift out of sync.
//
//go:generate go run py/gen/copy_shared.go
//
// The "all:" prefix is required for the same reason documented on shimFS
// in embed.go: go:embed silently drops files/dirs starting with "_" or
// ".", which would otherwise exclude __init__.py.
//
//go:embed all:py/pytestplugin
var pytestShimFS embed.FS

// pytestShimPackageRoot is pytestShimFS's root directory containing the
// pytest plugin source.
const pytestShimPackageRoot = "py/pytestplugin"

// ExtractPytest writes the embedded pytest plugin source into a fresh temp
// directory under a randomized "pytestshim_<hex>" package name unique to
// this run, mirroring Extract()'s contract for runnershim. The returned
// Extracted.PackageName's ".plugin" submodule (see
// engine.PytestInvocation) is what gets passed to pytest's "-p" flag,
// e.g. "-p pytestshim_deadbeef.plugin".
func ExtractPytest() (*Extracted, error) {
	return ExtractNamed(pytestShimFS, pytestShimPackageRoot, "pytestshim")
}
