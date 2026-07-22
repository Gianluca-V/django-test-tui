package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read testdata/%s: %v", name, err)
	}
	return data
}

func TestParseProjectConfig_ValidFullConfig(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-full.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if cfg.Project.Path != "." {
		t.Errorf("Project.Path = %q, want %q", cfg.Project.Path, ".")
	}
	if cfg.Django.SettingsModule != "fixtureproj.settings" {
		t.Errorf("Django.SettingsModule = %q, want %q", cfg.Django.SettingsModule, "fixtureproj.settings")
	}
	if cfg.Interpreter.Path != "/custom/venv/bin/python" {
		t.Errorf("Interpreter.Path = %q, want %q", cfg.Interpreter.Path, "/custom/venv/bin/python")
	}
}

func TestParseProjectConfig_ValidPartialConfig(t *testing.T) {
	// Triangulation: only one of the three optional blocks present --
	// every field is independently optional, not an all-or-nothing
	// struct.
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-project-only.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if cfg.Project.Path != "../other-project" {
		t.Errorf("Project.Path = %q, want %q", cfg.Project.Path, "../other-project")
	}
	if cfg.Django.SettingsModule != "" {
		t.Errorf("Django.SettingsModule = %q, want empty", cfg.Django.SettingsModule)
	}
	if cfg.Interpreter.Path != "" {
		t.Errorf("Interpreter.Path = %q, want empty", cfg.Interpreter.Path)
	}
}

func TestParseProjectConfig_ValidEnginePytestOverride(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-engine-pytest.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if cfg.Project.Engine != "pytest" {
		t.Errorf("Project.Engine = %q, want %q", cfg.Project.Engine, "pytest")
	}
}

// TestParseProjectConfig_ValidEngineDjangoOverride triangulates the other
// allowed engine value, proving Validate isn't hardcoded to only accept
// "pytest".
func TestParseProjectConfig_ValidEngineDjangoOverride(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-engine-django.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if cfg.Project.Engine != "django" {
		t.Errorf("Project.Engine = %q, want %q", cfg.Project.Engine, "django")
	}
}

func TestParseProjectConfig_RejectsInvalidEngineValue(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-engine-value.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want validation error for project.engine: flask")
	}
	if !strings.Contains(err.Error(), "project.engine") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
	if !strings.Contains(err.Error(), "django") || !strings.Contains(err.Error(), "pytest") {
		t.Errorf("error = %v, want it to name the allowed values", err)
	}
}

func TestParseProjectConfig_EmptyContentUsesDefaults(t *testing.T) {
	cfg, err := ParseProjectConfig([]byte(""))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if !reflect.DeepEqual(cfg, ProjectConfig{}) {
		t.Errorf("ParseProjectConfig(\"\") = %+v, want zero value", cfg)
	}
}

func TestParseProjectConfig_RejectsUnknownField(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-unknown-field.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for unknown field 'djago'")
	}
}

func TestParseProjectConfig_RejectsSettingsModuleWithWhitespace(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-blank-settings-module.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want validation error")
	}
	if !strings.Contains(err.Error(), "django.settings_module") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}

func TestParseProjectConfig_RejectsWhitespaceOnlyProjectPath(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-whitespace-project-path.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want validation error")
	}
	if !strings.Contains(err.Error(), "project.path") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}

func TestParseProjectConfig_RejectsMalformedYAML(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "malformed.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for malformed YAML")
	}
}

func TestLoadProjectConfig_MissingFileUsesDefaults(t *testing.T) {
	cfg, err := LoadProjectConfig(filepath.Join(t.TempDir(), "runner.yaml"))
	if err != nil {
		t.Fatalf("LoadProjectConfig() error = %v", err)
	}
	if !reflect.DeepEqual(cfg, ProjectConfig{}) {
		t.Errorf("LoadProjectConfig(missing) = %+v, want zero value", cfg)
	}
}

func TestLoadProjectConfig_ExistingValidFile(t *testing.T) {
	cfg, err := LoadProjectConfig(filepath.Join("testdata", "valid-full.yaml"))
	if err != nil {
		t.Fatalf("LoadProjectConfig() error = %v", err)
	}
	if cfg.Django.SettingsModule != "fixtureproj.settings" {
		t.Errorf("Django.SettingsModule = %q, want %q", cfg.Django.SettingsModule, "fixtureproj.settings")
	}
}

