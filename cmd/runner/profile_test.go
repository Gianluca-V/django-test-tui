package main

import (
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// TestEnvProfileHolder_Get_ZeroValue_WithNoSelection covers the
// non-interactive default before any picker pick has ever landed (spec:
// profile-picker-ui, "No profiles configured" -- and, for 0/1 profile, the
// picker never even shows so this stays whatever resolveDefaultEnvProfile
// seeded it to).
func TestEnvProfileHolder_Get_ZeroValue_WithNoSelection(t *testing.T) {
	h := &envProfileHolder{}

	got := h.get()
	if got.Name != "" {
		t.Fatalf("get() = %+v, want the zero-value Profile before any selection", got)
	}
}

// TestEnvProfileHolder_SelectProfile_ThenGetReturnsIt covers
// envProfileHolder.SelectProfile (ui.EnvironmentProfileSelector's
// implementation) applying the profile-picker's confirmed pick, mirroring
// TestEngineHolder_SelectEngine_ThenGetReturnsEngine.
func TestEnvProfileHolder_SelectProfile_ThenGetReturnsIt(t *testing.T) {
	dev := environment.Profile{Name: "dev"}
	ci := environment.Profile{Name: "ci"}
	h := &envProfileHolder{profiles: []environment.Profile{dev, ci}}

	if err := h.SelectProfile("ci"); err != nil {
		t.Fatalf("SelectProfile() error = %v, want nil", err)
	}

	got := h.get()
	if got.Name != "ci" {
		t.Fatalf("get() = %+v, want the selected %q profile", got, "ci")
	}
}

// TestEnvProfileHolder_SelectProfile_UnknownName_ReturnsError covers the
// negative (defensive) case: an unrecognized profile name must error, not
// silently leave the holder unset or pick one anyway, mirroring
// TestEngineHolder_SelectEngine_UnknownName_ReturnsError.
func TestEnvProfileHolder_SelectProfile_UnknownName_ReturnsError(t *testing.T) {
	h := &envProfileHolder{profiles: []environment.Profile{{Name: "dev"}}}

	if err := h.SelectProfile("nonexistent"); err == nil {
		t.Fatal("SelectProfile(\"nonexistent\") error = nil, want an error for an unknown profile name")
	}
	if got := h.get(); got.Name != "" {
		t.Fatalf("get() after a failed SelectProfile = %+v, want the holder's selection to stay unchanged", got)
	}
}

// TestProjectRunner_Start_UsesEnvProfileHolder_WhenSet proves projectRunner
// prefers the mutable envProfileHolder over its own static envProfile field
// once a holder is wired in -- the mechanism PR5's picker relies on to
// thread a confirmed profile pick into Start's provider-building (design:
// "The chosen profile threads to the composition root so its providers feed
// the pipeline"). buildProviders is exercised indirectly through
// resolveDefaultEnvProfile-style zero/typed profiles rather than a real
// Start() call, since Start() also needs a resolvable engine/interpreter --
// see pipeline_test.go's own buildProviders-focused coverage for the
// provider-building contract itself; this test only proves the holder
// indirection picks the RIGHT profile.
func TestProjectRunner_Start_UsesEnvProfileHolder_WhenSet(t *testing.T) {
	holder := &envProfileHolder{
		profiles: []environment.Profile{{Name: "dev"}, {Name: "ci"}},
		selected: environment.Profile{Name: "dev"},
	}
	if err := holder.SelectProfile("ci"); err != nil {
		t.Fatalf("SelectProfile() error = %v", err)
	}

	r := projectRunner{envProfileHolder: holder}
	if got := r.resolvedEnvProfile(); got.Name != "ci" {
		t.Fatalf("resolvedEnvProfile() = %+v, want the holder's selected profile %q", got, "ci")
	}
}

// TestProjectRunner_ResolvedEnvProfile_FallsBackToStaticField_WhenNoHolder
// is the non-regression companion: a projectRunner constructed without an
// envProfileHolder (every PR4 test, and any future direct construction)
// must keep using its static envProfile field unchanged.
func TestProjectRunner_ResolvedEnvProfile_FallsBackToStaticField_WhenNoHolder(t *testing.T) {
	r := projectRunner{envProfile: environment.Profile{Name: "static"}}

	if got := r.resolvedEnvProfile(); got.Name != "static" {
		t.Fatalf("resolvedEnvProfile() = %+v, want the static envProfile field %q", got, "static")
	}
}
