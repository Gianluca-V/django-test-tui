package pyshim

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Extracted represents the shim source written to disk for a single run.
type Extracted struct {
	// Dir is the temp directory CONTAINING the randomized package
	// directory. This -- never the bare package name, never the package
	// directory itself -- is what must be prepended to PYTHONPATH (see
	// BuildPYTHONPATH).
	Dir string

	// PackageName is the randomized top-level package name
	// (runnershim_<hex>), unique per run, importable once Dir is on
	// PYTHONPATH. Randomized so it can never be shadowed by (or shadow) a
	// project-local module of the same name -- sys.path[0] (manage.py's
	// directory) precedes PYTHONPATH.
	PackageName string

	cleanup func() error
}

// Cleanup removes the extracted temp directory. Safe to call more than
// once.
func (e *Extracted) Cleanup() error {
	if e.cleanup == nil {
		return nil
	}
	err := e.cleanup()
	e.cleanup = nil
	return err
}

// Extract writes the embedded Python shim source into a fresh temp
// directory under a randomized package name unique to this run.
func Extract() (*Extracted, error) {
	return ExtractNamed(shimFS, shimPackageRoot, "runnershim")
}

// ExtractNamed writes fsys's tree rooted at root into a fresh temp
// directory under a randomized "<prefix>_<hex>" package name. This
// generalizes Extract() so other packages needing the same embed+extract
// pattern (e.g. internal/discovery's standalone ast-scan script -- see
// design: "reuses the extraction mechanism") don't duplicate it under a
// different prefix.
func ExtractNamed(fsys fs.FS, root, prefix string) (*Extracted, error) {
	pkgName, err := randomPackageName(prefix)
	if err != nil {
		return nil, err
	}

	tmpDir, err := os.MkdirTemp("", "django-test-tui-shim-")
	if err != nil {
		return nil, fmt.Errorf("pyshim: create temp dir: %w", err)
	}

	pkgDir := filepath.Join(tmpDir, pkgName)
	if err := copyFSTree(fsys, root, pkgDir); err != nil {
		os.RemoveAll(tmpDir)
		return nil, err
	}

	return &Extracted{
		Dir:         tmpDir,
		PackageName: pkgName,
		cleanup: func() error {
			return os.RemoveAll(tmpDir)
		},
	}, nil
}

// randomPackageName returns "<prefix>_<16 hex chars>".
func randomPackageName(prefix string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("pyshim: generate random package suffix: %w", err)
	}
	return prefix + "_" + hex.EncodeToString(buf), nil
}

// copyFSTree recursively copies every file under root in fsys into
// destDir, preserving relative structure.
func copyFSTree(fsys fs.FS, root, destDir string) error {
	return fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("pyshim: compute relative path for %s: %w", path, err)
		}
		target := filepath.Join(destDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return fmt.Errorf("pyshim: read embedded file %s: %w", path, err)
		}
		return os.WriteFile(target, data, 0o644)
	})
}
