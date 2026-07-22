package orchestration

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestShellInvocation covers spec "Cross-platform execution": Windows uses
// cmd /C, Debian (and other non-Windows) uses sh -c. goos is threaded as a
// parameter (instead of reading runtime.GOOS) so both branches are
// table-tested from a single host.
func TestShellInvocation(t *testing.T) {
	tests := []struct {
		name     string
		goos     string
		command  string
		wantName string
		wantArgs []string
	}{
		{
			name:     "windows uses cmd /C",
			goos:     "windows",
			command:  "echo hi",
			wantName: "cmd",
			wantArgs: []string{"/C", "echo hi"},
		},
		{
			name:     "linux uses sh -c",
			goos:     "linux",
			command:  "echo hi",
			wantName: "sh",
			wantArgs: []string{"-c", "echo hi"},
		},
		{
			name:     "darwin also uses sh -c (non-windows default)",
			goos:     "darwin",
			command:  "echo hi",
			wantName: "sh",
			wantArgs: []string{"-c", "echo hi"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotName, gotArgs := shellInvocationFor(tt.goos, tt.command)
			if gotName != tt.wantName {
				t.Errorf("shellInvocationFor(%q, ...) name = %q, want %q", tt.goos, gotName, tt.wantName)
			}
			if len(gotArgs) != len(tt.wantArgs) {
				t.Fatalf("shellInvocationFor(%q, ...) args = %v, want %v", tt.goos, gotArgs, tt.wantArgs)
			}
			for i := range gotArgs {
				if gotArgs[i] != tt.wantArgs[i] {
					t.Errorf("shellInvocationFor(%q, ...) args[%d] = %q, want %q", tt.goos, i, gotArgs[i], tt.wantArgs[i])
				}
			}
		})
	}
}

// TestCommandProvider_Setup_Success covers a zero-exit command succeeding.
func TestCommandProvider_Setup_Success(t *testing.T) {
	p := &CommandProvider{NameStr: "ok", SetupCmd: "exit 0"}
	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() error = %v, want nil", err)
	}
}

// TestCommandProvider_Setup_NonZeroExitFails covers spec "Non-zero exit is
// a failure".
func TestCommandProvider_Setup_NonZeroExitFails(t *testing.T) {
	p := &CommandProvider{NameStr: "fail", SetupCmd: "exit 1"}
	err := p.Setup(context.Background())
	if err == nil {
		t.Fatal("Setup() error = nil, want non-nil for exit code 1")
	}
}

// TestCommandProvider_Setup_CwdHonored covers spec "Command runs with
// cwd/env": the command is executed with the configured working directory.
func TestCommandProvider_Setup_CwdHonored(t *testing.T) {
	dir := t.TempDir()
	p := &CommandProvider{
		NameStr:  "cwd",
		SetupCmd: "echo marker > out.txt",
		Dir:      dir,
	}
	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() error = %v, want nil", err)
	}
	out, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil {
		t.Fatalf("expected out.txt written under configured cwd %s: %v", dir, err)
	}
	if !strings.Contains(string(out), "marker") {
		t.Fatalf("out.txt content = %q, want it to contain %q", out, "marker")
	}
}

// TestCommandProvider_Setup_EnvInjected covers spec "Command runs with
// cwd/env": configured env vars are visible to the child process.
func TestCommandProvider_Setup_EnvInjected(t *testing.T) {
	dir := t.TempDir()
	echoVar := "echo $FOO > out.txt"
	if runtime.GOOS == "windows" {
		echoVar = "echo %FOO% > out.txt"
	}
	p := &CommandProvider{
		NameStr:  "env",
		SetupCmd: echoVar,
		Dir:      dir,
		Env:      []string{"FOO=injected-value"},
	}
	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() error = %v, want nil", err)
	}
	out, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil {
		t.Fatalf("expected out.txt: %v", err)
	}
	if !strings.Contains(string(out), "injected-value") {
		t.Fatalf("out.txt content = %q, want it to contain %q (FOO env var)", out, "injected-value")
	}
}

