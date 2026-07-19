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

// writeSmokeManagePyGrandchildSurvivesNaturalExit writes a manage.py whose
// direct-child process exits naturally (no Cancel()) immediately after
// emitting run_end, while a grandchild it spawned keeps running for 120s.
// The grandchild is started via plain subprocess.Popen with no stdout
// redirection, so it INHERITS the direct child's fd1 -- the same pipe
// write-end the Go side reads from -- exercising hypothesis #1: a
// grandchild-held copy of the pipe write-end can outlive the direct child
// and keep the OS-level pipe from reaching EOF.
func writeSmokeManagePyGrandchildSurvivesNaturalExit(t *testing.T, dir string) {
	t.Helper()
	const script = `import json, os, subprocess, sys

def emit(event, **fields):
    payload = {"v": 1, "event": event, "ts": 0, "run_id": "smoke"}
    payload.update(fields)
    print(json.dumps(payload), flush=True)

def main():
    emit("run_start")
    child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(120)"])
    marker = os.path.join(os.path.dirname(os.path.abspath(__file__)), "grandchild.pid")
    with open(marker, "w") as f:
        f.write(str(child.pid))
    emit("run_end", passed=1)
    # Direct child returns/exits naturally here -- the grandchild above is
    # left running, still holding its inherited copy of the stdout pipe
    # write-end open.

if __name__ == "__main__":
    main()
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

// TestLinuxSpawnSmoke_GrandchildSurvivesNaturalExit_StillDeliversDone is the
// real-OS empirical test for hypothesis #1 (see design: "EOF completion
// authority"): a grandchild inherits the direct child's stdout write-end fd
// (default subprocess.Popen behavior, no redirection) and keeps it open
// after the direct child exits naturally (no Cancel()). Neither existing
// smoke test covers this combination --
// TestLinuxSpawnSmoke_CancelKillsEntireTree_NoOrphans only exercises a
// surviving grandchild under Cancel() (which SIGKILLs the whole group
// anyway), and TestLinuxSpawnSmoke_NaturalExitDeliversEOF has no subprocess
// children at all. If the grandchild's held copy of the pipe write-end
// blocks the OS-level pipe from ever reaching EOF, Done() will not resolve
// within the bounded assertion window below even though run_end already
// arrived -- proving (or disproving) hypothesis #1 against a real Linux
// kernel.
func TestLinuxSpawnSmoke_GrandchildSurvivesNaturalExit_StillDeliversDone(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real OS spawn smoke test in -short mode")
	}
	// Override the production drain grace with a short, deterministic value:
	// this exercises the completion watcher's force-close path explicitly and
	// keeps Done() resolution fast once the direct child has exited. Run-end is
	// consumed below before Done() is awaited, so a short grace cannot truncate
	// the events this test relies on.
	defer setLinuxDrainGraceForTest(20 * time.Millisecond)()
	pythonExe := findSmokeTestPython(t)
	dir := t.TempDir()
	writeSmokeManagePyGrandchildSurvivesNaturalExit(t, dir)
	cfg := smokeConfig(t)

	r, err := Spawn(context.Background(), pythonExe, dir, cfg)
	if err != nil {
		t.Fatalf("Spawn() error = %v", err)
	}

	markerPath := filepath.Join(dir, "grandchild.pid")
	var grandchildPID int
	t.Cleanup(func() {
		if grandchildPID == 0 {
			data, err := os.ReadFile(markerPath)
			if err != nil {
				return
			}
			pid, perr := strconv.Atoi(strings.TrimSpace(string(data)))
			if perr != nil {
				return
			}
			grandchildPID = pid
		}
		// Best-effort: the direct child never Cancel()s (no process-group
		// kill happens on the natural-exit path), so the grandchild must be
		// reaped explicitly or it leaks past this test's lifetime.
		_ = syscall.Kill(grandchildPID, syscall.SIGKILL)
	})

	sawRunEnd := false
	for ev := range r.Events() {
		if ev.Event == pyshim.EventRunEnd {
			sawRunEnd = true
			break
		}
	}
	if !sawRunEnd {
		t.Fatalf("never observed run_end from the real spawned process")
	}

	deadline := time.Now().Add(15 * time.Second)
	for {
		data, err := os.ReadFile(markerPath)
		if err == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil {
				grandchildPID = pid
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for grandchild.pid marker file")
		}
		time.Sleep(50 * time.Millisecond)
	}

	select {
	case <-r.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for Done() after natural direct-child exit with a surviving grandchild holding the stdout pipe write-end open (hypothesis #1)")
	}
}
