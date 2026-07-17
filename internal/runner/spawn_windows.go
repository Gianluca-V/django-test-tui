//go:build windows

package runner

import (
	"context"
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// windowsProcessHandle wraps a retained PROCESS_INFORMATION.hProcess and
// implements processHandle. Close is idempotent.
type windowsProcessHandle struct {
	h    windows.Handle
	once sync.Once
	err  error
}

func (p *windowsProcessHandle) Close() error {
	p.once.Do(func() { p.err = windows.CloseHandle(p.h) })
	return p.err
}

// windowsThreadHandle wraps a retained PROCESS_INFORMATION.hThread and
// implements threadHandle. Close is idempotent.
type windowsThreadHandle struct {
	h    windows.Handle
	once sync.Once
	err  error
}

func (t *windowsThreadHandle) Resume() error {
	_, err := windows.ResumeThread(t.h)
	return err
}

func (t *windowsThreadHandle) Close() error {
	t.once.Do(func() { t.err = windows.CloseHandle(t.h) })
	return t.err
}

// windowsJobHandle wraps a Job Object handle and implements jobHandle.
// Because the job is created with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE (see
// createKillOnCloseJob), closing it -- Close is idempotent -- kills every
// process still assigned to it in one call, which is exactly how
// cancellation is dispatched (see Spawn below).
type windowsJobHandle struct {
	h    windows.Handle
	once sync.Once
	err  error
}

// Assign attaches ph to the job. ph must be a *windowsProcessHandle --
// AssignProcessToJobObject needs the real Win32 handle, which only the
// concrete Windows implementation of processHandle carries.
func (j *windowsJobHandle) Assign(ph processHandle) error {
	wph, ok := ph.(*windowsProcessHandle)
	if !ok {
		return fmt.Errorf("runner: windows job assign: unsupported processHandle type %T", ph)
	}
	return windows.AssignProcessToJobObject(j.h, wph.h)
}

func (j *windowsJobHandle) Close() error {
	j.once.Do(func() { j.err = windows.CloseHandle(j.h) })
	return j.err
}

// createKillOnCloseJob creates a Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE via JOBOBJECT_EXTENDED_LIMIT_INFORMATION,
// so closing the returned handle alone kills the entire assigned process
// tree -- no separate TerminateJobObject call is needed for cancellation.
func createKillOnCloseJob() (*windowsJobHandle, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("runner: create job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(
		h,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("runner: set job object kill-on-close limit: %w", err)
	}
	return &windowsJobHandle{h: h}, nil
}

// newInheritableWritePipe creates one anonymous pipe for redirecting a
// child's stdout or stderr: the write handle is inheritable (passed to the
// child via STARTUPINFO); the read handle -- retained by the parent -- has
// its inherit flag explicitly cleared immediately, so it can never leak
// into a descendant process (a leaked inheritable read handle is not the
// EOF hazard here, but clearing it is the matching best practice next to
// the write-handle inheritance story).
func newInheritableWritePipe() (readHandle, writeHandle windows.Handle, err error) {
	sa := &windows.SecurityAttributes{
		Length:        uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		InheritHandle: 1,
	}
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, sa, 0); err != nil {
		return 0, 0, fmt.Errorf("runner: create pipe: %w", err)
	}
	if err := windows.SetHandleInformation(r, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
		windows.CloseHandle(r)
		windows.CloseHandle(w)
		return 0, 0, fmt.Errorf("runner: clear inherit flag on pipe read handle: %w", err)
	}
	return r, w, nil
}

// closeParentPipeCopies closes the parent's own copies of the pipe write
// handles passed to the child via STARTUPINFO.hStdOutput/hStdError.
//
// [JD-1]: Windows only delivers EOF to a pipe reader once EVERY write-end
// handle, in every process, has been closed -- the child's own copy
// closing on exit is not sufficient by itself (see
// eof_windows_test.go:TestWindowsPipeEOF_RequiresClosingEveryWriteHandleCopy
// for the underlying mechanism proof). Handle-inheritance clearing on the
// read side and this parent-side close are two independent, both-required
// halves of correct EOF delivery.
func closeParentPipeCopies(handles ...windows.Handle) error {
	for _, h := range handles {
		if err := windows.CloseHandle(h); err != nil {
			return fmt.Errorf("runner: close parent's own pipe write-handle copy: %w", err)
		}
	}
	return nil
}

// openNulForInherit opens the NUL device as an inheritable, readable
// handle for the child's stdin. STARTF_USESTDHANDLES requires all three
// standard handles to be valid; the shim never reads stdin.
func openNulForInherit() (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString("NUL")
	if err != nil {
		return 0, fmt.Errorf("runner: encode NUL device name: %w", err)
	}
	sa := &windows.SecurityAttributes{
		Length:        uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		InheritHandle: 1,
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, sa, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return 0, fmt.Errorf("runner: open NUL device: %w", err)
	}
	return h, nil
}

// buildEnvironmentBlock constructs a CREATE_UNICODE_ENVIRONMENT-compatible,
// double-NUL-terminated environment block from env (a "KEY=VALUE" slice).
func buildEnvironmentBlock(env []string) (*uint16, error) {
	var block []uint16
	for _, kv := range env {
		u, err := syscall.UTF16FromString(kv)
		if err != nil {
			return nil, fmt.Errorf("runner: encode environment entry %q: %w", kv, err)
		}
		// UTF16FromString already NUL-terminates kv; appending each
		// entry back-to-back naturally separates them by a single NUL.
		block = append(block, u...)
	}
	// The block itself must be double-NUL-terminated overall.
	block = append(block, 0)
	return &block[0], nil
}