func TestLoadProjectConfig_ExistingInvalidFilePropagatesError(t *testing.T) {
	_, err := LoadProjectConfig(filepath.Join("testdata", "invalid-unknown-field.yaml"))
	if err == nil {
		t.Fatal("LoadProjectConfig() error = nil, want validation error to propagate")
	}
}

func TestMergePersonal_OverridesOnlyNonEmptyFields(t *testing.T) {
	base := ProjectConfig{}
	base.Project.Path = "."
	base.Django.SettingsModule = "proj.settings"

	personal := ProjectConfig{}
	personal.Interpreter.Path = "/home/dev/.venvs/local/bin/python"

	merged := MergePersonal(base, personal)

	if merged.Project.Path != "." {
		t.Errorf("Project.Path = %q, want unchanged %q", merged.Project.Path, ".")
	}
	if merged.Django.SettingsModule != "proj.settings" {
		t.Errorf("Django.SettingsModule = %q, want unchanged %q", merged.Django.SettingsModule, "proj.settings")
	}
	if merged.Interpreter.Path != "/home/dev/.venvs/local/bin/python" {
		t.Errorf("Interpreter.Path = %q, want personal override applied", merged.Interpreter.Path)
	}
}

func TestMergePersonal_PersonalSettingsModuleOverridesBase(t *testing.T) {
	// Triangulation: a different field overridden, proving Merge isn't
	// hardcoded to only handle Interpreter.Path.
	base := ProjectConfig{}
	base.Django.SettingsModule = "proj.settings.prod"

	personal := ProjectConfig{}
	personal.Django.SettingsModule = "proj.settings.dev"

	merged := MergePersonal(base, personal)

	if merged.Django.SettingsModule != "proj.settings.dev" {
		t.Errorf("Django.SettingsModule = %q, want personal override %q", merged.Django.SettingsModule, "proj.settings.dev")
	}
}

// TestMergePersonal_PersonalEngineOverridesBase covers project.engine's
// merge behavior, mirroring the existing runner.yaml field patterns
// (Project.Path/Django.SettingsModule/Interpreter.Path all merge the same
// way).
func TestMergePersonal_PersonalEngineOverridesBase(t *testing.T) {
	base := ProjectConfig{}
	base.Project.Engine = "django"

	personal := ProjectConfig{}
	personal.Project.Engine = "pytest"

	merged := MergePersonal(base, personal)

	if merged.Project.Engine != "pytest" {
		t.Errorf("Project.Engine = %q, want personal override %q", merged.Project.Engine, "pytest")
	}
}

func TestLoadWithPersonal_MergesBothFiles(t *testing.T) {
	cfg, err := LoadWithPersonal(
		filepath.Join("testdata", "valid-full.yaml"),
		filepath.Join("testdata", "personal-override.yaml"),
	)
	if err != nil {
		t.Fatalf("LoadWithPersonal() error = %v", err)
	}
	if cfg.Django.SettingsModule != "fixtureproj.settings" {
		t.Errorf("Django.SettingsModule = %q, want base value %q preserved", cfg.Django.SettingsModule, "fixtureproj.settings")
	}
	if cfg.Interpreter.Path != "/home/dev/.venvs/local/bin/python" {
		t.Errorf("Interpreter.Path = %q, want personal override applied", cfg.Interpreter.Path)
	}
}

func TestLoadWithPersonal_MissingPersonalFileKeepsBaseUnchanged(t *testing.T) {
	cfg, err := LoadWithPersonal(
		filepath.Join("testdata", "valid-full.yaml"),
		filepath.Join(t.TempDir(), "does-not-exist.yaml"),
	)
	if err != nil {
		t.Fatalf("LoadWithPersonal() error = %v", err)
	}
	if cfg.Interpreter.Path != "/custom/venv/bin/python" {
		t.Errorf("Interpreter.Path = %q, want base value unchanged", cfg.Interpreter.Path)
	}
}
