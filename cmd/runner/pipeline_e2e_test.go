package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/orchestration"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// findWiringTestPython locates a real Python interpreter for the cmd/runner
// wiring e2e tests, skipping (not failing) if none is available -- these
// tests exercise the real composition-root wiring end to end, not a hard
// project dependency (mirrors internal/runner's findSmokeTestPython).
func findWiringTestPython(t *testing.T) string {
	t.Helper()
	for _, candidate := range []string{"python3", "python"} {
		if p, err := exec.LookPath(candidate); err == nil {
			return p
		}
	}
	t.Skip("no python interpreter found on PATH; skipping real cmd/runner wiring e2e test")
	return ""
}

// writeWiringFastExitManagePy writes a fake "manage.py" that emits one
// run_end NDJSON line and exits immediately -- used for the non-regression
// wiring e2e (no environment providers involved).
func writeWiringFastExitManagePy(t *testing.T, dir string) {
	t.Helper()
	const script = `import json

print(json.dumps({"v": 1, "event": "run_end", "ts": 0, "run_id": "wiring-e2e", "passed": 1}), flush=True)
`
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte(script), 0o644); err != nil {
		t.Fatalf("write manage.py: %v", err)
	}
}

// writeWiringMarkerCheckManagePy writes a fake "manage.py" that only emits
// run_end if a marker.txt file already exists next to it, and exits
// non-zero (emitting nothing) otherwise -- used to prove a provider's Setup
// genuinely ran BEFORE the test process spawned: the run_end event can only
// be observed if the environment-provider Setup (which creates marker.txt)
// already completed by the time this script starts.
func writeWiringMarkerCheckManagePy(t *testing.T, dir string) {
	t.Helper()
	const script = `import json, os, sys

marker = os.path.join(os.path.dirname(os.path.abspath(__file__)), "marker.txt")
if not os.path.exists(marker):
    sys.exit(1)
print(json.dumps({"v": 1, "event": "run_end", "ts": 0, "run_id": "wiring-e2e", "passed": 1}), flush=True)
`
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte(script), 0o644); err != nil {
		t.Fatalf("write manage.py: %v", err)
	}
}

// markerFileCommands returns OS-appropriate shell command lines (run
// through orchestration.CommandProvider's own OS-shell selection) that
// create, then remove, the file at path. path is deliberately left
// unquoted: exec.Command's own Windows argv escaping would otherwise
// double-escape an already-quoted embedded path, mangling the command line
// cmd.exe receives -- t.TempDir() paths never contain spaces, so this is
// safe for this test fixture.
func markerFileCommands(path string) (setup, teardown string) {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`echo marker > %s`, path), fmt.Sprintf(`del %s`, path)
	}
	return fmt.Sprintf(`echo marker > %s`, path), fmt.Sprintf(`rm %s`, path)
}

// TestProjectRunner_Start_ZeroProviders_NonRegression_RealSpawn is the real
// end-to-end non-regression proof (req: Non-Regression, "Unmodified
// behavior without providers/profiles"): a projectRunner whose envProfile
// carries no providers must return the plain runner.Spawn-backed handle
// (never an *orchestration.Run pipeline wrapper), byte-identical to the
// pre-Phase-3b behavior, and that handle must still deliver real NDJSON
// events end to end.
func TestProjectRunner_Start_ZeroProviders_NonRegression_RealSpawn(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess wiring e2e in -short mode")
	}
	pythonExe := findWiringTestPython(t)
	dir := t.TempDir()
	writeWiringFastExitManagePy(t, dir)

	holder, _ := resolveEngineSelection(dir, "", "", nil, nil)
	r := projectRunner{dir: dir, holder: holder} // envProfile zero value: no providers

	profile := environment.Profile{Interpreter: environment.Interpreter{Path: pythonExe, Source: "e2e"}}
	handle, err := r.Start(nil, profile)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if _, ok := handle.(*orchestration.Run); ok {
		t.Fatal("Start() returned a pipeline *orchestration.Run handle for a zero-provider profile; want the plain runner.Spawn path (non-regression)")
	}

	select {
	case ev := <-handle.Events():
		if ev.Event != pyshim.EventRunEnd {
			t.Fatalf("first event = %v, want run_end", ev.Event)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for run_end from the real spawned process")
	}

	select {
	case <-handle.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for Done() after a real non-pipeline run")
	}
}

