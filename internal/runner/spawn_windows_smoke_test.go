//go:build windows

package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// stillActive is the well-known Win32 STILL_ACTIVE exit-code sentinel
// (259 / 0x103) returned by GetExitCodeProcess for a process that has not
// yet terminated. Not exported by golang.org/x/sys/windows.
const stillActive = 259

// findSmokeTestPython locates a real Python interpreter for the OS smoke
// tests, skipping (not failing) if none is available -- these tests
// exercise real OS process creation, not a hard project dependency.
func findSmokeTestPython(t *testing.T) string {
	t.Helper()
	for _, candidate := range []string{"python", "python3"} {
		if p, err := exec.LookPath(candidate); err == nil {
			return p
		}
	}
	t.Skip("no python interpreter found on PATH; skipping real OS spawn smoke test")
	return ""
}

// processStillRunning reports whether pid still refers to a live process,
// used to assert "no orphans" after a Job Object kill.
func processStillRunning(pid int) (bool, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// ERROR_INVALID_PARAMETER (and similar) means no such process.
		return false, nil
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false, err
	}
	return code == stillActive, nil
}

// writeSmokeManagePy writes a fake "manage.py" (never a real Django
// project) that: emits one valid NDJSON run_start line on stdout (proving
// the real Spawn()-wired pipe carries real protocol bytes end-to-end),
// writes a line to stderr, spawns a grandchild that sleeps far longer than
// this test's timeout (to prove a Job Object kill reaches the whole tree,
// not just the direct child), records the grandchild's PID to a marker
// file, then itself sleeps.
func writeSmokeManagePy(t *testing.T, dir string) {
	t.Helper()
	const script = `import json, os, subprocess, sys, time

def emit(event):
    print(json.dumps({"v": 1, "event": event, "ts": 0, "run_id": "smoke"}), flush=True)

def main():
    emit("run_start")
    sys.stderr.write("smoke-stderr-line\n")
    sys.stderr.flush()
    child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(120)"])
    marker = os.path.join(os.path.dirname(os.path.abspath(__file__)), "grandchild.pid")
    with open(marker, "w") as f:
        f.write(str(child.pid))
    emit("suite_built")
    time.sleep(120)

if __name__ == "__main__":
    main()
`
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte(script), 0o644); err != nil {
		t.Fatalf("write smoke manage.py: %v", err)
	}
}

// writeSmokeManagePyFastExit writes a fake "manage.py" that emits one
// NDJSON line and exits immediately -- no sleeping, no children -- used to
// prove natural (non-cancelled) EOF delivery.
func writeSmokeManagePyFastExit(t *testing.T, dir string) {
	t.Helper()
	const script = `import json

print(json.dumps({"v": 1, "event": "run_end", "ts": 0, "run_id": "smoke", "passed": 1}), flush=True)
`
	if err := os.WriteFile(filepath.Join(dir, "manage.py"), []byte(script), 0o644); err != nil {
		t.Fatalf("write smoke manage.py: %v", err)
	}
}

func smokeConfig(t *testing.T) Config {
	t.Helper()
	extracted, err := pyshim.Extract()
	if err != nil {
		t.Fatalf("pyshim.Extract() error = %v", err)
	}
	t.Cleanup(func() { extracted.Cleanup() })
	return Config{Extracted: extracted, BaseEnv: os.Environ()}
}

// TestWindowsSpawnSmoke_CancelKillsEntireTree_NoOrphans is the real-OS
// smoke test for [test-execution]/"Cancel mid-run": spawn a real Python
// child (via the real Windows CreateProcess + Job Object path), confirm
// its grandchild is alive, Cancel(), and assert the WHOLE tree -- direct
// child and grandchild alike -- is gone, with the reader observing EOF
// (Done() closing) throughout.
func TestWindowsSpawnSmoke_CancelKillsEntireTree_NoOrphans(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real OS process-tree smoke test in -short mode")
	}
	pythonExe := findSmokeTestPython(t)
	dir := t.TempDir()
	writeSmokeManagePy(t, dir)
	cfg := smokeConfig(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	r, err := Spawn(ctx, pythonExe, dir, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}

	// Wait for run_start, proving real NDJSON bytes flowed through the
	// real OS pipe end-to-end.
	select {
	case ev := <-r.Events():
		if ev.Event != pyshim.EventRunStart {
			t.Fatalf("first event = %v, want run_start", ev.Event)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for run_start from the real spawned process")
	}

	// Wait for the grandchild.pid marker file, polling.
	markerPath := filepath.Join(dir, "grandchild.pid")
	var grandchildPID int
	deadline := time.Now().Add(15 * time.Second)
	for {
		data, err := os.ReadFile(markerPath)
		if err == nil {
			pid, perr := strconv.Atoi(strings.TrimSpace(string(data)))
			if perr == nil {
				grandchildPID = pid
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for grandchild.pid marker file")
		}
		time.Sleep(50 * time.Millisecond)
	}

	running, err := processStillRunning(grandchildPID)
	if err != nil {
		t.Fatalf("processStillRunning(grandchild) error = %v", err)
	}
	if !running {
		t.Fatalf("grandchild process %d was not running before cancel", grandchildPID)
	}

	if err := r.Cancel(); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}

	select {
	case <-r.Done():
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for Done() after Cancel()")
	}

	// Give the OS a brief grace period to finish tearing down the tree.
	deadline = time.Now().Add(10 * time.Second)
	for {
		running, err := processStillRunning(grandchildPID)
		if err != nil {
			t.Fatalf("processStillRunning(grandchild) error = %v", err)
		}
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("grandchild process %d is still running after Cancel(); Job Object did not kill the whole tree (orphan)", grandchildPID)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestWindowsSpawnSmoke_NaturalExitDeliversEOF proves the natural
// (non-cancelled) completion path: a real spawned process that exits on
// its own still yields a confirmed Done() signal in bounded time, i.e. the
// Go-side reader genuinely observes EOF once the real child exits -- the
// same mechanism [JD-1] exists to guarantee.
func TestWindowsSpawnSmoke_NaturalExitDeliversEOF(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real OS spawn smoke test in -short mode")
	}
	pythonExe := findSmokeTestPython(t)
	dir := t.TempDir()
	writeSmokeManagePyFastExit(t, dir)
	cfg := smokeConfig(t)

	r, err := Spawn(context.Background(), pythonExe, dir, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}

	select {
	case ev := <-r.Events():
		if ev.Event != pyshim.EventRunEnd {
			t.Fatalf("first event = %v, want run_end", ev.Event)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for run_end from the real spawned process")
	}

	select {
	case <-r.Done():
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for Done() after natural process exit -- reader never observed EOF")
	}
}
