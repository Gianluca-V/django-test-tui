package runner

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// CoverageFile is one measured source file's line-coverage summary, as shown
// in the Coverage panel.
type CoverageFile struct {
	// Path is the file path exactly as coverage reported it -- relative to the
	// project root for in-project files (coverage relativizes files under the
	// cwd), which is what the UI displays.
	Path string
	// Percent is the file's line-coverage percentage (0-100).
	Percent float64
	// Statements is the number of measurable statements in the file.
	Statements int
	// MissingLines is how many statements were never executed.
	MissingLines int
}

// CoverageResult is the parsed, project-scoped coverage report: the overall
// percentage (recomputed from the kept files so it excludes the injected shim)
// and the per-file breakdown, sorted worst-covered first.
type CoverageResult struct {
	TotalPercent float64
	Files        []CoverageFile
}

// coverageJSON mirrors the subset of `coverage json` output we consume (see
// the coverage.py JSON report schema): a files map keyed by path, each with a
// summary block, plus a totals block we deliberately DO NOT trust for the
// headline number (it still includes the injected shim) -- TotalPercent is
// recomputed from the kept files instead.
type coverageJSON struct {
	Files map[string]struct {
		Summary struct {
			CoveredLines  int     `json:"covered_lines"`
			NumStatements int     `json:"num_statements"`
			PercentCov    float64 `json:"percent_covered"`
			MissingLines  int     `json:"missing_lines"`
		} `json:"summary"`
	} `json:"files"`
}

// ParseCoverageJSON parses a `coverage json` report from r into a
// project-scoped CoverageResult. Files belonging to the injected shim are
// dropped: any file with an absolute path (coverage reports in-project files
// relative to the cwd, so an absolute path means it lives outside the project
// -- the shim's temp dir, or a third-party package), plus, defensively, any
// file under shimDir. The headline TotalPercent is recomputed from the kept
// files' statements so it matches what the user would get from a plain
// `coverage run` without the shim on PYTHONPATH.
func ParseCoverageJSON(r io.Reader, shimDir string) (CoverageResult, error) {
	var raw coverageJSON
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return CoverageResult{}, fmt.Errorf("runner: parse coverage json: %w", err)
	}

	cleanShim := ""
	if shimDir != "" {
		cleanShim = filepath.Clean(shimDir)
	}

	var files []CoverageFile
	var covered, statements int
	for path, f := range raw.Files {
		if isForeignCoverageFile(path, cleanShim) {
			continue
		}
		files = append(files, CoverageFile{
			Path:         path,
			Percent:      f.Summary.PercentCov,
			Statements:   f.Summary.NumStatements,
			MissingLines: f.Summary.MissingLines,
		})
		covered += f.Summary.CoveredLines
		statements += f.Summary.NumStatements
	}

	// Worst-covered first (the actionable order), ties broken by path so the
	// output is deterministic.
	sort.Slice(files, func(i, j int) bool {
		if files[i].Percent != files[j].Percent {
			return files[i].Percent < files[j].Percent
		}
		return files[i].Path < files[j].Path
	})

	total := 100.0
	if statements > 0 {
		total = float64(covered) / float64(statements) * 100
	}
	return CoverageResult{TotalPercent: total, Files: files}, nil
}

// isForeignCoverageFile reports whether a coverage-reported path belongs to
// something outside the user's project -- the injected shim (temp dir) or any
// third-party/absolute path -- and so must be excluded from the project's
// coverage numbers.
func isForeignCoverageFile(path, cleanShim string) bool {
	// filepath.IsAbs is platform-specific (on Windows it only recognizes a
	// drive-letter/UNC root, not a leading slash), so also treat a leading
	// "/" or "\" as absolute -- a foreign path stays foreign regardless of
	// which OS's coverage produced the report.
	if filepath.IsAbs(path) || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "\\") {
		return true
	}
	if cleanShim != "" {
		rel, err := filepath.Rel(cleanShim, filepath.Clean(path))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
