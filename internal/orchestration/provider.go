// Package orchestration runs environment setup/teardown providers around a
// test run (mirroring internal/runner, which owns the test process itself).
// It defines the Provider interface plus no-op, command, and script
// implementations; providers are composed and sequenced by a Pipeline
// (added in a later slice -- see design: "Cancellation & teardown-exactly-
// once"). This package intentionally has no dependency on Docker, Compose,
// or any DB-specific types, so later providers (e.g. Docker Compose) can be
// added without changing the Provider interface.
package orchestration

import "context"

// Provider is one environment lifecycle step (e.g. "start a DB container",
// "run a migration script"). Setup runs before the test process spawns;
// Teardown runs after it finishes (or after setup/cancel aborts the run --
// see design: "Ordered setup, reverse teardown"). Both are context-aware so
// a Pipeline can cancel setup mid-flight and bound teardown with a timeout.
type Provider interface {
	// Name identifies the provider for logging and SetupReporter labels.
	Name() string
	// Setup prepares the environment. A non-nil error aborts the pipeline
	// before the test process spawns.
	Setup(ctx context.Context) error
	// Teardown releases whatever Setup acquired. It is only ever called for
	// a provider whose own Setup already succeeded (see design: "a failing
	// provider must self-clean its own partial work").
	Teardown(ctx context.Context) error
}

// NoopProvider is a placeholder Provider whose Setup and Teardown both
// return nil immediately with no side effects. It is useful as a default or
// as a stand-in in tests that need a Provider value without real behavior.
type NoopProvider struct {
	// NameStr is returned verbatim by Name().
	NameStr string
}

// Name returns NameStr.
func (p *NoopProvider) Name() string { return p.NameStr }

// Setup always returns nil.
func (p *NoopProvider) Setup(ctx context.Context) error { return nil }

// Teardown always returns nil.
func (p *NoopProvider) Teardown(ctx context.Context) error { return nil }
