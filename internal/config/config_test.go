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

// TestParseProjectConfig_ValidManagePyOverride proves django.manage_py is
// parsed and validated as a plain entrypoint filename override.
func TestParseProjectConfig_ValidManagePyOverride(t *testing.T) {
	cfg, err := ParseProjectConfig([]byte("django:\n  manage_py: main.py\n"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if cfg.Django.ManagePy != "main.py" {
		t.Errorf("Django.ManagePy = %q, want %q", cfg.Django.ManagePy, "main.py")
	}
}

// TestParseProjectConfig_RejectsManagePyWithPathSeparator proves a
// manage_py value containing a path separator is rejected -- the entrypoint
// must be a plain filename in the project root, never a traversal path.
func TestParseProjectConfig_RejectsManagePyWithPathSeparator(t *testing.T) {
	for _, bad := range []string{"../evil.py", "sub/main.py", `sub\main.py`} {
		_, err := ParseProjectConfig([]byte("django:\n  manage_py: " + bad + "\n"))
		if err == nil {
			t.Errorf("ParseProjectConfig(manage_py=%q) error = nil, want a path-separator rejection", bad)
		}
	}
}

// TestParseProjectConfig_ValidTestBaseClasses proves discovery.test_base_classes
// parses as a multi-entry list -- the case the user hit: some apps inherit
// from TestCase, others from a custom BaseServiceTest.
func TestParseProjectConfig_ValidTestBaseClasses(t *testing.T) {
	cfg, err := ParseProjectConfig([]byte("discovery:\n  test_base_classes:\n    - TestCase\n    - BaseServiceTest\n"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	want := []string{"TestCase", "BaseServiceTest"}
	if len(cfg.Discovery.TestBaseClasses) != len(want) {
		t.Fatalf("Discovery.TestBaseClasses = %v, want %v", cfg.Discovery.TestBaseClasses, want)
	}
	for i, w := range want {
		if cfg.Discovery.TestBaseClasses[i] != w {
			t.Errorf("Discovery.TestBaseClasses[%d] = %q, want %q", i, cfg.Discovery.TestBaseClasses[i], w)
		}
	}
}

// TestParseProjectConfig_RejectsBlankAndWhitespaceTestBaseClass proves a
// blank or whitespace-containing base-class name is rejected -- the value
// is forwarded verbatim as a scanner CLI arg, so it must be a bare name.
func TestParseProjectConfig_RejectsBlankAndWhitespaceTestBaseClass(t *testing.T) {
	for _, bad := range []string{"\"\"", "\"Base APITest\""} {
		_, err := ParseProjectConfig([]byte("discovery:\n  test_base_classes:\n    - " + bad + "\n"))
		if err == nil {
			t.Errorf("ParseProjectConfig(test_base_classes=[%s]) error = nil, want rejection", bad)
		}
	}
}

// TestWriteOverlay_RoundTripsAndStaysMinimal proves the TUI overlay writer
// emits only the blocks actually set (yaml omitempty), never the untouched
// runner.yaml blocks, and that LoadProjectConfig reads it straight back --
// the core of the auto-saved-settings feature.
func TestWriteOverlay_RoundTripsAndStaysMinimal(t *testing.T) {
	var cfg ProjectConfig
	cfg.Discovery.TestBaseClasses = []string{"TestCase", "BaseServiceTest"}

	path := filepath.Join(t.TempDir(), "runner.local.yaml")
	if err := WriteOverlay(path, cfg); err != nil {
		t.Fatalf("WriteOverlay() error = %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read overlay: %v", err)
	}
	// Only the discovery block should appear -- no empty project/django/
	// interpreter/environment scaffolding.
	for _, unwanted := range []string{"project:", "django:", "interpreter:", "environment:"} {
		if strings.Contains(string(raw), unwanted) {
			t.Errorf("overlay unexpectedly contains %q block:\n%s", unwanted, raw)
		}
	}

	got, err := LoadProjectConfig(path)
	if err != nil {
		t.Fatalf("LoadProjectConfig(overlay) error = %v", err)
	}
	if !reflect.DeepEqual(got.Discovery.TestBaseClasses, cfg.Discovery.TestBaseClasses) {
		t.Errorf("round-tripped TestBaseClasses = %v, want %v", got.Discovery.TestBaseClasses, cfg.Discovery.TestBaseClasses)
	}
}

// TestParseProjectConfig_ValidSourceRoots proves discovery.source_roots
// parses as a relative-path list.
func TestParseProjectConfig_ValidSourceRoots(t *testing.T) {
	cfg, err := ParseProjectConfig([]byte("discovery:\n  source_roots:\n    - BackEnd/apps\n    - libs\n"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if !reflect.DeepEqual(cfg.Discovery.SourceRoots, []string{"BackEnd/apps", "libs"}) {
		t.Errorf("Discovery.SourceRoots = %v, want [BackEnd/apps libs]", cfg.Discovery.SourceRoots)
	}
}

// TestParseProjectConfig_RejectsUnsafeSourceRoot proves an absolute path or
// a ".." traversal is rejected -- source roots must stay within the project.
func TestParseProjectConfig_RejectsUnsafeSourceRoot(t *testing.T) {
	for _, bad := range []string{"/etc", "../outside", "a/../../b"} {
		_, err := ParseProjectConfig([]byte("discovery:\n  source_roots:\n    - " + bad + "\n"))
		if err == nil {
			t.Errorf("ParseProjectConfig(source_roots=[%s]) error = nil, want rejection", bad)
		}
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

// TestMergePersonal_InstallMergesGranularlyWithoutClobberingProfiles proves
// an overlay carrying only environment.install merges that block WITHOUT
// wiping the base runner.yaml's hand-written environment.profiles/providers
// -- the invariant that lets the in-app Settings panel toggle guided DB
// install without touching the rest of the environment config.
func TestMergePersonal_InstallMergesGranularlyWithoutClobberingProfiles(t *testing.T) {
	base := ProjectConfig{}
	base.Environment.Profiles = []ProfileSpec{{Name: "docker-pg"}}
	base.Environment.Providers = []ProviderSpec{{Name: "db", Type: "compose", ComposeFile: "docker-compose.yml"}}

	personal := ProjectConfig{}
	personal.Environment.Install.Enabled = true
	personal.Environment.Install.Engine = "postgres"

	merged := MergePersonal(base, personal)

	if !merged.Environment.Install.Enabled || merged.Environment.Install.Engine != "postgres" {
		t.Errorf("Environment.Install = %+v, want the personal install block applied", merged.Environment.Install)
	}
	if len(merged.Environment.Profiles) != 1 || merged.Environment.Profiles[0].Name != "docker-pg" {
		t.Errorf("Environment.Profiles = %+v, want the base profiles preserved (not clobbered)", merged.Environment.Profiles)
	}
	if len(merged.Environment.Providers) != 1 || merged.Environment.Providers[0].Name != "db" {
		t.Errorf("Environment.Providers = %+v, want the base providers preserved", merged.Environment.Providers)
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

func TestParseProjectConfig_ValidParallel(t *testing.T) {
	for _, v := range []string{"auto", "4", "1"} {
		cfg, err := ParseProjectConfig([]byte("django:\n  parallel: \"" + v + "\"\n"))
		if err != nil {
			t.Fatalf("ParseProjectConfig(parallel=%q) error = %v", v, err)
		}
		if cfg.Django.Parallel != v {
			t.Errorf("Django.Parallel = %q, want %q", cfg.Django.Parallel, v)
		}
	}
}

func TestParseProjectConfig_RejectsInvalidParallel(t *testing.T) {
	for _, v := range []string{"0", "-1", "nan", "2.5"} {
		_, err := ParseProjectConfig([]byte("django:\n  parallel: \"" + v + "\"\n"))
		if err == nil {
			t.Fatalf("ParseProjectConfig(parallel=%q) error = nil, want validation error", v)
		}
		if !strings.Contains(err.Error(), "django.parallel") {
			t.Errorf("parallel=%q error = %v, want it to name django.parallel", v, err)
		}
	}
}

func TestMergePersonal_PersonalParallelOverridesBase(t *testing.T) {
	base := ProjectConfig{}
	base.Django.Parallel = ""
	personal := ProjectConfig{}
	personal.Django.Parallel = "auto"

	merged := MergePersonal(base, personal)
	if merged.Django.Parallel != "auto" {
		t.Errorf("Django.Parallel = %q, want personal override %q", merged.Django.Parallel, "auto")
	}
}

func TestParseProjectConfig_ValidCoverage(t *testing.T) {
	cfg, err := ParseProjectConfig([]byte("coverage:\n  enabled: true\n"))
	if err != nil {
		t.Fatalf("ParseProjectConfig(coverage) error = %v", err)
	}
	if !cfg.Coverage.Enabled {
		t.Errorf("Coverage.Enabled = false, want true")
	}
}

func TestMergePersonal_PersonalCoverageOverridesBase(t *testing.T) {
	base := ProjectConfig{}
	personal := ProjectConfig{}
	personal.Coverage.Enabled = true

	merged := MergePersonal(base, personal)
	if !merged.Coverage.Enabled {
		t.Errorf("Coverage.Enabled = false, want personal override true")
	}
}
