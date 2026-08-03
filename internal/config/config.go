package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// validParallel reports whether v is an accepted django.parallel value:
// "auto" (one worker per CPU) or a positive integer. Empty is handled by the
// caller (it means "off").
func validParallel(v string) bool {
	if v == "auto" {
		return true
	}
	n, err := strconv.Atoi(v)
	return err == nil && n > 0
}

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

		// ManagePy overrides the Django management-command entrypoint
		// filename (default "manage.py"). Set this for projects that invoke
		// Django through a hand-rolled script (e.g. a "main.py" that tweaks
		// sys.path then calls execute_from_command_line) instead of the
		// conventional manage.py. Must be a plain filename in the project
		// root -- no path separators (see Validate). Empty falls back to
		// auto-detection (manage.py, then a validated main.py; see
		// discovery.ResolveProject).
		ManagePy string `yaml:"manage_py,omitempty"`

		// TestArgs are extra flags appended verbatim to the `manage.py test`
		// invocation (and the degraded fallback re-run), e.g. ["--keepdb"] to
		// reuse the test database between runs. Each entry is one token (no
		// embedded spaces). Empty adds nothing. For parallel execution prefer
		// the dedicated Parallel field below (it drives the run screen's
		// degradation notice) rather than putting "--parallel" here.
		TestArgs []string `yaml:"test_args,omitempty"`

		// Parallel enables Django's parallel test execution (`manage.py test
		// --parallel <N>`), which runs the suite across worker processes for a
		// large speedup. Valid values: "" (off, the default), "auto" (one
		// worker per CPU), or a positive integer. NOTE the tradeoff: in
		// parallel mode Django replays each worker's results in the parent
		// process, so per-test duration arrives as 0 and per-test captured
		// stdout/stderr is untagged -- only outcomes, failure tracebacks, and
		// the total stay accurate (the run screen surfaces this). Requires the
		// `tblib` package in the target project's environment, or Django
		// silently falls back to serial execution.
		Parallel string `yaml:"parallel,omitempty"`
	} `yaml:"django,omitempty"`

	Interpreter struct {
		// Path overrides the interpreter that would otherwise be
		// auto-resolved (environment.DefaultResolver).
		Path string `yaml:"path,omitempty"`
	} `yaml:"interpreter,omitempty"`

	Discovery struct {
		// TestBaseClasses declares extra base-class names that mark a class
		// as a test class during Django discovery. The static AST scanner
		// already treats any class whose direct base name contains
		// "TestCase" (TestCase, APITestCase, SimpleTestCase, ...) as a test
		// class; list here any CUSTOM bases your tests inherit from whose
		// name does not (e.g. BaseServiceTest) -- the scanner cannot follow that
		// base's own inheritance across files, so it must be declared.
		// Supports multiple entries, since different apps may inherit from
		// different bases. Empty preserves the built-in behavior.
		TestBaseClasses []string `yaml:"test_base_classes,omitempty"`

		// SourceRoots lists directories (relative to the project root) that
		// the target project adds to sys.path -- e.g. a main.py that does
		// sys.path.append("BackEnd/apps"). Discovery computes each test
		// module's dotted id relative to the deepest matching source root, so
		// the ids match how the target actually imports the module
		// ("users.tests", not "BackEnd.apps.users.tests") and the run
		// selection Django receives resolves instead of raising
		// ModuleNotFoundError/AttributeError. Empty keeps ids
		// project-root-relative (the default for a standard layout).
		SourceRoots []string `yaml:"source_roots,omitempty"`
	} `yaml:"discovery,omitempty"`

	// Coverage enables line-coverage measurement: the Django run is wrapped
	// in `python -m coverage run`, and a post-run `coverage json` report is
	// parsed and shown in the Coverage panel (total + per-file). Requires the
	// `coverage` package in the target project's environment. Off by default
	// (zero overhead). Only the Django engine measures coverage; pytest builds
	// its own invocation and ignores this for now.
	Coverage struct {
		// Enabled turns coverage measurement on.
		Enabled bool `yaml:"enabled,omitempty"`
	} `yaml:"coverage,omitempty"`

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
	if c.Django.ManagePy != "" {
		if strings.TrimSpace(c.Django.ManagePy) == "" {
			return fmt.Errorf("config: django.manage_py must not be blank")
		}
		if strings.ContainsAny(c.Django.ManagePy, `/\`) || c.Django.ManagePy == ".." {
			return fmt.Errorf("config: django.manage_py must be a plain filename in the project root with no path separators, got %q", c.Django.ManagePy)
		}
	}
	if c.Django.Parallel != "" && !validParallel(c.Django.Parallel) {
		return fmt.Errorf("config: django.parallel must be \"auto\" or a positive integer, got %q", c.Django.Parallel)
	}
	for i, arg := range c.Django.TestArgs {
		if strings.TrimSpace(arg) == "" {
			return fmt.Errorf("config: django.test_args[%d] must not be blank", i)
		}
		if strings.ContainsAny(arg, " \t\n\r") {
			return fmt.Errorf("config: django.test_args[%d] must be a single token with no whitespace, got %q", i, arg)
		}
	}
	if c.Interpreter.Path != "" && strings.TrimSpace(c.Interpreter.Path) == "" {
		return fmt.Errorf("config: interpreter.path must not be blank")
	}
	for i, name := range c.Discovery.TestBaseClasses {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("config: discovery.test_base_classes[%d] must not be blank", i)
		}
		if strings.ContainsAny(name, " \t\n\r") {
			return fmt.Errorf("config: discovery.test_base_classes[%d] must be a bare class name with no whitespace, got %q", i, name)
		}
	}
	for i, root := range c.Discovery.SourceRoots {
		if strings.TrimSpace(root) == "" {
			return fmt.Errorf("config: discovery.source_roots[%d] must not be blank", i)
		}
		if filepath.IsAbs(root) || strings.HasPrefix(root, "/") || strings.HasPrefix(root, "\\") {
			return fmt.Errorf("config: discovery.source_roots[%d] must be relative to the project root, got %q", i, root)
		}
		for _, seg := range strings.FieldsFunc(root, func(r rune) bool { return r == '/' || r == '\\' }) {
			if seg == ".." {
				return fmt.Errorf("config: discovery.source_roots[%d] must not escape the project root with \"..\", got %q", i, root)
			}
		}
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
	if personal.Django.ManagePy != "" {
		merged.Django.ManagePy = personal.Django.ManagePy
	}
	if len(personal.Django.TestArgs) > 0 {
		merged.Django.TestArgs = personal.Django.TestArgs
	}
	if personal.Django.Parallel != "" {
		merged.Django.Parallel = personal.Django.Parallel
	}
	if personal.Coverage.Enabled {
		merged.Coverage.Enabled = personal.Coverage.Enabled
	}
	if personal.Interpreter.Path != "" {
		merged.Interpreter.Path = personal.Interpreter.Path
	}
	if len(personal.Discovery.TestBaseClasses) > 0 {
		merged.Discovery.TestBaseClasses = personal.Discovery.TestBaseClasses
	}
	if len(personal.Discovery.SourceRoots) > 0 {
		merged.Discovery.SourceRoots = personal.Discovery.SourceRoots
	}
	// Merge the Environment sub-blocks granularly (only the ones personal
	// actually sets), never the whole Environment -- so an overlay carrying
	// just install (or just the generated DB profile/providers) never
	// clobbers the base runner.yaml's other environment config.
	if personal.Environment.Install.Enabled || personal.Environment.Install.Engine != "" {
		merged.Environment.Install = personal.Environment.Install
	}
	if len(personal.Environment.Providers) > 0 {
		merged.Environment.Providers = personal.Environment.Providers
	}
	if len(personal.Environment.Profiles) > 0 {
		merged.Environment.Profiles = personal.Environment.Profiles
	}
	return merged
}

// overlayHeader is prepended to every TUI-written overlay file so a human
// who opens it understands it is machine-managed.
const overlayHeader = "# Auto-generated by django-test-tui from the in-app Settings panel.\n" +
	"# It is merged on top of runner.yaml; you may commit it to share settings\n" +
	"# with your team, or gitignore it to keep them personal. Hand edits here\n" +
	"# are preserved on load but may be rewritten the next time you save from the TUI.\n"

// WriteOverlay marshals cfg to YAML and writes it to path -- the
// TUI-managed overlay file (e.g. runner.local.yaml) that main.go merges on
// top of the hand-written runner.yaml via LoadWithPersonal. Only non-zero
// blocks are emitted (yaml omitempty/isZero), so an overlay carrying just
// discovery.test_base_classes stays minimal and never clobbers the user's
// hand-written runner.yaml (a separate file). The parent directory must
// already exist (it is the project root the TUI was launched in).
func WriteOverlay(path string, cfg ProjectConfig) error {
	body, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("config: marshal overlay: %w", err)
	}
	data := append([]byte(overlayHeader), body...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("config: write overlay %s: %w", path, err)
	}
	return nil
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
