package runner

import "fmt"

// assignAndResume performs the suspend->assign->resume choreography used by
// the Windows spawn path (see design: Concurrency & cancellation): the child
// process is already created suspended (CREATE_SUSPENDED); this function
// assigns it to its Job Object BEFORE resuming its primary thread, closing
// the race where an early grandchild could spawn and escape the job before
// assignment.
//
// [JD-4]: the thread handle is never needed again once resumed, so it is
// closed here -- on both the success path and every failure path -- rather
// than retained for the life of the run. The process handle is
// intentionally NEVER closed by this function: its lifetime extends to the
// run's terminal state (run_end / cancel / incomplete / fallback), owned by
// the caller.
func assignAndResume(ph processHandle, jh jobHandle, th threadHandle) error {
	if err := jh.Assign(ph); err != nil {
		th.Close()
		return fmt.Errorf("runner: assign process to job object: %w", err)
	}
	if err := th.Resume(); err != nil {
		th.Close()
		return fmt.Errorf("runner: resume suspended thread: %w", err)
	}
	if err := th.Close(); err != nil {
		return fmt.Errorf("runner: close thread handle after resume: %w", err)
	}
	return nil
}
