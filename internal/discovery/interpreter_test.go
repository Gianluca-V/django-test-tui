package discovery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// lookPathSpy records the order and names of every call, returning path
// (or an error) per the canned responses map.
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

func TestInterpreterResolver_PrefersWindowsVenvOverEverythingElse(t *testing.T) {
	spy := &lookPathSpy{responses: map[string]string{"python3": "/usr/bin/python3"}}
	r := InterpreterResolver{
		GOOS:     "windows",
		LookPath: spy.LookPath,
	}

	got, err := r.Resolve("testdata/venv-windows")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	want, _ := filepath.Abs(filepath.Join("testdata/venv-windows", ".venv", "Scripts", "python.exe"))
	gotAbs, _ := filepath.Abs(got.Path)
	if gotAbs != want {
		t.Errorf("Resolve().Path = %q, want %q", gotAbs, want)
	}
	if len(got.Args) != 0 {
		t.Errorf("Resolve().Args = %v, want empty", got.Args)
	}
	if len(spy.calls) != 0 {
		t.Errorf("LookPath called %v, want zero calls -- venv must short-circuit everything else", spy.calls)
	}
}

func TestInterpreterResolver_PrefersPOSIXVenvOverEverythingElse(t *testing.T) {
	spy := &lookPathSpy{}
	r := InterpreterResolver{
		GOOS:     "linux",
		LookPath: spy.LookPath,
	}

	got, err := r.Resolve("testdata/venv-posix")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	want, _ := filepath.Abs(filepath.Join("testdata/venv-posix", ".venv", "bin", "python"))
	gotAbs, _ := filepath.Abs(got.Path)
	if gotAbs != want {
		t.Errorf("Resolve().Path = %q, want %q", gotAbs, want)
	}
}

