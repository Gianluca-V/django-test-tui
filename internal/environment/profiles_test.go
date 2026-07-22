package environment

import (
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/config"
)

// TestLoadProfiles_ExpandsOrderedProviderRefs proves the config-to-Profile
// expansion (tasks: PR3, "internal/environment/profiles.go -- load/expand
// profiles from config"): a profile's provider-name references resolve to
// self-contained config.ProviderSpec values, in the profile's own order.
func TestLoadProfiles_ExpandsOrderedProviderRefs(t *testing.T) {
	cfg := config.ProjectConfig{}
	cfg.Environment.Providers = []config.ProviderSpec{
		{Name: "migrate", Type: "command", Setup: "python manage.py migrate"},
		{Name: "seed", Type: "script", Kind: "bash", Setup: "scripts/seed.sh"},
	}
	cfg.Environment.Profiles = []config.ProfileSpec{
		{
			Name:           "dev",
			Interpreter:    "/custom/venv/bin/python",
			SettingsModule: "fixtureproj.settings",
			Providers:      []string{"seed", "migrate"},
		},
	}

	profiles, err := LoadProfiles(cfg)
	if err != nil {
		t.Fatalf("LoadProfiles() error = %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("len(profiles) = %d, want 1", len(profiles))
	}

	p := profiles[0]
	if p.Name != "dev" {
		t.Errorf("Name = %q, want %q", p.Name, "dev")
	}
	if p.Interpreter.Path != "/custom/venv/bin/python" {
		t.Errorf("Interpreter.Path = %q, want %q", p.Interpreter.Path, "/custom/venv/bin/python")
	}
	if p.SettingsModule != "fixtureproj.settings" {
		t.Errorf("SettingsModule = %q, want %q", p.SettingsModule, "fixtureproj.settings")
	}
	if len(p.Providers) != 2 {
		t.Fatalf("len(Providers) = %d, want 2", len(p.Providers))
	}
	if p.Providers[0].Name != "seed" || p.Providers[1].Name != "migrate" {
		t.Errorf("Providers = [%s, %s], want [seed, migrate]", p.Providers[0].Name, p.Providers[1].Name)
	}
}

// TestLoadProfiles_NoProfilesReturnsNil proves the non-regression fast
// path: an absent/empty environment.profiles list returns (nil, nil),
// matching the "0 profiles -> skip picker, no pipeline overhead" contract
// (spec: profile-picker-ui, "No profiles configured").
func TestLoadProfiles_NoProfilesReturnsNil(t *testing.T) {
	profiles, err := LoadProfiles(config.ProjectConfig{})
	if err != nil {
		t.Fatalf("LoadProfiles() error = %v", err)
	}
	if profiles != nil {
		t.Errorf("profiles = %v, want nil", profiles)
	}
}

// TestLoadProfiles_UnknownProviderReferenceErrors proves LoadProfiles
// fails fast on a profile referencing a provider name absent from
// Environment.Providers -- defense in depth alongside
// config.EnvironmentConfig.Validate, for callers constructing
// ProjectConfig values directly rather than via YAML parsing.
func TestLoadProfiles_UnknownProviderReferenceErrors(t *testing.T) {
	cfg := config.ProjectConfig{}
	cfg.Environment.Profiles = []config.ProfileSpec{
		{Name: "dev", Providers: []string{"missing"}},
	}

	_, err := LoadProfiles(cfg)
	if err == nil {
		t.Fatal("LoadProfiles() error = nil, want error for unresolved provider reference")
	}
}

// TestLoadProfiles_ProfileWithNoProvidersExpandsToEmptySlice triangulates
// a profile with an interpreter/settings-module override but zero
// providers -- a valid, common shape (a profile can select just an
// interpreter/settings module without any setup/teardown pipeline).
func TestLoadProfiles_ProfileWithNoProvidersExpandsToEmptySlice(t *testing.T) {
	cfg := config.ProjectConfig{}
	cfg.Environment.Profiles = []config.ProfileSpec{
		{Name: "quick", SettingsModule: "proj.settings"},
	}

	profiles, err := LoadProfiles(cfg)
	if err != nil {
		t.Fatalf("LoadProfiles() error = %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("len(profiles) = %d, want 1", len(profiles))
	}
	if len(profiles[0].Providers) != 0 {
		t.Errorf("len(Providers) = %d, want 0", len(profiles[0].Providers))
	}
}
