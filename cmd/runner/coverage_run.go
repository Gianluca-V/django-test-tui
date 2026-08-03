package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/gianluca-v/django-test-tui/internal/runner"
	"github.com/gianluca-v/django-test-tui/internal/ui"
)

// coverageRun wraps a live ui.RunHandle to additionally satisfy
// ui.CoverageReporter: once the wrapped run finishes, a background goroutine
// runs the post-run `coverage combine`(+`coverage json`) steps, parses the
// report, and delivers it once on the cov channel.
//
// It embeds the inner RunHandle so Events/Done/Cancel/Fallback pass straight
// through, and explicitly forwards the two OPTIONAL capability interfaces
// (SetupReporter, StderrSnapshotter) the root model probes for -- embedding
// alone would hide them, since Go does not promote a concrete type's extra
// methods through an embedded interface. Forwarding returns the zero value
// when the inner handle does not implement a given capability, which the
// model's own `if ...; ok { if v != nil }` guards treat identically to the
// capability being absent.
type coverageRun struct {
	ui.RunHandle
	cov <-chan ui.CoverageReport
}

// Coverage implements ui.CoverageReporter.
func (c coverageRun) Coverage() <-chan ui.CoverageReport { return c.cov }

// StderrSnapshot forwards to the inner handle's StderrSnapshotter if present.
func (c coverageRun) StderrSnapshot() []byte {
	if s, ok := c.RunHandle.(ui.StderrSnapshotter); ok {
		return s.StderrSnapshot()
	}
	return nil
}

// SetupError forwards to the inner handle's SetupReporter if present.
func (c coverageRun) SetupError() error {
	if s, ok := c.RunHandle.(ui.SetupReporter); ok {
		return s.SetupError()
	}
	return nil
}

// coverageParams carries everything the post-run report step needs to invoke
// `coverage` against the data file the wrapped run wrote.
type coverageParams struct {
	interpPath   string
	interpArgs   []string
	root         string
	dataFile     string
	parallelMode bool
	shimDir      string
}

// startCoverageRun wraps inner so its post-run coverage report is delivered
// via Coverage(). The background goroutine waits for the run to finish, runs
// the report step, delivers the result, and only THEN invokes cleanup (the
// extracted shim must stay on disk until `coverage json` has read the source
// files it measured). cleanup runs on every path, so the shim is never leaked.
func startCoverageRun(inner ui.RunHandle, params coverageParams, cleanup func()) coverageRun {
	ch := make(chan ui.CoverageReport, 1)
	go func() {
		defer close(ch)
		defer cleanup()
		<-inner.Done()
		ch <- params.compute()
	}()
	return coverageRun{RunHandle: inner, cov: ch}
}

// compute runs `coverage combine` (parallel mode only) and `coverage json`
// against the data file, then parses the JSON into a ui.CoverageReport. Any
// failure is returned in the report's Err (never a panic), so the Coverage
// panel can explain it (most commonly: the `coverage` package is not installed
// in the target environment).
func (cp coverageParams) compute() ui.CoverageReport {
	if cp.parallelMode {
		// Merge the per-worker data-file suffixes `coverage run --parallel-mode`
		// produced into the single data file `coverage json` reads.
		if out, err := cp.coverageCmd("combine", "--data-file="+cp.dataFile).CombinedOutput(); err != nil {
			return ui.CoverageReport{Err: fmt.Errorf("coverage combine: %w: %s", err, out)}
		}
	}

	jsonPath := cp.dataFile + ".json"
	defer os.Remove(jsonPath)
	if out, err := cp.coverageCmd("json", "--data-file="+cp.dataFile, "-o", jsonPath).CombinedOutput(); err != nil {
		return ui.CoverageReport{Err: fmt.Errorf("coverage json: %w: %s", err, out)}
	}

	f, err := os.Open(jsonPath)
	if err != nil {
		return ui.CoverageReport{Err: fmt.Errorf("open coverage json: %w", err)}
	}
	defer f.Close()

	result, err := runner.ParseCoverageJSON(f, cp.shimDir)
	if err != nil {
		return ui.CoverageReport{Err: err}
	}
	return ui.CoverageReport{
		TotalPercent: result.TotalPercent,
		Files:        toUICoverageRows(result.Files),
	}
}

// coverageCmd builds an `<interp> [interpArgs] -m coverage <args...>` command
// rooted at the project dir, so coverage resolves the same relative source
// paths the run measured.
func (cp coverageParams) coverageCmd(args ...string) *exec.Cmd {
	full := make([]string, 0, len(cp.interpArgs)+2+len(args))
	full = append(full, cp.interpArgs...)
	full = append(full, "-m", "coverage")
	full = append(full, args...)
	cmd := exec.CommandContext(context.Background(), cp.interpPath, full...)
	cmd.Dir = cp.root
	return cmd
}

// toUICoverageRows maps the runner package's parsed rows onto the ui transport
// DTO's rows.
func toUICoverageRows(files []runner.CoverageFile) []ui.CoverageFileRow {
	if len(files) == 0 {
		return nil
	}
	out := make([]ui.CoverageFileRow, len(files))
	for i, f := range files {
		out[i] = ui.CoverageFileRow{
			Path:         f.Path,
			Percent:      f.Percent,
			Statements:   f.Statements,
			MissingLines: f.MissingLines,
		}
	}
	return out
}

// newCoverageDataFile creates a fresh temp path for a run's coverage data,
// kept out of the user's project so a run never litters a stray .coverage
// file there. The file itself is created by `coverage run`; we only reserve a
// unique path (and its parent temp dir).
func newCoverageDataFile() (string, error) {
	dir, err := os.MkdirTemp("", "django-test-tui-cov-")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "coverage.data"), nil
}
