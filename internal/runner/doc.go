// Package runner spawns and cancels the Django test-run child process,
// bridging its stdout (NDJSON, decoded via internal/pyshim.Decoder) into a
// pyshim.Event channel and its raw stderr into a bounded ring buffer for
// the failure-signature heuristic. Spawn is implemented per OS behind one
// common signature (see spawn_windows.go / spawn_linux.go); everything
// else -- the reader/cancel engine (run.go), the suspend->assign->resume
// choreography and its processHandle/jobHandle/threadHandle interfaces
// (choreography.go, handles.go), and argv/env assembly (config.go) -- is
// OS-agnostic and unit-tested with fakes.
//
// The text-output fallback parser (for when the NDJSON stream can't be
// trusted -- see design: "Fallback triggers") is not yet implemented; it
// lands in a later phase.
package runner
