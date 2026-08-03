package main

import (
	"path/filepath"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/ui/settings"
)

// TestSettingsPersister_QuickDBSetup_GeneratesProfileAndProviders proves the
// quick-DB-setup fields are turned into a canonical, VALID environment config
// (a compose provider + a tcp_wait provider referenced by a "database"
// profile) written to the overlay and readable straight back.
func TestSettingsPersister_QuickDBSetup_GeneratesProfileAndProviders(t *testing.T) {
	overlay := filepath.Join(t.TempDir(), "runner.local.yaml")
	s := &settingsPersister{overlayPath: overlay, holder: &engineHolder{}}

	err := s.Persist(settings.Values{
		ComposeFile:      "docker-compose.test.yml",
		ComposeService:   "db",
		DBHost:           "localhost",
		DBPort:           "5432",
		DBInstallEnabled: true,
		DBInstallEngine:  "postgres",
	})
	if err != nil {
		t.Fatalf("Persist() error = %v", err)
	}

	// Read it back through the real loader (which also VALIDATES it).
	cfg, err := config.LoadProjectConfig(overlay)
	if err != nil {
		t.Fatalf("LoadProjectConfig(overlay) error = %v (generated config must be valid)", err)
	}

	if len(cfg.Environment.Providers) != 2 {
		t.Fatalf("providers = %+v, want compose + tcp_wait", cfg.Environment.Providers)
	}
	var haveCompose, haveWait bool
	for _, p := range cfg.Environment.Providers {
		switch p.Type {
		case "compose":
			haveCompose = true
			if p.ComposeFile != "docker-compose.test.yml" || len(p.Services) != 1 || p.Services[0] != "db" {
				t.Errorf("compose provider = %+v, want file+service set", p)
			}
		case "tcp_wait":
			haveWait = true
			if p.Host != "localhost" || p.Port != 5432 {
				t.Errorf("tcp_wait provider = %+v, want localhost:5432", p)
			}
		}
	}
	if !haveCompose || !haveWait {
		t.Errorf("providers missing a type: compose=%v wait=%v", haveCompose, haveWait)
	}

	if len(cfg.Environment.Profiles) != 1 || cfg.Environment.Profiles[0].Name != "database" {
		t.Fatalf("profiles = %+v, want a single 'database' profile", cfg.Environment.Profiles)
	}
	if got := cfg.Environment.Profiles[0].Providers; len(got) != 2 {
		t.Errorf("profile providers = %v, want both provider names referenced", got)
	}
	if !cfg.Environment.Install.Enabled || cfg.Environment.Install.Engine != "postgres" {
		t.Errorf("install = %+v, want enabled postgres", cfg.Environment.Install)
	}

	// The reverse mapping recovers the same quick-setup fields.
	file, svc, host, port := dbValuesFromConfig(cfg.Environment)
	if file != "docker-compose.test.yml" || svc != "db" || host != "localhost" || port != "5432" {
		t.Errorf("dbValuesFromConfig = (%q,%q,%q,%q), want the original quick-setup fields", file, svc, host, port)
	}
}

// TestSettingsPersister_NoDBFields_NoEnvironmentGenerated proves that leaving
// the quick-DB-setup fields empty writes no profiles/providers (so the
// overlay stays minimal and never fabricates an unused profile).
func TestSettingsPersister_NoDBFields_NoEnvironmentGenerated(t *testing.T) {
	overlay := filepath.Join(t.TempDir(), "runner.local.yaml")
	s := &settingsPersister{overlayPath: overlay, holder: &engineHolder{}}

	if err := s.Persist(settings.Values{Engine: "pytest"}); err != nil {
		t.Fatalf("Persist() error = %v", err)
	}
	cfg, err := config.LoadProjectConfig(overlay)
	if err != nil {
		t.Fatalf("LoadProjectConfig(overlay) error = %v", err)
	}
	if len(cfg.Environment.Providers) != 0 || len(cfg.Environment.Profiles) != 0 {
		t.Errorf("environment = %+v, want no generated profiles/providers", cfg.Environment)
	}
}

// TestSettingsPersister_ParallelRoundTrips proves django.parallel set in the
// Settings panel is written to the overlay and read straight back (through the
// validating loader), so the first-class parallel field survives persistence.
func TestSettingsPersister_ParallelRoundTrips(t *testing.T) {
	overlay := filepath.Join(t.TempDir(), "runner.local.yaml")
	s := &settingsPersister{overlayPath: overlay, holder: &engineHolder{}}

	if err := s.Persist(settings.Values{Parallel: "auto"}); err != nil {
		t.Fatalf("Persist() error = %v", err)
	}
	cfg, err := config.LoadProjectConfig(overlay)
	if err != nil {
		t.Fatalf("LoadProjectConfig(overlay) error = %v (generated config must be valid)", err)
	}
	if cfg.Django.Parallel != "auto" {
		t.Errorf("Django.Parallel = %q, want \"auto\"", cfg.Django.Parallel)
	}
}

// TestSettingsPersister_CoverageRoundTrips proves the coverage.enabled toggle
// set in the Settings panel is written to the overlay and read straight back.
func TestSettingsPersister_CoverageRoundTrips(t *testing.T) {
	overlay := filepath.Join(t.TempDir(), "runner.local.yaml")
	s := &settingsPersister{overlayPath: overlay, holder: &engineHolder{}}

	if err := s.Persist(settings.Values{Coverage: true}); err != nil {
		t.Fatalf("Persist() error = %v", err)
	}
	cfg, err := config.LoadProjectConfig(overlay)
	if err != nil {
		t.Fatalf("LoadProjectConfig(overlay) error = %v (generated config must be valid)", err)
	}
	if !cfg.Coverage.Enabled {
		t.Errorf("Coverage.Enabled = false, want true after round-trip")
	}
}
