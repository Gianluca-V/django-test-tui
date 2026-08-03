package runner

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestParseCoverageJSON_DropsForeignFilesAndRecomputesTotal proves the parser
// excludes the injected shim (absolute paths, and paths under shimDir) from
// both the file list AND the headline percentage, recomputing the total from
// only the project files -- so the number matches a plain `coverage run`
// without the shim on PYTHONPATH. Files are returned worst-covered first.
func TestParseCoverageJSON_DropsForeignFilesAndRecomputesTotal(t *testing.T) {
	shimDir := filepath.Join("C:\\", "tmp", "shim")
	shimFile := filepath.Join(shimDir, "runner.py")
	// coverage json with two project files (relative) plus two foreign files:
	// one absolute (a third-party/temp path) and one under shimDir.
	body := `{
      "files": {
        "appa/logic.py":  {"summary": {"covered_lines": 3, "num_statements": 6, "percent_covered": 50.0, "missing_lines": 3}},
        "appa/tests.py":  {"summary": {"covered_lines": 2, "num_statements": 2, "percent_covered": 100.0, "missing_lines": 0}},
        "` + strings.ReplaceAll(shimFile, "\\", "\\\\") + `": {"summary": {"covered_lines": 1, "num_statements": 100, "percent_covered": 1.0, "missing_lines": 99}},
        "/usr/lib/python3/site-packages/django/db.py": {"summary": {"covered_lines": 0, "num_statements": 500, "percent_covered": 0.0, "missing_lines": 500}}
      }
    }`

	got, err := ParseCoverageJSON(strings.NewReader(body), shimDir)
	if err != nil {
		t.Fatalf("ParseCoverageJSON() error = %v", err)
	}

	if len(got.Files) != 2 {
		t.Fatalf("kept files = %d (%+v), want 2 project files only", len(got.Files), got.Files)
	}
	// Worst-covered first.
	if got.Files[0].Path != "appa/logic.py" || got.Files[1].Path != "appa/tests.py" {
		t.Errorf("file order = [%s, %s], want worst-first [appa/logic.py, appa/tests.py]", got.Files[0].Path, got.Files[1].Path)
	}
	// Total recomputed from kept files only: (3+2)/(6+2) = 62.5%, NOT diluted
	// by the shim's 1/100 or django's 0/500.
	if got.TotalPercent < 62.4 || got.TotalPercent > 62.6 {
		t.Errorf("TotalPercent = %.2f, want ~62.5 (recomputed excluding foreign files)", got.TotalPercent)
	}
	if got.Files[0].MissingLines != 3 {
		t.Errorf("appa/logic.py MissingLines = %d, want 3", got.Files[0].MissingLines)
	}
}

// TestParseCoverageJSON_EmptyReportIsFullyCovered proves a report with no
// project files does not divide by zero -- it reports 100% and no rows.
func TestParseCoverageJSON_EmptyReportIsFullyCovered(t *testing.T) {
	got, err := ParseCoverageJSON(strings.NewReader(`{"files": {}}`), "")
	if err != nil {
		t.Fatalf("ParseCoverageJSON() error = %v", err)
	}
	if got.TotalPercent != 100 || len(got.Files) != 0 {
		t.Errorf("empty report = %.1f%% / %d files, want 100%% / 0 files", got.TotalPercent, len(got.Files))
	}
}
