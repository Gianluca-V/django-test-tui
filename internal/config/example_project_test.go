package config

import (
	"path/filepath"
	"testing"
)

// TestExampleSampleDjangoConfigIsValid guards the runner.yaml we ship in
// examples/sample-django: it is the config newcomers copy from, so a schema
// change that would silently invalidate it (a renamed key, a stricter
// validation rule) must fail here rather than at their first launch.
func TestExampleSampleDjangoConfigIsValid(t *testing.T) {
	path := filepath.Join("..", "..", "examples", "sample-django", "runner.yaml")

	cfg, err := LoadProjectConfig(path)
	if err != nil {
		t.Fatalf("LoadProjectConfig(%s) error = %v", path, err)
	}

	if cfg.Project.Engine != "django" {
		t.Errorf("project.engine = %q, want \"django\"", cfg.Project.Engine)
	}
	if cfg.Django.SettingsModule != "config.settings" {
		t.Errorf("django.settings_module = %q, want \"config.settings\"", cfg.Django.SettingsModule)
	}
	if len(cfg.Environment.Profiles) != 2 {
		t.Fatalf("got %d profiles, want 2 (compose + local)", len(cfg.Environment.Profiles))
	}
	if !cfg.Coverage.Enabled {
		t.Error("coverage.enabled = false, want true (the example ships the Coverage tab on)")
	}
	if !cfg.Environment.Install.Enabled || cfg.Environment.Install.Engine != "postgres" {
		t.Errorf("environment.install = %+v, want enabled postgres", cfg.Environment.Install)
	}
}
