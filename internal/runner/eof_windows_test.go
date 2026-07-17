//go:build windows

package runner

import (
	"io"
	"os"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestWindowsPipeEOF_RequiresClosingEveryWriteHandleCopy is the JD-1
// regression test. It uses real anonymous-pipe primitives (CreatePipe,
// DuplicateHandle, CloseHandle) -- but crucially spawns NO real child
// process -- to prove the exact mechanism spawn_windows.go depends on:
// a Go-side reader does NOT observe EOF until EVERY write-end handle,
// across every process, has been closed. Closing only one copy (e.g. only
// the child's, on process exit) is not enough if another copy (the
// parent's own, per STARTUPINFO.hStdOutput/hStdError) is left open --
// which is exactly why spawn_windows.go must close its own copies
// immediately after CreateProcess succeeds.
func TestWindowsPipeEOF_RequiresClosingEveryWriteHandleCopy(t *testing.T) {
	sa := &windows.SecurityAttributes{
		Length:        uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		InheritHandle: 1,
	}
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, sa, 0); err != nil {
		t.Fatalf("CreatePipe() error = %v", err)
	}

	// Simulate a second, independent copy of the write end -- standing in
	// for the copy a child process (or a grandchild it spawns) would
	// inherit. The underlying pipe object doesn't care which process
	// holds a handle; a duplicate within this process is a faithful
	// stand-in for that inherited copy.
	curProc, err := windows.GetCurrentProcess()
	if err != nil {
		t.Fatalf("GetCurrentProcess() error = %v", err)
	}
	var childCopy windows.Handle
	if err := windows.DuplicateHandle(curProc, w, curProc, &childCopy, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		t.Fatalf("DuplicateHandle() error = %v", err)
	}

	readFile := os.NewFile(uintptr(r), "jd1-read")
	defer readFile.Close()

	readDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 16)
		_, rerr := readFile.Read(buf)
		readDone <- rerr
	}()

	// Close ONLY the parent's own copy (w). childCopy -- standing in for
	// a handle the child (or a grandchild it spawned) still holds --
	// remains open.
	if err := windows.CloseHandle(w); err != nil {
		t.Fatalf("CloseHandle(w) error = %v", err)
	}

	select {
	case rerr := <-readDone:
		t.Fatalf("reader observed EOF/err=%v after closing only the parent's own copy; want it still blocked (childCopy still open)", rerr)
	case <-time.After(300 * time.Millisecond):
		// Expected: still blocked, because childCopy is still open.
	}

	// Now close the remaining copy -- simulating the child process
	// actually exiting (which closes its inherited copy). EOF must now
	// be observed.
	if err := windows.CloseHandle(childCopy); err != nil {
		t.Fatalf("CloseHandle(childCopy) error = %v", err)
	}

	select {
	case rerr := <-readDone:
		if rerr != io.EOF {
			t.Fatalf("reader error after closing every write-end copy = %v, want io.EOF", rerr)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for EOF after closing every write-end handle copy")
	}
}

// TestCloseParentPipeCopies_ActuallyClosesEveryGivenHandle exercises the
// production closeParentPipeCopies helper directly (still no CreateProcess)
// against real pipe handles, proving it closes exactly the handles it is
// given.
func TestCloseParentPipeCopies_ActuallyClosesEveryGivenHandle(t *testing.T) {
	sa := &windows.SecurityAttributes{
		Length:        uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		InheritHandle: 1,
	}
	var r1, w1, r2, w2 windows.Handle
	if err := windows.CreatePipe(&r1, &w1, sa, 0); err != nil {
		t.Fatalf("CreatePipe() error = %v", err)
	}
	if err := windows.CreatePipe(&r2, &w2, sa, 0); err != nil {
		t.Fatalf("CreatePipe() error = %v", err)
	}
	defer windows.CloseHandle(r1)
	defer windows.CloseHandle(r2)

	if err := closeParentPipeCopies(w1, w2); err != nil {
		t.Fatalf("closeParentPipeCopies() error = %v, want nil", err)
	}

	// A handle that was actually closed can no longer be closed again --
	// use that as proof of closure rather than relying on internal state.
	if err := windows.CloseHandle(w1); err == nil {
		t.Fatalf("w1 was not actually closed by closeParentPipeCopies (double-close unexpectedly succeeded)")
	}
	if err := windows.CloseHandle(w2); err == nil {
		t.Fatalf("w2 was not actually closed by closeParentPipeCopies (double-close unexpectedly succeeded)")
	}
}
