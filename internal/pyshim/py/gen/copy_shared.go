//go:build ignore

// Command copy_shared implements the go:generate step referenced by
// internal/pyshim/pytest_embed.go: it copies the "shared" Python modules
// (protocol.py, capture.py, precedence.py) verbatim from py/runnershim into
// py/pytestplugin, so the pytest plugin's own copies never hand-drift from
// runnershim's -- see design: "Capture reuse" ("all three generated into
// both runnershim/ and pytestplugin/ from one shared source via a
// go:generate copy step; Go unit test asserts byte-identity").
//
// runnershim/ is itself the source of truth here (not a third shared
// directory) -- it is already the original, hand-maintained location of
// these three modules; only pytestplugin/'s copies are generated.
//
// Run via `go generate ./internal/pyshim/...` from the repo root, or
// directly: `go run internal/pyshim/py/gen/copy_shared.go`.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// sharedFiles are copied verbatim, byte-for-byte, from srcDir to dstDir.
var sharedFiles = []string{"protocol.py", "capture.py", "precedence.py"}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "copy_shared:", err)
		os.Exit(1)
	}
}

func run() error {
	// Resolve paths relative to this script's own directory
	// (internal/pyshim/py/gen), independent of the caller's cwd.
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return fmt.Errorf("could not determine script location")
	}
	pyDir := filepath.Dir(filepath.Dir(thisFile)) // .../internal/pyshim/py
	srcDir := filepath.Join(pyDir, "runnershim")
	dstDir := filepath.Join(pyDir, "pytestplugin")

	for _, name := range sharedFiles {
		if err := copyFile(filepath.Join(srcDir, name), filepath.Join(dstDir, name)); err != nil {
			return fmt.Errorf("copy %s: %w", name, err)
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}
