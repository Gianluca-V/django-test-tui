package discovery

import "embed"

// astScanFS embeds the standalone ast-scan Python script. It has no
// package imports of its own (a single-file, stdlib-only script), but is
// extracted per scan into a fresh temp directory via pyshim.ExtractNamed
// -- reusing the same embed+extract+cleanup machinery as internal/pyshim
// (see design: "reuses the extraction mechanism") keeps the two
// Python-invoking code paths in this codebase consistent instead of
// duplicating temp-dir lifecycle handling.
//
//go:embed all:py/astscan
var astScanFS embed.FS

// astScanRoot is astScanFS's root directory containing the script.
const astScanRoot = "py/astscan"

// astScanEntryFile is the script's filename within the extracted
// directory.
const astScanEntryFile = "scan.py"
