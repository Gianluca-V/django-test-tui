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
	got := TestRunnerArg("runnershim_deadbeef")
	want := "runnershim_deadbeef.NDJSONRunner"
	if got != want {
		t.Errorf("TestRunnerArg() = %q, want %q", got, want)
	}
}
