// Package pyshim holds the embedded Python test-runner shim: NDJSON event
// types and a strict, versioned line decoder (Decoder), an embed.FS of the
// Python shim source extracted per-run under a randomized package name
// (Extract), a PYTHONPATH assembly helper (BuildPYTHONPATH), and an
// OutputCollector that reassembles chunked stdout/stderr events back into
// full per-test output.
//
// This package never spawns a process -- Decoder operates on any
// io.Reader. Process spawning and cancellation live in internal/runner
// (PR1b).
package pyshim
