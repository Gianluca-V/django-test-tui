package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// writeWiringEnvMarkerCheckManagePy writes a fake "manage.py" that only
// emits run_end if the WIRING_MARKER environment variable equals want,
// exiting non-zero (emitting nothing) otherwise -- used to prove which
// Profile's Env actually reached the spawned process (design risk note:
// "Start/StartFallback env-source split").
func writeWiringEnvMarkerCheckManagePy(t *testing.T, dir, want string) {
	t.Helper()
	script := `import json, os, sys

if os.environ.get("WIRING_MARKER") != "` + want + `":
    sys.exit(1)
print(json.dumps({"v": 1, "event": "run_end", "ts": 0, "run_id": "wiring-e2e", "passed": 1}), flush=True)
`
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte(script), 0o644); err != nil {
		t.Fatalf("write manage.py: %v", err)
	}
}

// writeWiringEnvMarkerCaptureManagePy writes a fake "manage.py" that writes
// the observed WIRING_MARKER value to marker.txt next to it (regardless of
// value), then emits a minimal Django-default-runner-shaped "all pass"
// text report -- used by the StartFallback wiring test, which has no NDJSON
// channel to observe (see runner.Config.Env's nil-Extracted guard).
func writeWiringEnvMarkerCaptureManagePy(t *testing.T, dir string) {
	t.Helper()
	const script = `import os

marker = os.path.join(os.path.dirname(os.path.abspath(__file__)), "marker.txt")
with open(marker, "w") as f:
    f.write(os.environ.get("WIRING_MARKER", ""))
print("Ran 0 tests in 0.000s")
print()
print("OK")
`
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte(script), 0o644); err != nil {
		t.Fatalf("write manage.py: %v", err)
	}
}

// TestProjectRunner_Start_InjectsResolvedEnvProfileEnv_NotUIPickerProfileEnv
// is the CRITICAL WIRING proof (design risk note: "BOTH Start and
// StartFallback must inject p.resolvedEnvProfile().Env, not the profile
// param's Env -- else DATABASE_URL diverges from the container the
// providers started"): a projectRunner whose envProfile (the profile that
// owns the providers) carries one Env value, called with a DIFFERENT
// ui-picker profile param carrying a different Env value, must inject the
// envProfile's Env into the spawned process -- never the param's.
func TestProjectRunner_Start_InjectsResolvedEnvProfileEnv_NotUIPickerProfileEnv(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess wiring e2e in -short mode")
	}
	pythonExe := findWiringTestPython(t)
	dir := t.TempDir()
	writeWiringEnvMarkerCheckManagePy(t, dir, "from-env-profile")

	holder, _ := resolveEngineSelection(dir, "", "", nil, nil)
	envProfile := environment.Profile{Name: "envprofile", Env: []string{"WIRING_MARKER=from-env-profile"}}
	r := projectRunner{dir: dir, holder: holder, envProfile: envProfile}

	// The ui-picker profile param carries a DIFFERENT Env value -- if Start
	// wired this Env in instead of envProfile's, manage.py would exit
	// non-zero and never emit run_end (observed as this test timing out).
	pickerProfile := environment.Profile{
		Interpreter: environment.Interpreter{Path: pythonExe, Source: "e2e"},
		Env:         []string{"WIRING_MARKER=from-ui-picker"},
	}
	handle, err := r.Start(nil, pickerProfile)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	select {
	case ev := <-handle.Events():
		if ev.Event != pyshim.EventRunEnd {
			t.Fatalf("first event = %v, want run_end (proves envProfile's Env, not the picker profile param's Env, reached the process)", ev.Event)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for run_end -- envProfile's Env likely did not reach the spawned process")
	}

	select {
	case <-handle.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for Done()")
	}
}

// TestProjectRunner_StartFallback_InjectsResolvedEnvProfileEnv_NotUIPickerProfileEnv
// is StartFallback's half of the same critical-wiring proof: the fallback
// path must inject envProfile's Env, not the ui-picker profile param's Env,
// exactly like Start.
func TestProjectRunner_StartFallback_InjectsResolvedEnvProfileEnv_NotUIPickerProfileEnv(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real subprocess wiring e2e in -short mode")
	}
	pythonExe := findWiringTestPython(t)
	dir := t.TempDir()
	writeWiringEnvMarkerCaptureManagePy(t, dir)

	holder, _ := resolveEngineSelection(dir, "", "", nil, nil)
	envProfile := environment.Profile{Name: "envprofile", Env: []string{"WIRING_MARKER=from-env-profile"}}
	r := projectRunner{dir: dir, holder: holder, envProfile: envProfile}

	pickerProfile := environment.Profile{
		Interpreter: environment.Interpreter{Path: pythonExe, Source: "e2e"},
		Env:         []string{"WIRING_MARKER=from-ui-picker"},
	}
	handle, err := r.StartFallback(nil, pickerProfile)
	if err != nil {
		t.Fatalf("StartFallback() error = %v", err)
	}

	select {
	case <-handle.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for Done()")
	}

	markerPath := filepath.Join(dir, "marker.txt")
	got, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatalf("read marker.txt: %v", err)
	}
	if string(got) != "from-env-profile" {
		t.Fatalf("observed WIRING_MARKER = %q, want %q (envProfile's Env, not the picker profile param's Env)", string(got), "from-env-profile")
	}
}
