package main

import (
	"strconv"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/ui"
	"github.com/gianluca-v/django-test-tui/internal/ui/settings"
)

// settingsPersister implements ui.SettingsStore: it persists Settings-panel
// edits to the runner.local.yaml overlay and applies the discovery-affecting
// ones to the shared engineHolder so the next discovery uses them. It is the
// composition root's bridge between internal/ui (which never imports
// internal/config or internal/engine) and those packages.
type settingsPersister struct {
	overlayPath string
	holder      *engineHolder
	values      settings.Values
}

var _ ui.SettingsStore = (*settingsPersister)(nil)

// Load returns the current merged config values, used to seed the panel.
func (s *settingsPersister) Load() settings.Values {
	return s.values
}

// ApplyDiscovery updates the in-memory state (this persister's copy plus the
// shared engineHolder's Django engine) so the next discovery run picks up the
// new source roots / test base classes. Fast, no I/O.
func (s *settingsPersister) ApplyDiscovery(sourceRoots, testBaseClasses []string) {
	s.values.SourceRoots = sourceRoots
	s.values.TestBaseClasses = testBaseClasses
	s.holder.setDiscovery(sourceRoots, testBaseClasses)
}

// Persist writes v into the runner.local.yaml overlay -- a minimal
// auto-generated file (only the non-empty blocks) merged on top of the
// hand-written runner.yaml at startup (see config.WriteOverlay and
// config.LoadWithPersonal / MergePersonal). Non-discovery fields (engine,
// settings module, entrypoint) take effect on the next launch.
func (s *settingsPersister) Persist(v settings.Values) error {
	s.values = v
	var cfg config.ProjectConfig
	cfg.Project.Engine = v.Engine
	cfg.Django.SettingsModule = v.SettingsModule
	cfg.Django.ManagePy = v.ManagePy
	cfg.Django.TestArgs = v.TestArgs
	cfg.Django.Parallel = v.Parallel
	cfg.Coverage.Enabled = v.Coverage
	cfg.Discovery.SourceRoots = v.SourceRoots
	cfg.Discovery.TestBaseClasses = v.TestBaseClasses
	cfg.Environment.Install.Enabled = v.DBInstallEnabled
	if v.DBInstallEnabled {
		engine := v.DBInstallEngine
		if engine == "" {
			engine = "postgres"
		}
		cfg.Environment.Install.Engine = engine
	}
	providers, profileProviders := dbProvidersFromValues(v)
	if len(providers) > 0 {
		cfg.Environment.Providers = providers
		cfg.Environment.Profiles = []config.ProfileSpec{{Name: "database", Providers: profileProviders}}
	}
	return config.WriteOverlay(s.overlayPath, cfg)
}

// dbProvidersFromValues turns the quick-DB-setup fields into the canonical
// provider set: a "compose" provider (brings the DB up) when a compose file
// is given, and a "tcp_wait" provider (waits for the DB to accept
// connections) when a host+valid port are given. profileProviders is the
// ordered name list the generated "database" profile references.
func dbProvidersFromValues(v settings.Values) (providers []config.ProviderSpec, profileProviders []string) {
	if v.ComposeFile != "" {
		p := config.ProviderSpec{Name: "db-compose", Type: "compose", ComposeFile: v.ComposeFile}
		if v.ComposeService != "" {
			p.Services = []string{v.ComposeService}
		}
		providers = append(providers, p)
		profileProviders = append(profileProviders, p.Name)
	}
	if v.DBHost != "" {
		if port, err := strconv.Atoi(v.DBPort); err == nil && port > 0 {
			providers = append(providers, config.ProviderSpec{Name: "db-wait", Type: "tcp_wait", Host: v.DBHost, Port: port})
			profileProviders = append(profileProviders, "db-wait")
		}
	}
	return providers, profileProviders
}

// dbValuesFromConfig is the reverse of dbProvidersFromValues: it extracts the
// quick-DB-setup fields from an existing environment config, so the panel is
// seeded with what the user (or a prior UI edit) already configured.
func dbValuesFromConfig(env config.EnvironmentConfig) (composeFile, service, host, port string) {
	for _, p := range env.Providers {
		switch p.Type {
		case "compose":
			if composeFile == "" {
				composeFile = p.ComposeFile
				if len(p.Services) > 0 {
					service = p.Services[0]
				}
			}
		case "tcp_wait":
			if host == "" {
				host = p.Host
				if p.Port > 0 {
					port = strconv.Itoa(p.Port)
				}
			}
		}
	}
	return composeFile, service, host, port
}
