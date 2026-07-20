package ui

import "time"

// teatest WaitFor / WaitFinished timeouts for the UI end-to-end tests.
//
// These are deliberately generous. teatest polls the program's output until
// the condition matches, so on a healthy run WaitFor returns as soon as the
// expected frame is rendered and the ceiling costs nothing. The ceiling only
// matters under heavy parallel load (e.g. the CI `linux-smoke` job running the
// whole suite under `-race`, where CPU contention can starve a teatest
// program's goroutine for well over a second). A tight 2s ceiling made these
// tests flaky under that contention without catching any real defect -- the
// behavioural assertions live in the test bodies, not in the timeout. Keep
// these high enough to be load-tolerant.
const (
	e2eWaitTimeout  = 10 * time.Second
	e2eFinalTimeout = 10 * time.Second
)
