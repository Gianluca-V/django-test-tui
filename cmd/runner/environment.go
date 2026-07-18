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

// buildBaseEnv returns base with any existing DJANGO_SETTINGS_MODULE entry
// replaced by settingsModule, or appended if absent. An empty
// settingsModule (no explicit picker selection) returns base unchanged --
// DJANGO_SETTINGS_MODULE then continues to pass through from the invoking
// environment untouched, exactly as it did before Phase 3 (see
// runner.Config.Env's own doc comment).
func buildBaseEnv(base []string, settingsModule string) []string {
	if settingsModule == "" {
		return base
	}

	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(kv, "DJANGO_SETTINGS_MODULE=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "DJANGO_SETTINGS_MODULE="+settingsModule)
}
