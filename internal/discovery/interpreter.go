package discovery

// Interpreter describes how to invoke a resolved Python interpreter for
// Scan: Path is the executable, Args are prefix args inserted before the
// target script/module path (e.g. ["-3"] for the Windows-only `py -3`
// final fallback tier).
//
// This is a deliberately minimal value type -- it carries no resolution
// behavior. Interpreter *resolution* (venv -> Poetry -> Pipenv -> system
// -> Windows `py -3`) is owned by internal/environment from Phase 3
// onward (see that package's doc comment); this package only accepts an
// already-resolved Interpreter as Scan's input, so it never needs to
// import internal/environment (design: "internal/discovery never imports
// internal/environment").
type Interpreter struct {
	Path string
	Args []string
}
