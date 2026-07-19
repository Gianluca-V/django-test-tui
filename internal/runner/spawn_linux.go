//go:build linux

package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// linuxDrainGrace is the short grace period the completion watcher (see
// linuxProcessHandle.watchCompletion) waits after the direct child exits
// before force-closing the parent's own copies of the pipe read ends (see
// design: "EOF completion authority" / hypothesis #1). It exists so a
// grandchild that is still flushing near-simultaneous output gets a brief
// window before its held copy of the write end is orphaned by the forced
// close -- without it, a fast-exiting grandchild's tail output could be
// truncated. It is a package-level var (mirrors trigger.go's
// fallbackStartupTimeout pattern) so tests can shrink it via
// setLinuxDrainGraceForTest instead of waiting out a real production grace
// window.
var (
	linuxDrainGraceMu sync.Mutex
	linuxDrainGrace   = 150 * time.Millisecond
)

func currentLinuxDrainGrace() time.Duration {
	linuxDrainGraceMu.Lock()
	defer linuxDrainGraceMu.Unlock()
	return linuxDrainGrace
}

// setLinuxDrainGraceForTest overrides linuxDrainGrace for the duration of a
// test; the returned func restores the previous value.
func setLinuxDrainGraceForTest(d time.Duration) func() {
	linuxDrainGraceMu.Lock()
	prev := linuxDrainGrace
	linuxDrainGrace = d
	linuxDrainGraceMu.Unlock()
	return func() {
		linuxDrainGraceMu.Lock()
		linuxDrainGrace = prev
		linuxDrainGraceMu.Unlock()
	}
}

// Spawn starts a test-run child process on Linux (see design: Concurrency &
// cancellation): plain os/exec, with SysProcAttr.Setpgid set before exec so
// it is applied atomically by the fork/exec syscall itself (never a
// separate step, closing any race window); cancellation signals the
// negative PID (process-group kill), which reaches every descendant the
// child spawned, not just the direct child.
//
// Unlike a plain cmd.StdoutPipe()/StderrPipe(), the stdout/stderr pipes are
// created explicitly via os.Pipe() (see design: "EOF completion authority" /
// hypothesis #1). This exists to survive a grandchild that inherits a copy
// of the write-end fd (e.g. a subprocess.Popen call with no stdout
// redirection) and keeps it open after the direct child exits naturally:
// the OS-level pipe would then never reach EOF on its own, since a live fd
// copy still references the write end, and the reader goroutines in run.go
// would block forever. Two things fix this:
//  1. Right after cmd.Start(), the parent closes its OWN copies of the
//     write ends (mirrors the Windows JD-1 fix) -- without this step, even
//     the no-grandchild case would never see EOF, since the parent process
//     itself would still hold a write-end fd open.
//  2. A completion-watcher goroutine (linuxProcessHandle.watchCompletion)
//     owns the single cmd.Wait() call and treats the DIRECT child's exit as
//     authoritative, not full OS-level EOF -- a reparented grandchild never
//     blocks Wait(). After the direct child exits, it waits
//     linuxDrainGrace then force-closes the parent's own copies of the pipe
//     read ends; closing an *os.File mid-Read unblocks a blocked reader via
//     the runtime poller, driving the existing EOF path.
//
// In the ordinary case (no grandchild holding the pipe), the child's own
// write-end copies close at process exit exactly as before, so the readers
// observe real OS-level EOF immediately -- the watcher's later forced close
// is a harmless no-op on an already-closed file, and Done() timing is
// unaffected (see linuxProcessHandle.Close()).
func Spawn(ctx context.Context, pythonExe, dir string, cfg Config) (*Run, error) {
	cmd := exec.Command(pythonExe, cfg.Args()...)
	cmd.Dir = dir
	cmd.Env = cfg.Env()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("runner: stdout pipe: %w", err)
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		stdoutRead.Close()
		stdoutWrite.Close()
		return nil, fmt.Errorf("runner: stderr pipe: %w", err)
	}
	cmd.Stdout = stdoutWrite
	cmd.Stderr = stderrWrite

	if err := cmd.Start(); err != nil {
		stdoutRead.Close()
		stdoutWrite.Close()
		stderrRead.Close()
		stderrWrite.Close()
		return nil, fmt.Errorf("runner: start process: %w", err)
	}

	// [Linux EOF-robustness, JD-1 mirror]: close the parent's own copies of
	// the write ends now that the child has them via fork/exec -- see
	// Spawn's doc comment, point 1.
	stdoutWrite.Close()
	stderrWrite.Close()

	pid := cmd.Process.Pid
	cancelFn := func() error {
		return killProcessGroup(pid)
	}

	ph := &linuxProcessHandle{cmd: cmd, waited: make(chan struct{})}
	go ph.watchCompletion(stdoutRead, stderrRead)

	r := newRun(stdoutRead, stderrRead, cancelFn, ph)
	r.WatchContext(ctx)
	return r, nil
}

