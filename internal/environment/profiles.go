package environment

import (
	"fmt"

	"github.com/gianluca-v/django-test-tui/internal/config"
)

// LoadProfiles expands cfg.Environment.Profiles into environment.Profile
// v2 values: each profile's ordered provider-name references are
// resolved against cfg.Environment.Providers into self-contained
// config.ProviderSpec values (see design: "Profile threading & picker
// UI"), so downstream callers (config.BuildProviders, the PR5 profile
// picker) never need the provider name map themselves.
//
// An absent/empty environment.profiles list returns (nil, nil) -- the
// non-regression fast path: zero profiles is the current MVP behavior
// (no picker, no pipeline overhead; spec: profile-picker-ui, "No
// profiles configured").
//
// LoadProfiles re-checks referential integrity itself, independent of
// config.EnvironmentConfig.Validate having already run against
// YAML-parsed input -- callers that construct a config.ProjectConfig
// directly (e.g. tests, or a future non-YAML config source) still get a
// safe error instead of silently dropping a provider reference.
func LoadProfiles(cfg config.ProjectConfig) ([]Profile, error) {
	if len(cfg.Environment.Profiles) == 0 {
		return nil, nil
	}

	providersByName := make(map[string]config.ProviderSpec, len(cfg.Environment.Providers))
	for _, p := range cfg.Environment.Providers {
		providersByName[p.Name] = p
	}

	profiles := make([]Profile, 0, len(cfg.Environment.Profiles))
	for _, spec := range cfg.Environment.Profiles {
		var resolved []config.ProviderSpec
		if len(spec.Providers) > 0 {
			resolved = make([]config.ProviderSpec, 0, len(spec.Providers))
			for _, name := range spec.Providers {
				ps, ok := providersByName[name]
				if !ok {
					return nil, fmt.Errorf("environment: profile %q: references unknown provider %q", spec.Name, name)
				}
				resolved = append(resolved, ps)
			}
		}

		profiles = append(profiles, Profile{
			Name:           spec.Name,
			Interpreter:    Interpreter{Path: spec.Interpreter},
			SettingsModule: spec.SettingsModule,
			Providers:      resolved,
			Env:            spec.Env,
		})
	}
	return profiles, nil
}
