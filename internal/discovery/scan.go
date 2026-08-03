package discovery

import (
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// Scan runs the embedded ast-scan script against projectDir using interp
// and returns the parsed, validated Tree. testBaseClasses are extra
// test-base-class names (from runner.yaml's discovery.test_base_classes)
// passed to the scanner so classes inheriting from a custom base -- one
// whose name does not contain "TestCase", e.g. BaseServiceTest -- are still
// discovered; an empty/nil slice preserves the built-in "contains
// TestCase" behavior exactly. sourceRoots are directories the target adds
// to sys.path (runner.yaml's discovery.source_roots, e.g. "BackEnd/apps"):
// the scanner computes each module's dotted id relative to the deepest
// matching source root, so ids match how the target actually imports the
// module (users.tests, not BackEnd.apps.users.tests) instead of its
// filesystem path; an empty/nil slice keeps ids project-root-relative.
//
// This is a deliberate one-shot exec.Command invocation (Output-style,
// not the streaming internal/runner spawn/cancel engine): the ast-scan
// script performs a single bounded static-analysis pass and emits one
// JSON blob at the end, never a live event stream, so the full
// spawn/cancel/reader-goroutine machinery internal/runner provides for
// the actual (long-running, cancellable, NDJSON-streaming) test run
// would be unnecessary complexity here -- see design: "Discovery:
// standalone Python AST, not Go parsing, not Django boot".
func Scan(interp Interpreter, projectDir string, testBaseClasses, sourceRoots []string) (Tree, error) {
	extracted, err := pyshim.ExtractNamed(astScanFS, astScanRoot, "astscan")
	if err != nil {
		return Tree{}, fmt.Errorf("discovery: extract ast-scan script: %w", err)
	}
	defer extracted.Cleanup()

	scriptPath := filepath.Join(extracted.Dir, extracted.PackageName, astScanEntryFile)

	argv := make([]string, 0, len(interp.Args)+2+2*len(testBaseClasses)+2*len(sourceRoots))
	argv = append(argv, interp.Args...)
	argv = append(argv, scriptPath, projectDir)
	for _, base := range testBaseClasses {
		argv = append(argv, "--base", base)
	}
	for _, root := range sourceRoots {
		argv = append(argv, "--root", root)
	}

	cmd := exec.Command(interp.Path, argv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return Tree{}, fmt.Errorf("discovery: run ast-scan script: %w (stderr: %s)", err, stderr.String())
	}

	return ParseScanJSON(stdout.Bytes())
}
