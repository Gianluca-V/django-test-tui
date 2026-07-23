package environment

import "github.com/gianluca-v/django-test-tui/internal/config"

// Profile pairs a chosen Interpreter with the DJANGO_SETTINGS_MODULE to
// use for the next run (spec: environment-manager, "let the user select
// DJANGO_SETTINGS_MODULE/profile"). The zero value means "no explicit
// selection" -- callers (cmd/runner) fall back to auto-detection.
//
// Phase 3b (PR3) additively extends Profile with Name and Providers:
// Name identifies a named runner.yaml environment profile (see
// LoadProfiles), and Providers carries its resolved, ordered
// config.ProviderSpec list -- both are zero-value (empty string / nil
// slice) for the pre-existing "no explicit picker selection" and
// interpreter-only-picker construction paths, so every existing caller
// that builds a Profile via a keyed struct literal is unaffected.
type Profile struct {
	Interpreter    Interpreter
	SettingsModule string

	// Name identifies this profile when it originates from a named
	// runner.yaml environment.profiles entry (see LoadProfiles). Empty
	// for profiles built without a name (e.g. the plain interpreter/
	// settings-module picker selection).
	Name string

	// Providers is this profile's ordered, resolved provider list (see
	// LoadProfiles and config.BuildProviders). Empty/nil means no
	// setup/teardown pipeline runs for this profile -- the pre-Phase-3b
	// direct runner.Spawn path.
	Providers []config.ProviderSpec

	// Env is this profile's static "KEY=VALUE" environment overrides (see
	// LoadProfiles and cmd/runner's buildBaseEnv), merged into the test
	// run's BaseEnv (spec: env-injection, "Static Profile Env Injection").
	// Empty/nil means no additive env entries -- the pre-3c behavior.
	Env []string
}

// Label renders a short, human-readable identity for the profile -- used
// both by the picker screen's confirmation view and as the persisted
// run_history env_profile column value (see internal/persistence).
func (p Profile) Label() string {
	switch {
	case p.Interpreter.Source == "" && p.SettingsModule == "":
		return ""
	case p.SettingsModule == "":
		return p.Interpreter.Source
	case p.Interpreter.Source == "":
		return p.SettingsModule
	default:
		return p.Interpreter.Source + " | " + p.SettingsModule
	}
}
