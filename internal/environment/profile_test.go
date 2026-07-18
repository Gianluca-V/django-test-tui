package environment

import "testing"

func TestProfile_Label_EmptyWhenNothingSet(t *testing.T) {
	p := Profile{}
	if got := p.Label(); got != "" {
		t.Errorf("Label() = %q, want empty", got)
	}
}

func TestProfile_Label_InterpreterOnly(t *testing.T) {
	p := Profile{Interpreter: Interpreter{Source: "venv", Path: "/x/.venv/bin/python"}}
	if got := p.Label(); got != "venv" {
		t.Errorf("Label() = %q, want %q", got, "venv")
	}
}

func TestProfile_Label_SettingsModuleOnly(t *testing.T) {
	p := Profile{SettingsModule: "myproj.settings"}
	if got := p.Label(); got != "myproj.settings" {
		t.Errorf("Label() = %q, want %q", got, "myproj.settings")
	}
}

func TestProfile_Label_Both(t *testing.T) {
	p := Profile{
		Interpreter:    Interpreter{Source: "poetry"},
		SettingsModule: "myproj.settings",
	}
	want := "poetry | myproj.settings"
	if got := p.Label(); got != want {
		t.Errorf("Label() = %q, want %q", got, want)
	}
}