func TestInterpreterResolver_FallsBackToPoetryWhenNoVenv(t *testing.T) {
	venvRoot := t.TempDir()
	exe := filepath.Join(venvRoot, "Scripts", "python.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}

	spy := &lookPathSpy{}
	r := InterpreterResolver{
		GOOS:     "windows",
		LookPath: spy.LookPath,
		ResolvePoetryEnv: func(projectDir string) (string, error) {
			return venvRoot, nil
		},
	}

	got, err := r.Resolve("testdata/poetry-project")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.Path != exe {
		t.Errorf("Resolve().Path = %q, want %q", got.Path, exe)
	}
	if len(spy.calls) != 0 {
		t.Errorf("LookPath called %v, want zero calls -- Poetry must short-circuit system lookup", spy.calls)
	}
}

func TestInterpreterResolver_FallsBackToPipenvWhenNoVenvNoPoetry(t *testing.T) {
	venvRoot := t.TempDir()
	exe := filepath.Join(venvRoot, "bin", "python")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := InterpreterResolver{
		GOOS:             "linux",
		LookPath:         (&lookPathSpy{}).LookPath,
		ResolvePoetryEnv: failingResolveEnv(t), // testdata/pipenv-project has no pyproject.toml
		ResolvePipenvEnv: func(projectDir string) (string, error) {
			return venvRoot, nil
		},
	}

	got, err := r.Resolve("testdata/pipenv-project")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.Path != exe {
		t.Errorf("Resolve().Path = %q, want %q", got.Path, exe)
	}
}

func TestInterpreterResolver_SkipsPoetryAndPipenvLookupWhenNoMarkerFiles(t *testing.T) {
	spy := &lookPathSpy{responses: map[string]string{"python3": "/usr/bin/python3"}}
	r := InterpreterResolver{
		GOOS:             "linux",
		LookPath:         spy.LookPath,
		ResolvePoetryEnv: failingResolveEnv(t),
		ResolvePipenvEnv: failingResolveEnv(t),
	}

	got, err := r.Resolve("testdata/plain-project")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.Path != "/usr/bin/python3" {
		t.Errorf("Resolve().Path = %q, want %q", got.Path, "/usr/bin/python3")
	}
}

func TestInterpreterResolver_FallsBackToSystemPython3(t *testing.T) {
	spy := &lookPathSpy{responses: map[string]string{"python3": "/usr/bin/python3"}}
	r := InterpreterResolver{GOOS: "linux", LookPath: spy.LookPath}

	got, err := r.Resolve("testdata/plain-project")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.Path != "/usr/bin/python3" {
		t.Errorf("Resolve().Path = %q, want %q", got.Path, "/usr/bin/python3")
	}
	if len(got.Args) != 0 {
		t.Errorf("Resolve().Args = %v, want empty for system python3", got.Args)
	}
}

func TestInterpreterResolver_FallsBackToSystemPythonWhenPython3Missing(t *testing.T) {
	// Triangulation: python3 absent, python present.
	spy := &lookPathSpy{responses: map[string]string{"python": "/usr/bin/python"}}
	r := InterpreterResolver{GOOS: "linux", LookPath: spy.LookPath}

	got, err := r.Resolve("testdata/plain-project")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.Path != "/usr/bin/python" {
		t.Errorf("Resolve().Path = %q, want %q", got.Path, "/usr/bin/python")
	}
}

func TestInterpreterResolver_WindowsFinalFallbackToPyDashThree(t *testing.T) {
	spy := &lookPathSpy{responses: map[string]string{"py": `C:\Windows\py.exe`}}
	r := InterpreterResolver{GOOS: "windows", LookPath: spy.LookPath}

	got, err := r.Resolve("testdata/plain-project")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.Path != `C:\Windows\py.exe` {
		t.Errorf("Resolve().Path = %q, want %q", got.Path, `C:\Windows\py.exe`)
	}
	if len(got.Args) != 1 || got.Args[0] != "-3" {
		t.Errorf("Resolve().Args = %v, want [\"-3\"]", got.Args)
	}
}

func TestInterpreterResolver_PyLauncherOnlyTriedAfterSystemPythonExhausted(t *testing.T) {
	spy := &lookPathSpy{responses: map[string]string{"py": `C:\Windows\py.exe`}}
	r := InterpreterResolver{GOOS: "windows", LookPath: spy.LookPath}

	if _, err := r.Resolve("testdata/plain-project"); err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}

	want := []string{"python3", "python", "py"}
	if len(spy.calls) != len(want) {
		t.Fatalf("LookPath call order = %v, want %v", spy.calls, want)
	}
	for i, name := range want {
		if spy.calls[i] != name {
			t.Errorf("LookPath call[%d] = %q, want %q (order: %v)", i, spy.calls[i], name, spy.calls)
		}
	}
}

func TestInterpreterResolver_POSIXNeverTriesPyLauncherEvenIfAvailable(t *testing.T) {
	// The `py` launcher is banned for venv resolution and is a
	// Windows-only final tier -- it must never be attempted on POSIX,
	// even if a "py" binary happens to be on PATH (e.g. a user-installed
	// alias).
	spy := &lookPathSpy{responses: map[string]string{"py": "/usr/local/bin/py"}}
	r := InterpreterResolver{GOOS: "linux", LookPath: spy.LookPath}

	_, err := r.Resolve("testdata/plain-project")
	if !errors.Is(err, ErrNoInterpreterFound) {
		t.Fatalf("Resolve() error = %v, want ErrNoInterpreterFound", err)
	}
	for _, call := range spy.calls {
		if call == "py" {
			t.Fatalf("LookPath(\"py\") was called on GOOS=linux; calls = %v", spy.calls)
		}
	}
}

func TestInterpreterResolver_NoInterpreterFoundReturnsActionableError(t *testing.T) {
	spy := &lookPathSpy{}
	r := InterpreterResolver{GOOS: "linux", LookPath: spy.LookPath}

	_, err := r.Resolve("testdata/plain-project")
	if !errors.Is(err, ErrNoInterpreterFound) {
		t.Fatalf("Resolve() error = %v, want it to wrap ErrNoInterpreterFound", err)
	}
}
