package environment

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// lookPathSpy records the order and names of every call, returning path
// (or an error) per the canned responses map -- mirrors the retired
// discovery.InterpreterResolver's own test double (relocated here as part
// of the Phase-3 interpreter-resolution move).
type lookPathSpy struct {
	responses map[string]string
	calls     []string
}

func (s *lookPathSpy) LookPath(name string) (string, error) {
	s.calls = append(s.calls, name)
	if path, ok := s.responses[name]; ok {
		return path, nil
	}
	return "", errors.New("exec: \"" + name + "\": executable file not found in $PATH")
}

func failingResolveEnv(t *testing.T) func(string) (string, error) {
	t.Helper()
	return func(projectDir string) (string, error) {
		t.Fatalf("resolver called for %q but the marker file should not be present", projectDir)
		return "", nil
	}
}

func TestDefaultResolver_DetectsVenvOnWindows(t *testing.T) {
	spy := &lookPathSpy{}
	r := DefaultResolver{ProjectDir: "testdata/venv-windows", GOOS: "windows", LookPath: spy.LookPath}

	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Detect() = %+v, want exactly 1 interpreter (venv only, nothing else on PATH)", got)
	}
	want, _ := filepath.Abs(filepath.Join("testdata/venv-windows", ".venv", "Scripts", "python.exe"))
	gotAbs, _ := filepath.Abs(got[0].Path)
	if gotAbs != want {
		t.Errorf("Detect()[0].Path = %q, want %q", gotAbs, want)
	}
	if got[0].Source != "venv" {
		t.Errorf("Detect()[0].Source = %q, want %q", got[0].Source, "venv")
	}
	if len(got[0].Args) != 0 {
		t.Errorf("Detect()[0].Args = %v, want empty", got[0].Args)
	}
}

func TestDefaultResolver_DetectsVenvOnPOSIX(t *testing.T) {
	spy := &lookPathSpy{}
	r := DefaultResolver{ProjectDir: "testdata/venv-posix", GOOS: "linux", LookPath: spy.LookPath}

	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Detect() = %+v, want exactly 1 interpreter", got)
	}
	want, _ := filepath.Abs(filepath.Join("testdata/venv-posix", ".venv", "bin", "python"))
	gotAbs, _ := filepath.Abs(got[0].Path)
	if gotAbs != want {
		t.Errorf("Detect()[0].Path = %q, want %q", gotAbs, want)
	}
}

func TestDefaultResolver_DetectsPoetryWhenMarkerPresent(t *testing.T) {
	venvRoot := t.TempDir()
	exe := filepath.Join(venvRoot, "Scripts", "python.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}

	spy := &lookPathSpy{}
	r := DefaultResolver{
		ProjectDir: "testdata/poetry-project",
		GOOS:       "windows",
		LookPath:   spy.LookPath,
		ResolvePoetryEnv: func(projectDir string) (string, error) {
			return venvRoot, nil
		},
	}

	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Detect() = %+v, want exactly 1 interpreter (poetry only, no venv, nothing else on PATH)", got)
	}
	if got[0].Path != exe {
		t.Errorf("Detect()[0].Path = %q, want %q", got[0].Path, exe)
	}
	if got[0].Source != "poetry" {
		t.Errorf("Detect()[0].Source = %q, want %q", got[0].Source, "poetry")
	}
}

func TestDefaultResolver_DetectsPipenvWhenMarkerPresent(t *testing.T) {
	venvRoot := t.TempDir()
	exe := filepath.Join(venvRoot, "bin", "python")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := DefaultResolver{
		ProjectDir:       "testdata/pipenv-project",
		GOOS:             "linux",
		LookPath:         (&lookPathSpy{}).LookPath,
		ResolvePoetryEnv: failingResolveEnv(t), // testdata/pipenv-project has no pyproject.toml
		ResolvePipenvEnv: func(projectDir string) (string, error) {
			return venvRoot, nil
		},
	}

	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(got) != 1 || got[0].Path != exe || got[0].Source != "pipenv" {
		t.Fatalf("Detect() = %+v, want exactly 1 pipenv interpreter at %q", got, exe)
	}
}

func TestDefaultResolver_SkipsPoetryAndPipenvLookupWhenNoMarkerFiles(t *testing.T) {
	spy := &lookPathSpy{responses: map[string]string{"python3": "/usr/bin/python3"}}
	r := DefaultResolver{
		ProjectDir:       "testdata/plain-project",
		GOOS:             "linux",
		LookPath:         spy.LookPath,
		ResolvePoetryEnv: failingResolveEnv(t),
		ResolvePipenvEnv: failingResolveEnv(t),
	}

	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(got) != 1 || got[0].Path != "/usr/bin/python3" {
		t.Fatalf("Detect() = %+v, want exactly 1 system python3 interpreter", got)
	}
}