// killProcessGroup sends SIGKILL to the negative PID, i.e. the whole
// process group created by SysProcAttr.Setpgid -- this is the Linux
// equivalent of closing a Windows Job Object handle: it reaches every
// process in the tree the child spawned, not just the direct child.
func killProcessGroup(pid int) error {
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		return fmt.Errorf("runner: kill process group %d: %w", pid, err)
	}
	return nil
}

// linuxProcessHandle satisfies processHandle. It owns the single
// cmd.Wait() call for this process via watchCompletion (started by Spawn),
// and additionally force-closes the parent's copies of the pipe read ends
// after a short drain grace once the direct child exits -- see Spawn's doc
// comment for why (hypothesis #1: a grandchild-held write-end copy can
// outlive the direct child).
type linuxProcessHandle struct {
	cmd *exec.Cmd

	// waited closes the moment cmd.Wait() returns (the process has been
	// reaped -- [JD-4] terminal-reap discipline). Close() blocks on this
	// alone, deliberately NOT on the drain-grace/forced-close step below,
	// so Done() timing on the ordinary (no-grandchild) path stays
	// unaffected: by the time Close() is invoked, the reader goroutines
	// have already exited (that's what unblocks Run's wg.Wait()), which on
	// the ordinary path happens via real OS-level EOF at or before process
	// exit -- well before any drain-grace concern applies.
	waited chan struct{}
}

// watchCompletion is started once per Spawn call and owns the single
// cmd.Wait() for this process. The direct child's exit is authoritative:
// a reparented grandchild (which may still hold a copy of the pipe
// write-end fd) never blocks Wait(). After the direct child exits, it
// signals waited (reap complete) immediately, then -- independently, never
// blocking Close()/Done() -- waits linuxDrainGrace and force-closes the
// parent's own copies of the pipe read ends. Closing an *os.File mid-Read
// unblocks a blocked reader goroutine via the runtime poller, surfacing as
// a read error that the reader goroutines in run.go already treat as
// stream-end, driving the existing EOF path -> wg.Wait() -> Done(). In the
// ordinary case the readers have already closed these same files
// themselves (real EOF), so this is a harmless no-op double-close.
func (h *linuxProcessHandle) watchCompletion(stdoutRead, stderrRead *os.File) {
	_ = h.cmd.Wait()
	close(h.waited)

	time.Sleep(currentLinuxDrainGrace())
	stdoutRead.Close()
	stderrRead.Close()
}

// Close blocks until the completion watcher above has observed the direct
// child's exit and reaped it ([JD-4]) -- it no longer calls Wait() itself
// (watchCompletion owns the single call). Closed only once the run reaches
// a terminal state (see Run.newRun), matching the same lifetime discipline
// used on Windows [JD-4].
func (h *linuxProcessHandle) Close() error {
	<-h.waited
	return nil
}
