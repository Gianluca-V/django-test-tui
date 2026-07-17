package discovery

// Interpreter describes how to invoke a resolved Python interpreter: Path
// is the executable, Args are prefix args inserted before the target
// script/module path (e.g. ["-3"] for the final Windows-only `py -3`
// fallback tier -- see InterpreterResolver.Resolve).
type Interpreter struct {
	Path string
	Args []string
}
