package main

import (
	"reflect"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/orchestration"
)

// TestBuildProviders_NoProviders_ReturnsNil covers the non-regression fast
// path: a profile with no providers must build to an empty/nil provider
// list, so Start's own len(providers)==0 branch takes the plain
// runner.Spawn path (design: "when a profile has zero providers, cmd/runner
// returns runner.Spawn directly").
func TestBuildProviders_NoProviders_ReturnsNil(t *testing.T) {
	got, err := buildProviders(environment.Profile{})
	if err != nil {
		t.Fatalf("buildProviders() error = %v, want nil", err)
	}
	if len(got) != 0 {
		t.Fatalf("buildProviders() = %v, want empty/nil", got)
	}
}

// TestBuildProviders_BuildsTypedProvidersInOrder proves buildProviders
// CALLS config.BuildProviders (the PR3 factory) rather than reimplementing
// it: a profile carrying already-resolved config.ProviderSpec values (as
// environment.LoadProfiles produces) must build to concretely-typed
// orchestration.Provider values, in profile order.
func TestBuildProviders_BuildsTypedProvidersInOrder(t *testing.T) {
	profile := environment.Profile{
		Name: "dev",
		Providers: []config.ProviderSpec{
			{Name: "a", Type: "noop"},
			{Name: "b", Type: "command", Setup: "echo hi"},
		},
	}

	got, err := buildProviders(profile)
	if err != nil {
		t.Fatalf("buildProviders() error = %v, want nil", err)
	}
	if len(got) != 2 {
		t.Fatalf("buildProviders() len = %d, want 2", len(got))
	}
	if _, ok := got[0].(*orchestration.NoopProvider); !ok {
		t.Fatalf("buildProviders()[0] = %T, want *orchestration.NoopProvider", got[0])
	}
	if got[0].Name() != "a" {
		t.Fatalf("buildProviders()[0].Name() = %q, want %q", got[0].Name(), "a")
	}
	cp, ok := got[1].(*orchestration.CommandProvider)
	if !ok {
		t.Fatalf("buildProviders()[1] = %T, want *orchestration.CommandProvider", got[1])
	}
	if cp.Name() != "b" || cp.SetupCmd != "echo hi" {
		t.Fatalf("buildProviders()[1] = %+v, want Name=b SetupCmd=%q", cp, "echo hi")
	}
}

// TestBuildProviders_UnknownProviderType_PropagatesError proves buildProviders
// surfaces config.BuildProviders' own validation error rather than
// swallowing it.
func TestBuildProviders_UnknownProviderType_PropagatesError(t *testing.T) {
	profile := environment.Profile{
		Name: "dev",
		Providers: []config.ProviderSpec{
			{Name: "a", Type: "docker"},
		},
	}

	if _, err := buildProviders(profile); err == nil {
		t.Fatal("buildProviders() error = nil, want an error for an unknown provider type")
	}
}

// TestResolveDefaultEnvProfile_NoProfiles_ReturnsZeroValue covers the
// non-regression fast path at profile-selection time: an empty
// environment.profiles list (or its absence) resolves to the zero-value
// Profile -- no providers, no interpreter/settings override -- exactly the
// pre-Phase-3b behavior. The named-profile picker (2+ profiles) is PR5
// scope; PR4 auto-selects non-interactively.
func TestResolveDefaultEnvProfile_NoProfiles_ReturnsZeroValue(t *testing.T) {
	got := resolveDefaultEnvProfile(nil)
	if !reflect.DeepEqual(got, environment.Profile{}) {
		t.Fatalf("resolveDefaultEnvProfile(nil) = %+v, want the zero value", got)
	}
}

// TestResolveDefaultEnvProfile_SingleProfile_AutoSelects covers the
// single-profile fast path (spec: profile-picker-ui, "Single profile
// configured").
func TestResolveDefaultEnvProfile_SingleProfile_AutoSelects(t *testing.T) {
	profiles := []environment.Profile{{Name: "dev"}}

	got := resolveDefaultEnvProfile(profiles)
	if got.Name != "dev" {
		t.Fatalf("resolveDefaultEnvProfile() = %+v, want the single profile auto-selected", got)
	}
}

// TestResolveDefaultEnvProfile_MultipleProfiles_PicksFirstUntilPickerLands
// documents PR4's interim behavior for 2+ profiles: since the picker UI is
// PR5 scope, PR4 non-interactively picks the first configured profile.
func TestResolveDefaultEnvProfile_MultipleProfiles_PicksFirstUntilPickerLands(t *testing.T) {
	profiles := []environment.Profile{{Name: "dev"}, {Name: "ci"}}

	got := resolveDefaultEnvProfile(profiles)
	if got.Name != "dev" {
		t.Fatalf("resolveDefaultEnvProfile() = %+v, want the first profile (%q) until PR5 wires the picker", got, "dev")
	}
}

// TestDjangoParallelArgs covers the django.parallel -> argv-token translation:
// empty means "off" (no flag), otherwise a single "--parallel=<v>" token.
func TestDjangoParallelArgs(t *testing.T) {
	if got := djangoParallelArgs(""); got != nil {
		t.Errorf("djangoParallelArgs(\"\") = %v, want nil", got)
	}
	if got := djangoParallelArgs("auto"); !reflect.DeepEqual(got, []string{"--parallel=auto"}) {
		t.Errorf("djangoParallelArgs(\"auto\") = %v, want [--parallel=auto]", got)
	}
	if got := djangoParallelArgs("4"); !reflect.DeepEqual(got, []string{"--parallel=4"}) {
		t.Errorf("djangoParallelArgs(\"4\") = %v, want [--parallel=4]", got)
	}
}

// TestProjectRunner_DjangoExtraArgs proves the parallel flag is prepended
// before the configured test_args in the effective runner.Config.ExtraArgs,
// and that a fully-unset runner contributes no ExtraArgs (nil).
func TestProjectRunner_DjangoExtraArgs(t *testing.T) {
	if got := (projectRunner{}).djangoExtraArgs(); got != nil {
		t.Errorf("djangoExtraArgs() with nothing set = %v, want nil", got)
	}

	p := projectRunner{parallel: "auto", testArgs: []string{"--keepdb"}}
	want := []string{"--parallel=auto", "--keepdb"}
	if got := p.djangoExtraArgs(); !reflect.DeepEqual(got, want) {
		t.Errorf("djangoExtraArgs() = %v, want %v", got, want)
	}

	only := projectRunner{testArgs: []string{"--keepdb"}}
	if got := only.djangoExtraArgs(); !reflect.DeepEqual(got, []string{"--keepdb"}) {
		t.Errorf("djangoExtraArgs() testArgs-only = %v, want [--keepdb]", got)
	}
}