// TestProjectRunner_Start_WithCommandProvider_SetupBeforeRunTeardownAfter is
// the real end-to-end provider-integration proof (req: orchestration-
// pipeline, "Ordered setup, reverse teardown"): a projectRunner whose
// envProfile carries one real command provider must run that provider's
// Setup BEFORE the test process spawns (proven by manage.py only emitting
// run_end when marker.txt already exists) and its Teardown AFTER the run
// finishes (proven by marker.txt being gone once Done() fires), all routed
// through the real orchestration.Pipeline wired into cmd/runner.
func TestProjectRunner_Start_WithCommandProvider_SetupBeforeRunTeardownAfter(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess wiring e2e in -short mode")
	}
	pythonExe := findWiringTestPython(t)
	dir := t.TempDir()
	writeWiringMarkerCheckManagePy(t, dir)

	markerPath := filepath.Join(dir, "marker.txt")
	setupCmd, teardownCmd := markerFileCommands(markerPath)

	holder, _ := resolveEngineSelection(dir, "", "", nil, nil)
	envProfile := environment.Profile{
		Name: "e2e",
		Providers: []config.ProviderSpec{
			{Name: "marker", Type: "command", Setup: setupCmd, Teardown: teardownCmd},
		},
	}
	r := projectRunner{dir: dir, holder: holder, envProfile: envProfile}

	profile := environment.Profile{Interpreter: environment.Interpreter{Path: pythonExe, Source: "e2e"}}
	handle, err := r.Start(nil, profile)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	run, ok := handle.(*orchestration.Run)
	if !ok {
		t.Fatalf("Start() returned %T, want *orchestration.Run for a profile with providers", handle)
	}

	select {
	case ev := <-handle.Events():
		if ev.Event != pyshim.EventRunEnd {
			t.Fatalf("first event = %v (setupErr=%v), want run_end (proves Setup ran BEFORE spawn: manage.py only emits run_end once marker.txt already exists)", ev.Event, run.SetupError())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for run_end from the real spawned process")
	}

	select {
	case <-handle.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for Done() after a real pipeline-wrapped run")
	}

	if err := run.SetupError(); err != nil {
		t.Fatalf("SetupError() = %v, want nil", err)
	}
	if err := run.TeardownError(); err != nil {
		t.Fatalf("TeardownError() = %v, want nil", err)
	}

	if _, statErr := os.Stat(markerPath); !os.IsNotExist(statErr) {
		t.Fatalf("marker.txt still present after Done() (stat err = %v); want Teardown to have removed it AFTER the run finished", statErr)
	}
}

// TestProjectRunner_Start_UsesHolderSelectedProfile_NotDefault_RealSpawn is
// PR5's own pipeline-wiring proof (task 5.4: "assert the selected profile
// actually reaches the pipeline wiring"): an envProfileHolder seeded with
// "dev" (a zero-provider profile) as the interim default, but then
// explicitly SelectProfile("ci")'d -- exactly what the profile-picker
// screen's confirmed pick does via ui.EnvironmentProfileSelector -- must
// make projectRunner.Start build "ci"'s real command provider, not "dev"'s
// empty one. Proven the same way
// TestProjectRunner_Start_WithCommandProvider_SetupBeforeRunTeardownAfter
// proves Setup-before-spawn: manage.py only emits run_end once marker.txt
// (created by "ci"'s provider) already exists -- if Start had used the
// stale "dev" default instead, no provider would run, no marker would ever
// appear, and the process would exit non-zero with no run_end (observed as
// this test timing out).
func TestProjectRunner_Start_UsesHolderSelectedProfile_NotDefault_RealSpawn(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess wiring e2e in -short mode")
	}
	pythonExe := findWiringTestPython(t)
	dir := t.TempDir()
	writeWiringMarkerCheckManagePy(t, dir)

	markerPath := filepath.Join(dir, "marker.txt")
	setupCmd, teardownCmd := markerFileCommands(markerPath)

	holder, _ := resolveEngineSelection(dir, "", "", nil, nil)
	devProfile := environment.Profile{Name: "dev"} // no providers -- the interim default
	ciProfile := environment.Profile{
		Name: "ci",
		Providers: []config.ProviderSpec{
			{Name: "marker", Type: "command", Setup: setupCmd, Teardown: teardownCmd},
		},
	}
	envHolder := &envProfileHolder{
		profiles: []environment.Profile{devProfile, ciProfile},
		selected: devProfile, // resolveDefaultEnvProfile's own interim seed
	}
	if err := envHolder.SelectProfile("ci"); err != nil {
		t.Fatalf("SelectProfile() error = %v", err)
	}

	r := projectRunner{dir: dir, holder: holder, envProfileHolder: envHolder}

	profile := environment.Profile{Interpreter: environment.Interpreter{Path: pythonExe, Source: "e2e"}}
	handle, err := r.Start(nil, profile)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	run, ok := handle.(*orchestration.Run)
	if !ok {
		t.Fatalf("Start() returned %T, want *orchestration.Run for the selected profile's provider", handle)
	}

	select {
	case ev := <-handle.Events():
		if ev.Event != pyshim.EventRunEnd {
			t.Fatalf("first event = %v (setupErr=%v), want run_end (proves the SELECTED \"ci\" profile's provider ran, not the stale \"dev\" default)", ev.Event, run.SetupError())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for run_end -- the selected profile's provider likely never ran")
	}

	select {
	case <-handle.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for Done()")
	}

	if err := run.SetupError(); err != nil {
		t.Fatalf("SetupError() = %v, want nil", err)
	}
}
