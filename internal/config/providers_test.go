package config

import (
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/orchestration"
)

// TestBuildProviders_OrdersAndTypesMatchProfile proves the spec-to-
// Provider factory mapping (tasks: PR3, "config->providers builder
// produces correctly-typed orchestration providers with fields
// threaded"): a profile's ordered provider-name list resolves to
// concretely-typed orchestration.Provider values, in profile order, with
// every field threaded through from the ProviderSpec.
func TestBuildProviders_OrdersAndTypesMatchProfile(t *testing.T) {
	specs := []ProviderSpec{
		{
			Name:     "migrate",
			Type:     "command",
			Setup:    "python manage.py migrate",
			Teardown: "python manage.py flush --noinput",
			Dir:      "/proj",
			Timeout:  "30s",
			Env:      []string{"DJANGO_ENV=test"},
		},
		{
			Name:  "seed",
			Type:  "script",
			Kind:  "bash",
			Setup: "scripts/seed.sh",
			Dir:   "/proj",
		},
		{
			Name: "noop-step",
			Type: "noop",
		},
	}
	profile := ProfileSpec{
		Name:      "dev",
		Providers: []string{"migrate", "seed", "noop-step"},
	}

	got, err := BuildProviders(profile, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3", len(got))
	}

	cmdProv, ok := got[0].(*orchestration.CommandProvider)
	if !ok {
		t.Fatalf("got[0] type = %T, want *orchestration.CommandProvider", got[0])
	}
	if cmdProv.Name() != "migrate" {
		t.Errorf("got[0].Name() = %q, want %q", cmdProv.Name(), "migrate")
	}
	if cmdProv.SetupCmd != "python manage.py migrate" {
		t.Errorf("SetupCmd = %q", cmdProv.SetupCmd)
	}
	if cmdProv.TeardownCmd != "python manage.py flush --noinput" {
		t.Errorf("TeardownCmd = %q", cmdProv.TeardownCmd)
	}
	if cmdProv.Dir != "/proj" {
		t.Errorf("Dir = %q, want %q", cmdProv.Dir, "/proj")
	}
	if cmdProv.Timeout != 30*time.Second {
		t.Errorf("Timeout = %v, want 30s", cmdProv.Timeout)
	}
	if len(cmdProv.Env) != 1 || cmdProv.Env[0] != "DJANGO_ENV=test" {
		t.Errorf("Env = %v, want [DJANGO_ENV=test]", cmdProv.Env)
	}

	scriptProv, ok := got[1].(*orchestration.ScriptProvider)
	if !ok {
		t.Fatalf("got[1] type = %T, want *orchestration.ScriptProvider", got[1])
	}
	if scriptProv.Name() != "seed" {
		t.Errorf("got[1].Name() = %q, want %q", scriptProv.Name(), "seed")
	}
	if scriptProv.SetupScript != "scripts/seed.sh" {
		t.Errorf("SetupScript = %q", scriptProv.SetupScript)
	}
	if scriptProv.Kind != orchestration.ScriptKindBash {
		t.Errorf("Kind = %q, want %q", scriptProv.Kind, orchestration.ScriptKindBash)
	}

	noopProv, ok := got[2].(*orchestration.NoopProvider)
	if !ok {
		t.Fatalf("got[2] type = %T, want *orchestration.NoopProvider", got[2])
	}
	if noopProv.Name() != "noop-step" {
		t.Errorf("got[2].Name() = %q, want %q", noopProv.Name(), "noop-step")
	}
}

// TestBuildProviders_EmptyProfileReturnsNoProviders triangulates the
// zero-provider case (design: "when a profile has zero providers,
// cmd/runner returns runner.Spawn directly").
func TestBuildProviders_EmptyProfileReturnsNoProviders(t *testing.T) {
	got, err := BuildProviders(ProfileSpec{Name: "dev"}, nil)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	if len(got) != 0 {
		t.Errorf("len(got) = %d, want 0", len(got))
	}
}

// TestBuildProviders_UnresolvedTimeoutIsZero triangulates a provider with
// no Timeout field set -- CommandProvider.Timeout must be the zero value
// (no timeout), not an error, since ProviderSpec.Timeout is optional.
func TestBuildProviders_UnresolvedTimeoutIsZero(t *testing.T) {
	specs := []ProviderSpec{
		{Name: "migrate", Type: "command", Setup: "python manage.py migrate"},
	}
	got, err := BuildProviders(ProfileSpec{Providers: []string{"migrate"}}, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	cmdProv := got[0].(*orchestration.CommandProvider)
	if cmdProv.Timeout != 0 {
		t.Errorf("Timeout = %v, want 0", cmdProv.Timeout)
	}
}

// TestBuildProviders_UnknownProviderReferenceErrors proves BuildProviders
// itself fails fast on an unresolved reference, independent of
// EnvironmentConfig.Validate (defense in depth: callers that construct
// ProfileSpec/ProviderSpec values directly, bypassing YAML parsing, still
// get a safe error instead of a nil-pointer/panicking Provider).
func TestBuildProviders_UnknownProviderReferenceErrors(t *testing.T) {
	_, err := BuildProviders(ProfileSpec{Providers: []string{"missing"}}, nil)
	if err == nil {
		t.Fatal("BuildProviders() error = nil, want error for unresolved provider reference")
	}
}