// Spawn starts a test-run child process on Windows (see design: Concurrency
// & cancellation). os/exec cannot be used here: Go's process creation
// closes the child's primary thread handle once the process starts, making
// ResumeThread impossible against it, so Windows spawn calls CreateProcess
// directly via golang.org/x/sys/windows, retaining both the process and
// thread handles from PROCESS_INFORMATION.
//
// Sequence: create pipes (inheritable write ends, non-inheritable read
// ends) -> build the environment block and command line -> CreateProcess
// with CREATE_SUSPENDED -> close the parent's own pipe write-handle copies
// [JD-1] -> create the kill-on-close Job Object -> assign the (still
// suspended) process to the job, then resume its thread, closing the
// thread handle immediately after [JD-3][JD-4] -> hand the read ends to
// the shared Run engine.
func Spawn(ctx context.Context, pythonExe, dir string, cfg Config) (*Run, error) {
	stdoutRead, stdoutWrite, err := newInheritableWritePipe()
	if err != nil {
		return nil, err
	}
	stderrRead, stderrWrite, err := newInheritableWritePipe()
	if err != nil {
		windows.CloseHandle(stdoutRead)
		windows.CloseHandle(stdoutWrite)
		return nil, err
	}
	stdinRead, err := openNulForInherit()
	if err != nil {
		windows.CloseHandle(stdoutRead)
		windows.CloseHandle(stdoutWrite)
		windows.CloseHandle(stderrRead)
		windows.CloseHandle(stderrWrite)
		return nil, err
	}

	cleanupPipesOnFailure := func() {
		windows.CloseHandle(stdoutRead)
		windows.CloseHandle(stderrRead)
		windows.CloseHandle(stdinRead)
	}

	envBlock, err := buildEnvironmentBlock(cfg.Env())
	if err != nil {
		windows.CloseHandle(stdoutWrite)
		windows.CloseHandle(stderrWrite)
		cleanupPipesOnFailure()
		return nil, err
	}

	appName, err := windows.UTF16PtrFromString(pythonExe)
	if err != nil {
		windows.CloseHandle(stdoutWrite)
		windows.CloseHandle(stderrWrite)
		cleanupPipesOnFailure()
		return nil, fmt.Errorf("runner: encode interpreter path: %w", err)
	}
	cmdLine := windows.ComposeCommandLine(append([]string{pythonExe}, cfg.Args()...))
	cmdLinePtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		windows.CloseHandle(stdoutWrite)
		windows.CloseHandle(stderrWrite)
		cleanupPipesOnFailure()
		return nil, fmt.Errorf("runner: encode command line: %w", err)
	}
	dirPtr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		windows.CloseHandle(stdoutWrite)
		windows.CloseHandle(stderrWrite)
		cleanupPipesOnFailure()
		return nil, fmt.Errorf("runner: encode working directory: %w", err)
	}

	si := &windows.StartupInfo{
		Flags:     windows.STARTF_USESTDHANDLES,
		StdInput:  stdinRead,
		StdOutput: stdoutWrite,
		StdErr:    stderrWrite,
	}
	si.Cb = uint32(unsafe.Sizeof(*si))
	pi := &windows.ProcessInformation{}

	creationFlags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)

	err = windows.CreateProcess(appName, cmdLinePtr, nil, nil, true, creationFlags, envBlock, dirPtr, si, pi)
	if err != nil {
		windows.CloseHandle(stdoutWrite)
		windows.CloseHandle(stderrWrite)
		cleanupPipesOnFailure()
		return nil, fmt.Errorf("runner: create process: %w", err)
	}

	// [JD-1]: the parent MUST close its own copies of the pipe write
	// handles now that the child has its own (inherited) copies -- EOF is
	// only delivered once every write-end handle everywhere is closed.
	if err := closeParentPipeCopies(stdoutWrite, stderrWrite); err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
		cleanupPipesOnFailure()
		return nil, err
	}
	// The parent never reads from the child's stdin; its own inheritable
	// copy of the NUL handle is no longer needed either.
	windows.CloseHandle(stdinRead)

	jh, err := createKillOnCloseJob()
	if err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
		cleanupPipesOnFailure()
		return nil, err
	}

	ph := &windowsProcessHandle{h: pi.Process}
	th := &windowsThreadHandle{h: pi.Thread}

	if err := assignAndResume(ph, jh, th); err != nil {
		jh.Close() // kills the (still-suspended-or-partially-started) process too.
		ph.Close()
		cleanupPipesOnFailure()
		return nil, err
	}

	stdout := os.NewFile(uintptr(stdoutRead), "runner-stdout")
	stderr := os.NewFile(uintptr(stderrRead), "runner-stderr")

	cancelFn := func() error {
		// Closing the job handle alone kills every process still
		// assigned to it (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE).
		return jh.Close()
	}

	r := newRun(stdout, stderr, cancelFn, &windowsSpawnedProcess{proc: ph, job: jh})
	r.WatchContext(ctx)
	return r, nil
}

// windowsSpawnedProcess closes both the retained process handle and the
// Job Object handle at the run's terminal state [JD-4]. If Cancel() already
// closed the job handle, this is a no-op for it (windowsJobHandle.Close is
// idempotent) -- so a naturally-completed run still releases the job
// handle even if Cancel was never called, and a cancelled run never
// double-kills.
type windowsSpawnedProcess struct {
	proc *windowsProcessHandle
	job  *windowsJobHandle
}

func (w *windowsSpawnedProcess) Close() error {
	procErr := w.proc.Close()
	jobErr := w.job.Close()
	if procErr != nil {
		return procErr
	}
	return jobErr
}
