//go:build linux

package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// findSmokeTestPython locates a real Python interpreter for the OS smoke
// tests, skipping (not failing) if none is available.
func findSmokeTestPython(t *testing.T) string {
	t.Helper()
	for _, candidate := range []string{"python3", "python"} {
		if p, err := exec.LookPath(candidate); err == nil {
			return p
		}
	}
	t.Skip("no python interpreter found on PATH; skipping real OS spawn smoke test")
	return ""
}

// processStillRunning reports whether pid still refers to a live process,
// used to assert "no orphans" after a process-group kill. Sending signal 0
// performs no actual signal delivery -- it only checks existence/
// permission, per kill(2).
func processStillRunning(pid int) (bool, error) {
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true, nil
	}
	if err == syscall.ESRCH {
		return false, nil
	}
	// EPERM would mean it exists but we lack permission -- treat as
	// running, since that's still not "gone".
	if err == syscall.EPERM {
		return true, nil
	}
	return false, err
}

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

// TestLinuxSpawnSmoke_CancelKillsEntireTree_NoOrphans is the real-OS smoke
// test for [test-execution]/"Cancel mid-run" on Linux: spawn a real Python
// child under its own process group (Setpgid), confirm its grandchild is
// alive, Cancel(), and assert the WHOLE tree is gone -- proving the
// negative-PID SIGKILL reaches every process in the group, not just the
// direct child.
func TestLinuxSpawnSmoke_CancelKillsEntireTree_NoOrphans(t *testing.T) {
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

	select {
	case ev := <-r.Events():
		if ev.Event != pyshim.EventRunStart {
			t.Fatalf("first event = %v, want run_start", ev.Event)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for run_start from the real spawned process")
	}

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
			t.Fatalf("grandchild process %d is still running after Cancel(); process-group kill did not reach the whole tree (orphan)", grandchildPID)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestLinuxSpawnSmoke_NaturalExitDeliversEOF proves a real spawned process
// that exits on its own still yields a confirmed Done() signal in bounded
// time.
func TestLinuxSpawnSmoke_NaturalExitDeliversEOF(t *testing.T) {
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
