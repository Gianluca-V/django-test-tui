package config

import (
	"fmt"
	"time"
)

// EnvironmentConfig is the Phase-3 additive runner.yaml schema extension
// (spec: config-schema, "runner.yaml named profiles"): named profiles
// composing an interpreter, a settings module, and an ordered list of
// environment setup/teardown providers. A zero-value EnvironmentConfig
// (the "environment" key absent from runner.yaml, or set to an empty
// block) is valid and preserves the exact pre-Phase-3 (MVP) behavior --
// no pipeline invocation, no picker, no added latency (spec:
// Non-Regression, "Legacy project unaffected").
type EnvironmentConfig struct {
	// Profiles are the named, user-selectable environment profiles.
	Profiles []ProfileSpec `yaml:"profiles,omitempty"`

	// Providers are the named provider definitions a profile's Providers
	// list may reference. Provider names must be unique within this
	// slice; every name a profile references must exist here
	// (referential integrity, checked by EnvironmentConfig.Validate).
	Providers []ProviderSpec `yaml:"providers,omitempty"`

	// Install configures the guided local-DB-install pre-flight (spec:
	// guided-db-install; design: "guided-db-install -- pre-flight, not a
	// provider"). The zero value (the "install" key absent from
	// runner.yaml) is valid and disables all detection/prompting --
	// identical to pre-3c-2 behavior (spec: config-schema/Guided-Install
	// Config, "Backward compatibility").
	Install InstallConfig `yaml:"install,omitempty"`
}

// InstallConfig is the guided-install pre-flight's config block (spec:
// config-schema/Guided-Install Config). It carries only the flag and the
// target DB engine -- the host/port to probe for availability are read
// from the resolved profile's own "tcp_wait" provider (if any, see
// cmd/runner's resolveDBInstallCommand), so this block never duplicates
// connection details already declared elsewhere in runner.yaml.
type InstallConfig struct {
	// Enabled turns on DB-availability detection and the guided-install
	// confirm prompt. Default false -- no detection, no prompt, unchanged
	// flow (security: opt-in only, see internal/dbinstall's package doc
	// comment).
	Enabled bool `yaml:"enabled,omitempty"`

	// Engine selects the DB engine whose per-OS install command is shown
	// (see internal/dbinstall.Engine -- currently "postgres" or "mysql").
	// Required (must be a known engine) when Enabled is true; ignored
	// when Enabled is false.
	Engine string `yaml:"engine,omitempty"`
}

// validInstallEngines enumerates the only Engine values InstallConfig.
// Validate accepts, mirroring internal/dbinstall.Engine's constants
// (EnginePostgres, EngineMySQL). Kept as a local string set (rather than
// importing internal/dbinstall) so internal/config's schema validation
// stays self-contained, matching validProviderTypes/validScriptKinds'
// own local-set convention above.
var validInstallEngines = map[string]bool{
	"postgres": true,
	"mysql":    true,
}

// Validate checks InstallConfig's own invariants: a disabled (or
// zero-value/absent) block is always valid, regardless of Engine content
// -- Engine is simply ignored when Enabled is false. An enabled block
// requires Engine to be one of the known internal/dbinstall engines.
func (i InstallConfig) Validate() error {
	if !i.Enabled {
		return nil
	}
	if !validInstallEngines[i.Engine] {
		return fmt.Errorf("config: environment.install.engine must be one of \"postgres\", \"mysql\" when environment.install.enabled is true, got %q", i.Engine)
	}
	return nil
}

// ProfileSpec is one named runner.yaml environment profile (spec:
// config-schema, "Profile parses with ordered providers").
type ProfileSpec struct {
	// Name identifies the profile (e.g. in the profile picker UI, PR5).
	Name string `yaml:"name,omitempty"`

	// Interpreter optionally overrides the interpreter path for this
	// profile. Empty means "use auto-detection", same as the top-level
	// interpreter.path override.
	Interpreter string `yaml:"interpreter,omitempty"`

	// SettingsModule optionally overrides DJANGO_SETTINGS_MODULE for this
	// profile. Empty means "use the top-level django.settings_module
	// override, if any".
	SettingsModule string `yaml:"settings_module,omitempty"`

	// Providers is the ordered list of provider names (each must exist in
	// EnvironmentConfig.Providers) this profile's pipeline runs. Setup
	// runs in this order; teardown runs LIFO (spec: orchestration-
	// pipeline, "Ordered setup, reverse teardown").
	Providers []string `yaml:"providers,omitempty"`

	// Env is static "KEY=VALUE" environment overrides merged into the test
	// run's process environment (spec: env-injection, "Static Profile Env
	// Injection"). Absent/empty is valid and preserves current (pre-3c)
	// behavior -- see cmd/runner's buildBaseEnv for the merge precedence
	// (os.Environ < Env < the settings_module field).
	Env []string `yaml:"env,omitempty"`
}

