package main

import (
	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/orchestration"
)

// buildProviders resolves profile's already-expanded provider list (see
// environment.LoadProfiles) into concretely-typed orchestration.Provider
// values, in profile order. It is a thin wiring adapter around
// config.BuildProviders (the PR3 config-to-orchestration.Provider factory)
// -- cmd/runner CALLS that factory rather than reimplementing it (see
// apply-progress: "PR4 can call config.BuildProviders directly instead of
// re-implementing it").
//
// environment.Profile.Providers already carries fully-resolved
// config.ProviderSpec values (LoadProfiles resolved the name references),
// so this synthesizes a config.ProfileSpec whose Providers field is just
// those specs' own names, then hands both back to config.BuildProviders --
// which re-resolves the (now-trivial) name lookup itself. This avoids a
// second, parallel implementation of the name->spec->Provider dispatch
// that config.BuildProviders already owns.
//
// A profile with no providers returns (nil, nil) -- the zero-overhead
// non-regression path (spec: "Unmodified behavior without providers/
// profiles").
func buildProviders(profile environment.Profile) ([]orchestration.Provider, error) {
	if len(profile.Providers) == 0 {
		return nil, nil
	}

	names := make([]string, len(profile.Providers))
	for i, spec := range profile.Providers {
		names[i] = spec.Name
	}

	return config.BuildProviders(config.ProfileSpec{Name: profile.Name, Providers: names}, profile.Providers)
}

// resolveDefaultEnvProfile picks the non-interactive default among named
// runner.yaml environment profiles (see environment.LoadProfiles): zero
// profiles resolves to the zero-value Profile (spec: profile-picker-ui,
// "No profiles configured" -- no pipeline overhead), exactly one profile
// auto-selects (spec: "Single profile configured"), and 2+ profiles picks
// the first until the profile picker UI (PR5) replaces this with an actual
// user selection.
func resolveDefaultEnvProfile(profiles []environment.Profile) environment.Profile {
	if len(profiles) == 0 {
		return environment.Profile{}
	}
	return profiles[0]
}
