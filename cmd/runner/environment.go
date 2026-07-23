package main

import (
	"strings"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// projectEnvironmentResolver implements environment.Resolver against the
// real discovery + environment pipeline (project-root detection, then
// interpreter/settings-module detection) -- the wiring the design assigns
// to cmd/runner: internal/ui depends only on the environment.Resolver
// interface, never on internal/environment's concrete DefaultResolver
// directly (mirrors projectDiscoverer's own role for the Discoverer
// interface).
type projectEnvironmentResolver struct {
	dir string
}

func (p projectEnvironmentResolver) Detect() ([]environment.Interpreter, error) {
	root, err := discovery.FindProjectRoot(p.dir)
	if err != nil {
		return nil, err
	}
	return newEnvironmentResolver(root).Detect()
}

func (p projectEnvironmentResolver) SettingsModules() ([]string, error) {
	root, err := discovery.FindProjectRoot(p.dir)
	if err != nil {
		return nil, err
	}
	return newEnvironmentResolver(root).SettingsModules()
}

// resolveRunInterpreter picks the interpreter a run should actually use:
// profile's own interpreter if the user made an explicit picker selection
// (profile.Interpreter.Path != ""), otherwise resolver's first (default,
// highest-priority) detected entry -- preserving the pre-Phase-3 run
// behavior exactly when no explicit environment profile has been picked
// (design: "behavior unchanged at discovery boundary").
func resolveRunInterpreter(resolver environment.Resolver, profile environment.Profile) (environment.Interpreter, error) {
	if profile.Interpreter.Path != "" {
		return profile.Interpreter, nil
	}
	interps, err := resolver.Detect()
	if err != nil {
		return environment.Interpreter{}, err
	}
	return interps[0], nil
}

// buildBaseEnv merges base (os.Environ()) with profileEnv (a named
// runner.yaml environment profile's static Env entries, see
// environment.Profile.Env), then returns the result with any existing
// DJANGO_SETTINGS_MODULE entry replaced by settingsModule, or appended if
// absent (spec: env-injection, "Env Precedence Rules").
//
// Precedence (last-wins, matching os/exec's own last-wins env lookup
// behavior -- see internal/orchestration/command.go's buildEnv doc
// comment): os.Environ < profileEnv < the settingsModule field. profileEnv
// is appended after base, so a key it also sets wins over base's own value.
// settingsModule is more specific than a raw Env entry (it is the
// dedicated, runner-managed field), so any DJANGO_SETTINGS_MODULE entry
// profileEnv itself carries is always stripped and replaced by
// settingsModule's own value when settingsModule is non-empty.
//
// A nil/empty profileEnv AND an empty settingsModule (no explicit picker
// selection, no profile Env) return base completely unchanged -- byte-
// identical to the pre-3c 2-arg behavior (spec: env-injection,
// "Non-regression -- empty Env is byte-identical"; see
// runner.Config.Env's own doc comment).
func buildBaseEnv(base, profileEnv []string, settingsModule string) []string {
	merged := base
	if len(profileEnv) > 0 {
		merged = make([]string, 0, len(base)+len(profileEnv))
		merged = append(merged, base...)
		merged = append(merged, profileEnv...)
	}

	if settingsModule == "" {
		return merged
	}

	out := make([]string, 0, len(merged)+1)
	for _, kv := range merged {
		if strings.HasPrefix(kv, "DJANGO_SETTINGS_MODULE=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "DJANGO_SETTINGS_MODULE="+settingsModule)
}
