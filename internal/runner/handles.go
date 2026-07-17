package runner

// processHandle, jobHandle, and threadHandle are small interfaces abstracting
// the Windows process-creation primitives needed for the suspend->assign->
// resume choreography (see design: Concurrency & cancellation, Testability
// [JD-3]). Real implementations wrap Win32 handles (spawn_windows.go); these
// interfaces exist so the choreography itself can be unit tested against
// fakes with zero real OS calls.
//
// Linux's spawn path (os/exec + Setpgid) never uses these -- Job Objects and
// suspended-thread resume are Windows-only concepts.

// processHandle abstracts a retained Windows process handle
// (PROCESS_INFORMATION.hProcess).
type processHandle interface {
	Close() error
}

// jobHandle abstracts a Windows Job Object handle. Assign attaches a process
// to the job; because the job is created with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE, closing the job handle later kills the
// entire assigned process tree in one call.
type jobHandle interface {
	Assign(ph processHandle) error
	Close() error
}

// threadHandle abstracts a retained Windows primary-thread handle
// (PROCESS_INFORMATION.hThread). It exists separately from processHandle
// because ResumeThread operates on the thread handle, not the process
// handle -- without a dedicated fake for it, a fake-based test could never
// genuinely exercise the resume step.
type threadHandle interface {
	Resume() error
	Close() error
}