func TestDefaultResolver_DetectsSystemPython3AndPythonAsSeparateEntries(t *testing.T) {
	// Triangulation vs. the retired discovery.InterpreterResolver's
	// first-match-wins behavior: the environment picker (spec:
	// environment-manager, "multiple interpreters found") needs every
	// real option listed, not just the highest-priority one, so both
	// system tiers are reported when both resolve.
	spy := &lookPathSpy{responses: map[string]string{
		"python3": "/usr/bin/python3",
		"python":  "/usr/bin/python",
	}}
	r := DefaultResolver{ProjectDir: "testdata/plain-project", GOOS: "linux", LookPath: spy.LookPath}

	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Detect() = %+v, want 2 interpreters (python3 and python)", got)
	}
	if got[0].Source != "system (python3)" || got[1].Source != "system (python)" {
		t.Errorf("Detect() sources = [%q, %q], want [\"system (python3)\", \"system (python)\"]", got[0].Source, got[1].Source)
	}
}

func TestDefaultResolver_DetectsMultipleInterpretersTogether_VenvPlusSystemPython(t *testing.T) {
	// The spec's "Multiple interpreters found" scenario: a venv AND a
	// system interpreter are both real, independently selectable options
	// -- Detect must not short-circuit after finding the highest-priority
	// tier the way the retired first-match-wins Resolve() did.
	spy := &lookPathSpy{responses: map[string]string{"python3": "/usr/bin/python3"}}
	r := DefaultResolver{ProjectDir: "testdata/venv-posix", GOOS: "linux", LookPath: spy.LookPath}

	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Detect() = %+v, want 2 interpreters (venv + system python3)", got)
	}
	if got[0].Source != "venv" {
		t.Errorf("Detect()[0].Source = %q, want %q (venv stays first/default)", got[0].Source, "venv")
	}
	if got[1].Source != "system (python3)" {
		t.Errorf("Detect()[1].Source = %q, want %q", got[1].Source, "system (python3)")
	}
}

func TestDefaultResolver_WindowsIncludesPyLauncherFallbackTier(t *testing.T) {
	spy := &lookPathSpy{responses: map[string]string{"py": `C:\Windows\py.exe`}}
	r := DefaultResolver{ProjectDir: "testdata/plain-project", GOOS: "windows", LookPath: spy.LookPath}

	got, err := r.Detect()
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if len(got) != 1 || got[0].Path != `C:\Windows\py.exe` {
		t.Fatalf("Detect() = %+v, want exactly 1 py-launcher interpreter", got)
	}
	if len(got[0].Args) != 1 || got[0].Args[0] != "-3" {
		t.Errorf("Detect()[0].Args = %v, want [\"-3\"]", got[0].Args)
	}
	if got[0].Source != "py launcher (-3)" {
		t.Errorf("Detect()[0].Source = %q, want %q", got[0].Source, "py launcher (-3)")
	}
}

func TestDefaultResolver_POSIXNeverIncludesPyLauncherEvenIfAvailable(t *testing.T) {
	spy := &lookPathSpy{responses: map[string]string{"py": "/usr/local/bin/py"}}
	r := DefaultResolver{ProjectDir: "testdata/plain-project", GOOS: "linux", LookPath: spy.LookPath}

	got, err := r.Detect()
	if !errors.Is(err, ErrNoInterpreterFound) {
		t.Fatalf("Detect() error = %v, want ErrNoInterpreterFound (nothing else resolvable)", err)
	}
	if len(got) != 0 {
		t.Fatalf("Detect() = %+v, want empty", got)
	}
	for _, call := range spy.calls {
		if call == "py" {
			t.Fatalf("LookPath(\"py\") was called on GOOS=linux; calls = %v", spy.calls)
		}
	}
}

func TestDefaultResolver_NoInterpreterFoundReturnsActionableError(t *testing.T) {
	spy := &lookPathSpy{}
	r := DefaultResolver{ProjectDir: "testdata/plain-project", GOOS: "linux", LookPath: spy.LookPath}

	got, err := r.Detect()
	if !errors.Is(err, ErrNoInterpreterFound) {
		t.Fatalf("Detect() error = %v, want it to wrap ErrNoInterpreterFound", err)
	}
	if len(got) != 0 {
		t.Fatalf("Detect() = %+v, want empty on error", got)
	}
}

func TestDefaultResolver_SettingsModules_ReturnsConfiguredValue(t *testing.T) {
	dir := t.TempDir()
	yaml := "django:\n  settings_module: \"myproj.settings\"\n"
	if err := os.WriteFile(filepath.Join(dir, "runner.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	r := DefaultResolver{ProjectDir: dir}
	got, err := r.SettingsModules()
	if err != nil {
		t.Fatalf("SettingsModules() error = %v", err)
	}
	if len(got) != 1 || got[0] != "myproj.settings" {
		t.Fatalf("SettingsModules() = %v, want [\"myproj.settings\"]", got)
	}
}

func TestDefaultResolver_SettingsModules_EmptyWhenNoConfig(t *testing.T) {
	r := DefaultResolver{ProjectDir: t.TempDir()}
	got, err := r.SettingsModules()
	if err != nil {
		t.Fatalf("SettingsModules() error = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("SettingsModules() = %v, want empty (no runner.yaml present)", got)
	}
}

func TestDefaultResolver_SettingsModules_PropagatesConfigParseError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "runner.yaml"), []byte("not: [valid"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := DefaultResolver{ProjectDir: dir}
	if _, err := r.SettingsModules(); err == nil {
		t.Fatal("SettingsModules() error = nil, want a parse error surfaced from a malformed runner.yaml")
	}
}
