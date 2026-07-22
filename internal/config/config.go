package config

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// ProjectConfig is the Phase-1 minimal runner.yaml schema: only what
// Phase 1 needs (project path, Django settings module override,
// interpreter override). Every field is optional -- a missing or empty
// runner.yaml is valid and falls back to auto-detection (see
// internal/discovery).
type ProjectConfig struct {
	Project struct {
		// Path overrides the Django project root that would otherwise be
		// auto-detected (discovery.FindProjectRoot).
		Path string `yaml:"path,omitempty"`

		// Engine overrides engine auto-detection/coexistence-prompt with an
		// explicit choice -- "django" or "pytest" (spec: engine-selection,
		// "runner.yaml override skips prompt"). Empty means "auto-detect".
		Engine string `yaml:"engine,omitempty"`
	} `yaml:"project,omitempty"`

	Django struct {
		// SettingsModule overrides DJANGO_SETTINGS_MODULE.
		SettingsModule string `yaml:"settings_module,omitempty"`
	} `yaml:"django,omitempty"`

	Interpreter struct {
		// Path overrides the interpreter that would otherwise be
		// auto-resolved (environment.DefaultResolver).
		Path string `yaml:"path,omitempty"`
	} `yaml:"interpreter,omitempty"`

	// Environment is the Phase-3 additive schema extension: named
	// profiles composing an interpreter, settings module, and an ordered
	// list of setup/teardown providers (see environment.go). A zero-value
	// Environment (the "environment" key absent, or an empty block)
	// preserves exact pre-Phase-3 behavior (spec: Non-Regression).
	Environment EnvironmentConfig `yaml:"environment,omitempty"`
}

// ParseProjectConfig parses and validates runner.yaml content. Unknown
// top-level or nested fields are rejected (yaml.v3 strict/KnownFields
// mode) so a typo'd key (e.g. "djago" instead of "django") fails fast
// with an actionable error instead of silently being ignored -- this is
// what makes the "Invalid config blocks launch" spec scenario ("runner.yaml
// has an invalid field") detectable at all, since every field is
// otherwise optional.
//
// Empty (or whitespace-only) content is valid and returns the zero-value
// ProjectConfig -- an empty runner.yaml is equivalent to no runner.yaml
// (spec: "No config present" uses defaults).
func ParseProjectConfig(data []byte) (ProjectConfig, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return ProjectConfig{}, nil
	}

	var cfg ProjectConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return ProjectConfig{}, fmt.Errorf("config: parse runner.yaml: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return ProjectConfig{}, err
	}
	return cfg, nil
}

// Validate checks the Phase-1 minimal invariants: any field that is
// present must not be blank (whitespace-only), and django.settings_module
// must be a dotted module path with no whitespace.
func (c ProjectConfig) Validate() error {
	if c.Project.Path != "" && strings.TrimSpace(c.Project.Path) == "" {
		return fmt.Errorf("config: project.path must not be blank")
	}
	if c.Project.Engine != "" && c.Project.Engine != "django" && c.Project.Engine != "pytest" {
		return fmt.Errorf("config: project.engine must be one of \"django\", \"pytest\", got %q", c.Project.Engine)
	}
	if c.Django.SettingsModule != "" && strings.ContainsAny(c.Django.SettingsModule, " \t\n\r") {
		return fmt.Errorf("config: django.settings_module must be a dotted module path with no whitespace, got %q", c.Django.SettingsModule)
	}
	if c.Interpreter.Path != "" && strings.TrimSpace(c.Interpreter.Path) == "" {
		return fmt.Errorf("config: interpreter.path must not be blank")
	}
	if err := c.Environment.Validate(); err != nil {
		return err
	}
	return nil
}

// LoadProjectConfig reads and parses the runner.yaml at path. A missing
// file is not an error -- it returns the zero-value ProjectConfig,
// matching the "No config present" spec scenario (defaults, TUI still
// launches).
func LoadProjectConfig(path string) (ProjectConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ProjectConfig{}, nil
		}
		return ProjectConfig{}, fmt.Errorf("config: read %s: %w", path, err)
	}
	return ParseProjectConfig(data)
}

// MergePersonal overlays every non-empty field of personal onto base,
// leaving base's own value untouched wherever personal's is empty. Used
// to apply the optional, untracked personal config on top of the
// project's runner.yaml.
func MergePersonal(base, personal ProjectConfig) ProjectConfig {
	merged := base
	if personal.Project.Path != "" {
		merged.Project.Path = personal.Project.Path
	}
	if personal.Project.Engine != "" {
		merged.Project.Engine = personal.Project.Engine
	}
	if personal.Django.SettingsModule != "" {
		merged.Django.SettingsModule = personal.Django.SettingsModule
	}
	if personal.Interpreter.Path != "" {
		merged.Interpreter.Path = personal.Interpreter.Path
	}
	return merged
}

// LoadWithPersonal loads projectPath (runner.yaml) and overlays
// personalPath on top via MergePersonal. A missing personal file is not
// an error -- it simply contributes no overrides. Both files, when
// present, are independently validated by LoadProjectConfig before being
// merged.
func LoadWithPersonal(projectPath, personalPath string) (ProjectConfig, error) {
	base, err := LoadProjectConfig(projectPath)
	if err != nil {
		return ProjectConfig{}, err
	}
	personal, err := LoadProjectConfig(personalPath)
	if err != nil {
		return ProjectConfig{}, err
	}
	return MergePersonal(base, personal), nil
}