// TestCommandProvider_Setup_TimeoutKillsProcess covers spec "Timeout kills
// process": a command that outlives its timeout is killed and Setup returns
// an error, well before the command's own full duration would elapse.
func TestCommandProvider_Setup_TimeoutKillsProcess(t *testing.T) {
	sleepCmd := "sleep 5"
	if runtime.GOOS == "windows" {
		// ping -n 6 against localhost with a 1s spacing runs ~5s without
		// depending on PowerShell/Start-Sleep being present.
		sleepCmd = "ping -n 6 127.0.0.1 > NUL"
	}
	p := &CommandProvider{
		NameStr:  "slow",
		SetupCmd: sleepCmd,
		Timeout:  200 * time.Millisecond,
	}
	start := time.Now()
	err := p.Setup(context.Background())
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Setup() error = nil, want timeout error")
	}
	if !strings.Contains(err.Error(), "timeout") && !strings.Contains(err.Error(), "timed out") {
		t.Errorf("Setup() error = %v, want it to mention timeout", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Setup() took %s, want well under the command's full ~5s duration (process should have been killed)", elapsed)
	}
}

// TestCommandProvider_Teardown_UsesTeardownCmd verifies the Teardown method
// runs the configured teardown command, independent of Setup.
func TestCommandProvider_Teardown_UsesTeardownCmd(t *testing.T) {
	dir := t.TempDir()
	p := &CommandProvider{
		NameStr:     "teardown",
		SetupCmd:    "exit 0",
		TeardownCmd: "echo down > out.txt",
		Dir:         dir,
	}
	if err := p.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown() error = %v, want nil", err)
	}
	out, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil {
		t.Fatalf("expected out.txt written by TeardownCmd: %v", err)
	}
	if !strings.Contains(string(out), "down") {
		t.Fatalf("out.txt content = %q, want it to contain %q", out, "down")
	}
}

// TestCommandProvider_Teardown_EmptyIsNoop verifies an absent TeardownCmd is
// a successful no-op (mirrors NoopProvider semantics for providers that
// only need Setup).
func TestCommandProvider_Teardown_EmptyIsNoop(t *testing.T) {
	p := &CommandProvider{NameStr: "no-teardown", SetupCmd: "exit 0"}
	if err := p.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown() error = %v, want nil for empty TeardownCmd", err)
	}
}

// TestScriptProvider_Setup_RunsScriptFile covers "script providers" running
// a real file on disk via the OS-appropriate auto invocation.
func TestScriptProvider_Setup_RunsScriptFile(t *testing.T) {
	dir := t.TempDir()
	var scriptPath, content string
	if runtime.GOOS == "windows" {
		scriptPath = filepath.Join(dir, "setup.bat")
		content = "@echo off\r\necho script-ran> out.txt\r\n"
	} else {
		scriptPath = filepath.Join(dir, "setup.sh")
		content = "#!/bin/sh\necho script-ran > out.txt\n"
	}
	if err := os.WriteFile(scriptPath, []byte(content), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	p := &ScriptProvider{
		NameStr:     "script",
		SetupScript: scriptPath,
		Dir:         dir,
	}
	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() error = %v, want nil", err)
	}
	out, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil {
		t.Fatalf("expected out.txt written by the script: %v", err)
	}
	if !strings.Contains(string(out), "script-ran") {
		t.Fatalf("out.txt content = %q, want it to contain %q", out, "script-ran")
	}
}

// TestScriptProvider_Setup_PropagatesFailure covers script providers
// propagating a non-zero exit from the script file.
func TestScriptProvider_Setup_PropagatesFailure(t *testing.T) {
	dir := t.TempDir()
	var scriptPath, content string
	if runtime.GOOS == "windows" {
		scriptPath = filepath.Join(dir, "fail.bat")
		content = "@echo off\r\nexit /b 1\r\n"
	} else {
		scriptPath = filepath.Join(dir, "fail.sh")
		content = "#!/bin/sh\nexit 1\n"
	}
	if err := os.WriteFile(scriptPath, []byte(content), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	p := &ScriptProvider{NameStr: "fail-script", SetupScript: scriptPath, Dir: dir}
	if err := p.Setup(context.Background()); err == nil {
		t.Fatal("Setup() error = nil, want non-nil for a script exiting 1")
	}
}

// TestScriptProvider_Setup_EmptyIsNoop mirrors CommandProvider: an absent
// script path is a successful no-op.
func TestScriptProvider_Setup_EmptyIsNoop(t *testing.T) {
	p := &ScriptProvider{NameStr: "empty"}
	if err := p.Setup(context.Background()); err != nil {
		t.Fatalf("Setup() error = %v, want nil for empty SetupScript", err)
	}
}
