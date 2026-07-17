//go:build linux

package runner

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
)

// Spawn starts a test-run child process on Linux (see design: Concurrency &
// cancellation): plain os/exec, with SysProcAttr.Setpgid set before exec so
// it is applied atomically by the fork/exec syscall itself (never a
// separate step, closing any race window); cmd.StdoutPipe/StderrPipe feed
// the shared Run engine's reader goroutines exactly as the Windows path
// does; cancellation signals the negative PID (process-group kill), which
// reaches every descendant the child spawned, not just the direct child.
func Spawn(ctx context.Context, pythonExe, dir string, cfg Config) (*Run, error) {
	cmd := exec.Command(pythonExe, cfg.Args()...)
	cmd.Dir = dir
	cmd.Env = cfg.Env()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("runner: stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("runner: stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("runner: start process: %w", err)
	}

	pid := cmd.Process.Pid
	cancelFn := func() error {
		return killProcessGroup(pid)
	}

	r := newRun(stdout, stderr, cancelFn, &linuxProcessHandle{cmd: cmd})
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

// linuxProcessHandle satisfies processHandle by reaping the child via
// cmd.Wait() when closed. Wait() is safe to call even after
// killProcessGroup has already killed the process -- it simply returns the
// (non-zero) exit state instead of blocking, and reaps the zombie either
// way. Closed only once the run reaches a terminal state (see Run.newRun),
// matching the same lifetime discipline used on Windows [JD-4].
type linuxProcessHandle struct {
	cmd *exec.Cmd
}

func (h *linuxProcessHandle) Close() error {
	_ = h.cmd.Wait()
	return nil
}
