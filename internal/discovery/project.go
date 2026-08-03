package discovery

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrProjectNotFound is returned by FindProjectRoot/ResolveProject when the
// given directory has no Django management entrypoint (neither manage.py nor
// a validated main.py, and no configured override), per the "no project
// found" actionable state (spec: test-discovery, "No project found").
var ErrProjectNotFound = errors.New("no Django entrypoint (manage.py or main.py) found in this directory")

const (
	// defaultEntrypoint is the conventional Django management-command
	// filename.
	defaultEntrypoint = "manage.py"

	// autoEntrypoint is the fallback filename probed when manage.py is
	// absent. Some Django deployments replace manage.py with a hand-rolled
	// script that calls execute_from_command_line itself (e.g. one that
	// tweaks sys.path before django.setup()).
	autoEntrypoint = "main.py"

	// entrypointSignal is the management-command call a fallback main.py
	// must contain to be accepted by content-based auto-detection. main.py
	// is a generic filename shared by countless non-Django projects; the
	// content check keeps one of those from being mistaken for a Django
	// entrypoint. It is a substring check only -- the file is never executed
	// or imported by the runner (the target project is untrusted, spec:
	// config-schema).
	entrypointSignal = "execute_from_command_line"
)

// FindProjectRoot checks whether dir is a Django project root and returns
// dir's absolute path if so. It is the auto-detection shorthand for
// ResolveProject(dir, "") -- a project is a Django root when it contains
// manage.py, or a main.py whose content calls execute_from_command_line
// (see ResolveProject for the full order). It checks ONLY the given
// directory (no upward search): callers are responsible for pointing it at
// the right place (e.g. the directory the TUI was started in, or a
// configured project path).
func FindProjectRoot(dir string) (string, error) {
	root, _, err := ResolveProject(dir, "")
	return root, err
}

// ResolveProject locates the Django project root under dir and the
// management-command entrypoint filename to invoke, in this order:
//
//  1. configured != "" -> dir/<configured> must exist as a regular file
//     (explicit runner.yaml override, django.manage_py). A missing
//     configured entrypoint is a hard error, never a silent fallback to
//     auto-detection -- the user asked for a specific file.
//  2. dir/manage.py exists -> ("manage.py"), the conventional default.
//  3. dir/main.py exists AND its content contains execute_from_command_line
//     -> ("main.py").
//  4. otherwise -> ErrProjectNotFound.
//
// The returned entrypoint is a plain filename relative to root, suitable for
// use as the script argument in the spawned test invocation (see
// runner.Config.Entrypoint). Like FindProjectRoot, it checks ONLY dir.
func ResolveProject(dir, configured string) (root, entrypoint string, err error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", fmt.Errorf("discovery: resolve project dir %q: %w", dir, err)
	}

	if configured != "" {
		if !isRegularFile(filepath.Join(abs, configured)) {
			return "", "", fmt.Errorf("discovery: %s: configured entrypoint %q not found: %w", abs, configured, ErrProjectNotFound)
		}
		return abs, configured, nil
	}

	if isRegularFile(filepath.Join(abs, defaultEntrypoint)) {
		return abs, defaultEntrypoint, nil
	}

	if p := filepath.Join(abs, autoEntrypoint); isRegularFile(p) && fileContains(p, entrypointSignal) {
		return abs, autoEntrypoint, nil
	}

	return "", "", fmt.Errorf("discovery: %s: %w", abs, ErrProjectNotFound)
}

// isRegularFile reports whether path exists and is a regular file (not a
// directory).
func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// fileContains reports whether the file at path can be read and contains
// needle as a byte substring. An unreadable file reports false (treated as
// "no signal") rather than surfacing an error -- a main.py the runner cannot
// read is not a usable entrypoint anyway.
func fileContains(path, needle string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return bytes.Contains(data, []byte(needle))
}
