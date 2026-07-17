package pyshim

import (
	"os"
	"testing"
)

func TestBuildPYTHONPATH(t *testing.T) {
	sep := string(os.PathListSeparator)

	tests := []struct {
		name     string
		existing string
		dir      string
		want     string
	}{
		{
			name:     "empty existing PYTHONPATH",
			existing: "",
			dir:      `C:\tmp\shim`,
			want:     `C:\tmp\shim`,
		},
		{
			name:     "prepends before existing entries using OS list separator",
			existing: `C:\proj\a` + sep + `C:\proj\b`,
			dir:      `C:\tmp\shim`,
			want:     `C:\tmp\shim` + sep + `C:\proj\a` + sep + `C:\proj\b`,
		},
		{
			name:     "single existing entry",
			existing: "/existing/path",
			dir:      "/tmp/shim",
			want:     "/tmp/shim" + sep + "/existing/path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BuildPYTHONPATH(tt.existing, tt.dir)
			if got != tt.want {
				t.Errorf("BuildPYTHONPATH(%q, %q) = %q, want %q", tt.existing, tt.dir, got, tt.want)
			}
		})
	}
}

func TestTestRunnerArg(t *testing.T) {
	// NDJSONRunner lives in the "runner" submodule, which the package's
	// __init__.py deliberately does NOT re-export (keeping every other
	// submodule importable without Django installed -- see
	// py/runnershim/__init__.py). Django's get_runner() imports
	// everything but the last dotted segment as a module and getattrs
	// the last segment, so the value must include ".runner" explicitly:
	// a bare "<pkg>.NDJSONRunner" would import only the package
	// __init__, which has no NDJSONRunner attribute (confirmed by the
	// real-Django end-to-end test in internal/runner).
	got := TestRunnerArg("runnershim_deadbeef")
	want := "runnershim_deadbeef.runner.NDJSONRunner"
	if got != want {
		t.Errorf("TestRunnerArg() = %q, want %q", got, want)
	}
}