// ProviderSpec is one named runner.yaml provider definition -- the
// declarative counterpart to internal/orchestration's Provider
// implementations (NoopProvider, CommandProvider, ScriptProvider). See
// config.BuildProviders for the spec-to-Provider factory mapping.
type ProviderSpec struct {
	// Name identifies the provider; referenced by ProfileSpec.Providers
	// entries and must be unique within EnvironmentConfig.Providers.
	Name string `yaml:"name,omitempty"`

	// Type selects the orchestration.Provider implementation: "noop",
	// "command", "script", or "compose".
	Type string `yaml:"type,omitempty"`

	// Kind selects the script interpreter for type: "script" ("bash",
	// "powershell", "python", "exec", or empty for OS-shell auto-select --
	// mirrors orchestration.ScriptKind). Ignored for other types.
	Kind string `yaml:"kind,omitempty"`

	// Setup is the shell command line (type: "command") or script path
	// (type: "script") run before the test process spawns. Required
	// (non-blank) for "command" and "script"; ignored for "noop".
	Setup string `yaml:"setup,omitempty"`

	// Teardown is the shell command line or script path run after the
	// test process finishes (or after setup/cancel aborts the run).
	// Optional -- empty is a no-op teardown.
	Teardown string `yaml:"teardown,omitempty"`

	// Dir is the working directory for Setup/Teardown. Empty uses the
	// current process's working directory.
	Dir string `yaml:"dir,omitempty"`

	// Timeout bounds each of Setup/Teardown's run time, as a
	// time.ParseDuration string (e.g. "30s"). Empty means no timeout.
	Timeout string `yaml:"timeout,omitempty"`

	// Env is appended to the process environment as "KEY=VALUE"
	// overrides.
	Env []string `yaml:"env,omitempty"`

	// ComposeFile is the path passed to `docker compose -f`. Required
	// (non-blank) for type: "compose"; ignored for other types (spec:
	// config-schema, "compose type is accepted").
	ComposeFile string `yaml:"compose_file,omitempty"`

	// Services is an optional subset of compose service names to start.
	// Empty starts every service defined in the compose file. Ignored for
	// non-"compose" types.
	Services []string `yaml:"services,omitempty"`

	// Project is the optional `docker compose -p` project name. Empty lets
	// compose derive its default project name. Ignored for non-"compose"
	// types.
	Project string `yaml:"project,omitempty"`

	// WaitTimeout bounds `docker compose up --wait`, as a
	// time.ParseDuration string (e.g. "60s"). Empty uses
	// orchestration.ComposeProvider's own default. Ignored for
	// non-"compose" types.
	WaitTimeout string `yaml:"wait_timeout,omitempty"`

	// DownTimeout bounds `docker compose down --timeout`, as a
	// time.ParseDuration string (e.g. "20s"). Empty uses
	// orchestration.ComposeProvider's own default. Ignored for
	// non-"compose" types.
	DownTimeout string `yaml:"down_timeout,omitempty"`

	// Host is the TCP host dialed by type: "tcp_wait". Required (non-blank)
	// for that type; ignored for other types.
	Host string `yaml:"host,omitempty"`

	// Port is the TCP port dialed by type: "tcp_wait". Required (> 0) for
	// that type; ignored for other types.
	Port int `yaml:"port,omitempty"`

	// Interval bounds the delay between dial retries for type: "tcp_wait",
	// as a time.ParseDuration string (e.g. "500ms"). Empty uses
	// orchestration.TCPWaitProvider's own default. Ignored for other
	// types.
	Interval string `yaml:"interval,omitempty"`
}

// validProviderTypes enumerates the only Type values ProviderSpec.Validate
// accepts, mirroring the orchestration package's concrete Provider
// implementations (NoopProvider, CommandProvider, ScriptProvider).
var validProviderTypes = map[string]bool{
	"noop":     true,
	"command":  true,
	"script":   true,
	"compose":  true,
	"tcp_wait": true,
}

