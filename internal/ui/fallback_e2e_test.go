package ui

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
	"github.com/gianluca-v/django-test-tui/internal/ui/fallback"
)

// brokenTestrunnerRunner mirrors realProjectRunner (see live_e2e_test.go)
// except Start() deliberately points --testrunner at a package that was
// never extracted anywhere on PYTHONPATH -- inducing a REAL shim-import
// failure (ModuleNotFoundError: No module named 'runnershim_broken') from a
// real spawned Django process, with zero NDJSON events, so fallback trigger
// (a) fires for real. StartFallback is unaffected: it never references the
// custom testrunner at all, so the degraded re-run runs against the real
// fixture project's default TextTestRunner successfully.
type brokenTestrunnerRunner struct {
	pythonExe    string
	dir          string
	emptyShimDir string
}

func (r brokenTestrunnerRunner) Start(selection []string, profile environment.Profile) (RunHandle, error) {
	extracted := &pyshim.Extracted{Dir: r.emptyShimDir, PackageName: "runnershim_broken"}
	cfg := runner.Config{Extracted: extracted, Selection: selection, BaseEnv: os.Environ()}
	return runner.Spawn(context.Background(), r.pythonExe, r.dir, cfg)
}

func (r brokenTestrunnerRunner) StartFallback(selection []string, profile environment.Profile) (FallbackHandle, error) {
	cfg := runner.Config{Selection: selection, BaseEnv: os.Environ()}
	return runner.SpawnFallback(context.Background(), r.pythonExe, r.dir, cfg), nil
}

// TestFallbackE2E_ShimImportFailure_PromptConfirm_DegradedSummary is the
// real end-to-end flow requested for PR1g: a genuine shim-import failure
// (a real spawned process, real Django, real ModuleNotFoundError) drives
// trigger (a), the fallback confirmation prompt appears, confirming issues
// the degraded textparse re-run against the same real fixture project (this
// time succeeding, since the fallback re-run never references the broken
// testrunner), and the final summary reflects the real pass/fail counts.
func TestFallbackE2E_ShimImportFailure_PromptConfirm_DegradedSummary(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real Django fallback end-to-end flow in -short mode")
	}

	pythonExe := findE2EPython(t)

	venvDir := t.TempDir()
	venvPython := createVenvWithDjangoForUIE2E(t, pythonExe, venvDir)

	projectDir := t.TempDir()
	writeFixtureDjangoProjectForUIE2E(t, projectDir)

	emptyShimDir := t.TempDir()
	rn := brokenTestrunnerRunner{pythonExe: venvPython, dir: projectDir, emptyShimDir: emptyShimDir}

	tm := teatest.NewTestModel(
		t,
		NewModel(realProjectDiscoverer{dir: projectDir}, rn),
		teatest.WithInitialTermSize(100, 30),
	)

	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("testapp/tests.py"))
	}, teatest.WithDuration(30*time.Second))

	// Empty selection: "run everything" -- Start() spawns the real process
	// pointed at the broken (never-extracted) testrunner package.
	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})

	// The child process exits almost immediately with zero NDJSON events
	// (ModuleNotFoundError on stderr) -- trigger (a) fires and the fallback
	// confirmation prompt appears, labeled by the real stderr signature
	// match ("shim import failure" -- "runnershim_broken" contains
	// "runnershim").
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("fallback recommended")) && bytes.Contains(bts, []byte("shim import failure"))
	}, teatest.WithDuration(30*time.Second))

	tm.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	// The confirmed re-run is a REAL second spawn (this is the design's
	// "doubles execution" trade-off, made visible here) against the same
	// fixture project, this time via Django's default TextTestRunner (no
	// broken testrunner reference) -- it succeeds and textparse.Parse
	// reports the real 1-passed/1-failed counts.
	teatest.WaitFor(t, tm.Output(), func(bts []byte) bool {
		return bytes.Contains(bts, []byte("total: 2")) && bytes.Contains(bts, []byte("failed: 1"))
	}, teatest.WithDuration(90*time.Second))

	tm.Send(tea.KeyMsg{Type: tea.KeyCtrlC})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))

	final := tm.FinalModel(t).(Model)
	if final.screen != ScreenFallback {
		t.Errorf("final.screen = %v, want ScreenFallback", final.screen)
	}
	if final.fallbackScreen.Phase() != fallback.PhaseSummary {
		t.Errorf("final.fallbackScreen.Phase() = %v, want PhaseSummary", final.fallbackScreen.Phase())
	}
}
