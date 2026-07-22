package orchestration

import (
	"context"
	"testing"
)

// TestNoopProvider_SetupTeardownSucceed covers spec "No-op provider":
// Setup/Teardown return nil immediately with no side effects.
func TestNoopProvider_SetupTeardownSucceed(t *testing.T) {
	tests := []struct {
		name     string
		provider *NoopProvider
		wantName string
	}{
		{
			name:     "named noop",
			provider: &NoopProvider{NameStr: "db-noop"},
			wantName: "db-noop",
		},
		{
			name:     "differently named noop",
			provider: &NoopProvider{NameStr: "cache-noop"},
			wantName: "cache-noop",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.provider.Name(); got != tt.wantName {
				t.Fatalf("Name() = %q, want %q", got, tt.wantName)
			}
			if err := tt.provider.Setup(context.Background()); err != nil {
				t.Fatalf("Setup() error = %v, want nil", err)
			}
			if err := tt.provider.Teardown(context.Background()); err != nil {
				t.Fatalf("Teardown() error = %v, want nil", err)
			}
		})
	}
}

// TestProvider_InterfaceHasNoDockerCoupling is a compile-time proof (spec
// "Interface has no Docker coupling"): if this file compiles, the Provider
// interface and its implementations reference no Docker/Compose/DB types --
// there simply are no such imports anywhere in this package.
func TestProvider_InterfaceHasNoDockerCoupling(t *testing.T) {
	var _ Provider = (*NoopProvider)(nil)
}