// validScriptKinds enumerates the only Kind values accepted for a
// type: "script" provider, mirroring orchestration.ScriptKind's values.
// The empty string is valid (auto-selects the OS shell).
var validScriptKinds = map[string]bool{
	"":           true,
	"bash":       true,
	"powershell": true,
	"python":     true,
	"exec":       true,
}

// Validate checks one provider spec's own invariants (name, type, and
// type-specific required fields). It does not check cross-provider
// invariants (uniqueness) or profile referential integrity -- those are
// EnvironmentConfig.Validate's responsibility, since they need the full
// provider list.
func (p ProviderSpec) Validate() error {
	if p.Name == "" {
		return fmt.Errorf("config: environment.providers: name must not be blank")
	}
	if !validProviderTypes[p.Type] {
		return fmt.Errorf("config: environment.providers[%s].type must be one of \"noop\", \"command\", \"script\", \"compose\", \"tcp_wait\", got %q", p.Name, p.Type)
	}
	if (p.Type == "command" || p.Type == "script") && p.Setup == "" {
		return fmt.Errorf("config: environment.providers[%s].setup must not be blank for type %q", p.Name, p.Type)
	}
	if p.Type == "script" && !validScriptKinds[p.Kind] {
		return fmt.Errorf("config: environment.providers[%s].kind must be one of \"\", \"bash\", \"powershell\", \"python\", \"exec\", got %q", p.Name, p.Kind)
	}
	if p.Type == "compose" && p.ComposeFile == "" {
		return fmt.Errorf("config: environment.providers[%s].compose_file must not be blank for type %q", p.Name, p.Type)
	}
	if p.Type == "tcp_wait" {
		if p.Host == "" {
			return fmt.Errorf("config: environment.providers[%s].host must not be blank for type %q", p.Name, p.Type)
		}
		if p.Port <= 0 {
			return fmt.Errorf("config: environment.providers[%s].port must be a positive integer for type %q, got %d", p.Name, p.Type, p.Port)
		}
	}
	if p.Interval != "" {
		if _, err := time.ParseDuration(p.Interval); err != nil {
			return fmt.Errorf("config: environment.providers[%s].interval must be a valid duration (e.g. \"500ms\"), got %q: %w", p.Name, p.Interval, err)
		}
	}
	if p.Timeout != "" {
		if _, err := time.ParseDuration(p.Timeout); err != nil {
			return fmt.Errorf("config: environment.providers[%s].timeout must be a valid duration (e.g. \"30s\"), got %q: %w", p.Name, p.Timeout, err)
		}
	}
	if p.WaitTimeout != "" {
		if _, err := time.ParseDuration(p.WaitTimeout); err != nil {
			return fmt.Errorf("config: environment.providers[%s].wait_timeout must be a valid duration (e.g. \"60s\"), got %q: %w", p.Name, p.WaitTimeout, err)
		}
	}
	if p.DownTimeout != "" {
		if _, err := time.ParseDuration(p.DownTimeout); err != nil {
			return fmt.Errorf("config: environment.providers[%s].down_timeout must be a valid duration (e.g. \"20s\"), got %q: %w", p.Name, p.DownTimeout, err)
		}
	}
	return nil
}

// Validate checks one profile spec's own invariants (name required). It
// does not check provider referential integrity -- EnvironmentConfig.
// Validate does, since it needs the full provider name set.
func (p ProfileSpec) Validate() error {
	if p.Name == "" {
		return fmt.Errorf("config: environment.profiles: name must not be blank")
	}
	return nil
}

// Validate checks every provider and profile spec, plus the cross-spec
// invariants: provider names are unique, and every provider name a
// profile references actually exists (spec: config-schema, "Strict
// validation"; design: "unknown provider refs, empty setup, bad
// type/kind -> fail-fast at launch").
func (e EnvironmentConfig) Validate() error {
	seen := make(map[string]bool, len(e.Providers))
	for _, p := range e.Providers {
		if err := p.Validate(); err != nil {
			return err
		}
		if seen[p.Name] {
			return fmt.Errorf("config: environment.providers: duplicate provider name %q", p.Name)
		}
		seen[p.Name] = true
	}

	for _, prof := range e.Profiles {
		if err := prof.Validate(); err != nil {
			return err
		}
		for _, ref := range prof.Providers {
			if !seen[ref] {
				return fmt.Errorf("config: environment.profiles[%s]: references unknown provider %q", prof.Name, ref)
			}
		}
	}

	if err := e.Install.Validate(); err != nil {
		return err
	}

	return nil
}
