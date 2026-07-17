package main

import (
	"errors"
	"reflect"
	"testing"
)

// fakeCommandRunner records every invocation and returns a canned
// (output, error) pair -- this is the injectable system boundary the
// go-testing skill calls for: poetryEnvPath/pipenvEnvPath must never shell
// out to a real `poetry`/`pipenv` binary in a unit test.
type fakeCommandRunner struct {
	output []byte
	err    error

	calls []recordedCall
}

type recordedCall struct {
	name string
	dir  string
	args []string
}

func (f *fakeCommandRunner) run(name, dir string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, recordedCall{name: name, dir: dir, args: append([]string(nil), args...)})
	return f.output, f.err
}

func TestPoetryEnvPath_RunsPoetryEnvInfoPathInProjectDir(t *testing.T) {
	fake := &fakeCommandRunner{output: []byte("/home/x/.cache/pypoetry/virtualenvs/proj-abc\n")}

	got, err := poetryEnvPath(fake.run)("/home/x/proj")
	if err != nil {
		t.Fatalf("poetryEnvPath() error = %v", err)
	}
	if got != "/home/x/.cache/pypoetry/virtualenvs/proj-abc" {
		t.Fatalf("poetryEnvPath() = %q, want trimmed output", got)
	}

	want := []recordedCall{{name: "poetry", dir: "/home/x/proj", args: []string{"env", "info", "--path"}}}
	if !reflect.DeepEqual(fake.calls, want) {
		t.Fatalf("commandRunner calls = %+v, want %+v", fake.calls, want)
	}
}

func TestPoetryEnvPath_PropagatesCommandError(t *testing.T) {
	wantErr := errors.New("exec: \"poetry\": executable file not found in $PATH")
	fake := &fakeCommandRunner{err: wantErr}

	_, err := poetryEnvPath(fake.run)("/home/x/proj")
	if !errors.Is(err, wantErr) {
		t.Fatalf("poetryEnvPath() error = %v, want it to wrap %v", err, wantErr)
	}
}

func TestPipenvEnvPath_RunsPipenvVenvInProjectDir(t *testing.T) {
	fake := &fakeCommandRunner{output: []byte("/home/x/.local/share/virtualenvs/proj-xyz\n")}

	got, err := pipenvEnvPath(fake.run)("/home/x/proj")
	if err != nil {
		t.Fatalf("pipenvEnvPath() error = %v", err)
	}
	if got != "/home/x/.local/share/virtualenvs/proj-xyz" {
		t.Fatalf("pipenvEnvPath() = %q, want trimmed output", got)
	}

	want := []recordedCall{{name: "pipenv", dir: "/home/x/proj", args: []string{"--venv"}}}
	if !reflect.DeepEqual(fake.calls, want) {
		t.Fatalf("commandRunner calls = %+v, want %+v", fake.calls, want)
	}
}

func TestPipenvEnvPath_PropagatesCommandError(t *testing.T) {
	wantErr := errors.New("exec: \"pipenv\": executable file not found in $PATH")
	fake := &fakeCommandRunner{err: wantErr}

	_, err := pipenvEnvPath(fake.run)("/home/x/proj")
	if !errors.Is(err, wantErr) {
		t.Fatalf("pipenvEnvPath() error = %v, want it to wrap %v", err, wantErr)
	}
}

// TestNewInterpreterResolver_WiresRealResolveFuncs proves the zero-value
// discovery.InterpreterResolver{} gap (carried forward from PR1d/1e) is
// actually closed: the resolver constructed by cmd/runner must have
// non-nil ResolvePoetryEnv/ResolvePipenvEnv funcs, not the zero-value
// defaults that silently skip Poetry/Pipenv projects.
func TestNewInterpreterResolver_WiresRealResolveFuncs(t *testing.T) {
	r := newInterpreterResolver()
	if r.ResolvePoetryEnv == nil {
		t.Fatalf("newInterpreterResolver().ResolvePoetryEnv = nil, want a real resolver func")
	}
	if r.ResolvePipenvEnv == nil {
		t.Fatalf("newInterpreterResolver().ResolvePipenvEnv = nil, want a real resolver func")
	}
}
