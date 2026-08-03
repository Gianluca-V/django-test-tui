package main

import (
	"context"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/dbinstall"
	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// tcpWaitTarget returns the host/port of profile's first "tcp_wait"
// provider, if any -- the guided-install pre-flight reuses this as its
// detection target (design: "guided-db-install -- pre-flight, not a
// provider"; see internal/config.InstallConfig's own doc comment) rather
// than duplicating a connection descriptor in environment.install:
// DATABASE_URL/tcp_wait already declare exactly where the DB should be
// reachable. ok=false when the profile has no tcp_wait provider -- the
// guided-install prompt never guesses a target.
func tcpWaitTarget(profile environment.Profile) (host string, port int, ok bool) {
	for _, p := range profile.Providers {
		if p.Type == "tcp_wait" {
			return p.Host, p.Port, true
		}
	}
	return "", 0, false
}

// provisionsOwnDatabase reports whether the profile starts its own
// database server as part of setup -- currently, whether it has a
// "compose" provider. Such a profile is unreachable at pre-flight time BY
// DESIGN (the container has not been started yet), so an unreachable port
// says nothing about whether the machine needs a database installed.
//
// Only "compose" counts. A "command"/"script" provider may do anything at
// all, so it must not be read as a promise to provide a database; guessing
// there would suppress the prompt for users who genuinely need it.
func provisionsOwnDatabase(profile environment.Profile) bool {
	for _, p := range profile.Providers {
		if p.Type == "compose" {
			return true
		}
	}
	return false
}

// resolveDBInstallCommand computes the composition root's
// WithDBInstallPrompt argument: it returns "" (no prompt) unless ALL of
// the following hold (spec: guided-db-install/Guided Install Prompt):
//  1. install.Enabled is true ("Flag off -- no prompt")
//  2. profile has a tcp_wait provider to detect against (defensive miss
//     guard -- never guesses a target)
//  3. the profile does not provision its own database (see
//     provisionsOwnDatabase) -- a containerized profile is expected to be
//     unreachable before its compose provider runs
//  4. dbinstall.Detect (via dial) reports the target unreachable ("DB
//     present -- no prompt")
//  5. dbinstall.Command has a known recipe for (goos, install.Engine)
//
// goos is a parameter (rather than reading runtime.GOOS directly) so
// tests can exercise both supported per-OS command branches
// deterministically; main() passes runtime.GOOS. dial is
// dbinstall.Detect's own injectable seam, threaded through unchanged so
// tests never open a real socket.
func resolveDBInstallCommand(goos string, profile environment.Profile, install config.InstallConfig, dial dbinstall.Dialer) string {
	if !install.Enabled {
		return ""
	}

	host, port, ok := tcpWaitTarget(profile)
	if !ok {
		return ""
	}

	if provisionsOwnDatabase(profile) {
		// The profile brings its own DB up (Docker); installing a local
		// server would be the wrong answer to an expected-closed port.
		return ""
	}

	if dbinstall.Detect(context.Background(), host, port, dial) {
		// DB already reachable -- nothing to guide the user through.
		return ""
	}

	cmd, ok := dbinstall.Command(goos, dbinstall.Engine(install.Engine))
	if !ok {
		return ""
	}
	return cmd
}
