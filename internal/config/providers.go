package config

import (
	"fmt"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/orchestration"
)

// BuildProviders resolves profile's ordered provider-name list against
// specs (EnvironmentConfig.Providers), returning the concretely-typed
// orchestration.Provider values in profile order -- the config-to-
// Provider factory mapping cmd/runner (PR4) wires into an
// orchestration.Pipeline. A profile with no providers returns an empty,
// nil-safe slice (design: "when a profile has zero providers, cmd/runner
// returns runner.Spawn directly").
//
// BuildProviders re-checks referential integrity itself (rather than
// trusting EnvironmentConfig.Validate to have already run) so callers
// that construct ProfileSpec/ProviderSpec values directly -- bypassing
// YAML parsing entirely, e.g. in tests -- still get a safe error instead
// of a panic or a silently-dropped provider.
func BuildProviders(profile ProfileSpec, specs []ProviderSpec) ([]orchestration.Provider, error) {
	byName := make(map[string]ProviderSpec, len(specs))
	for _, s := range specs {
		byName[s.Name] = s
	}

	if len(profile.Providers) == 0 {
		return nil, nil
	}

	providers := make([]orchestration.Provider, 0, len(profile.Providers))
	for _, name := range profile.Providers {
		spec, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("config: profile %q: references unknown provider %q", profile.Name, name)
		}
		p, err := buildOneProvider(spec)
		if err != nil {
			return nil, err
		}
		providers = append(providers, p)
	}
	return providers, nil
}

// buildOneProvider constructs the concrete orchestration.Provider for one
// ProviderSpec, dispatching on Type. spec is assumed already validated
// (ProviderSpec.Validate) -- Type/Timeout/Kind are not re-validated here.
func buildOneProvider(spec ProviderSpec) (orchestration.Provider, error) {
	switch spec.Type {
	case "noop":
		return &orchestration.NoopProvider{NameStr: spec.Name}, nil
	case "command":
		timeout, err := parseTimeout(spec.Timeout)
		if err != nil {
			return nil, fmt.Errorf("config: provider %q: %w", spec.Name, err)
		}
		return &orchestration.CommandProvider{
			NameStr:     spec.Name,
			SetupCmd:    spec.Setup,
			TeardownCmd: spec.Teardown,
			Dir:         spec.Dir,
			Env:         spec.Env,
			Timeout:     timeout,
		}, nil
	case "script":
		timeout, err := parseTimeout(spec.Timeout)
		if err != nil {
			return nil, fmt.Errorf("config: provider %q: %w", spec.Name, err)
		}
		return &orchestration.ScriptProvider{
			NameStr:        spec.Name,
			SetupScript:    spec.Setup,
			TeardownScript: spec.Teardown,
			Kind:           orchestration.ScriptKind(spec.Kind),
			Dir:            spec.Dir,
			Env:            spec.Env,
			Timeout:        timeout,
		}, nil
	case "compose":
		waitTimeout, err := parseTimeout(spec.WaitTimeout)
		if err != nil {
			return nil, fmt.Errorf("config: provider %q: %w", spec.Name, err)
		}
		downTimeout, err := parseTimeout(spec.DownTimeout)
		if err != nil {
			return nil, fmt.Errorf("config: provider %q: %w", spec.Name, err)
		}
		return &orchestration.ComposeProvider{
			NameStr:     spec.Name,
			ComposeFile: spec.ComposeFile,
			Project:     spec.Project,
			Services:    spec.Services,
			WaitTimeout: waitTimeout,
			DownTimeout: downTimeout,
		}, nil
	case "tcp_wait":
		waitTimeout, err := parseTimeout(spec.WaitTimeout)
		if err != nil {
			return nil, fmt.Errorf("config: provider %q: %w", spec.Name, err)
		}
		interval, err := parseTimeout(spec.Interval)
		if err != nil {
			return nil, fmt.Errorf("config: provider %q: %w", spec.Name, err)
		}
		return &orchestration.TCPWaitProvider{
			NameStr:     spec.Name,
			Host:        spec.Host,
			Port:        spec.Port,
			WaitTimeout: waitTimeout,
			Interval:    interval,
		}, nil
	default:
		return nil, fmt.Errorf("config: provider %q: unknown type %q", spec.Name, spec.Type)
	}
}

// parseTimeout parses s (empty means "no timeout", returning the zero
// Duration) via time.ParseDuration.
func parseTimeout(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("timeout %q: %w", s, err)
	}
	return d, nil
}
