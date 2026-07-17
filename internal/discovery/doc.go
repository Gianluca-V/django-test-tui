// Package discovery holds project/environment/test-tree detection: Django
// project-root detection via manage.py presence (FindProjectRoot), the
// Phase-1 interpreter resolution function (InterpreterResolver -- venv ->
// Poetry -> Pipenv -> system python3/python -> Windows-only `py -3`
// final tier), and a standalone embedded Python ast-scan script (Scan)
// producing a validated test tree (Tree/ModuleNode/ClassNode/MethodNode)
// whose ids match the shim's own dotted id scheme
// ("<module>.<Class>.<method>") -- see internal/pyshim.
//
// Discovery never boots Django and never imports the target project; the
// ast-scan script is pure static analysis, reusing internal/pyshim's
// embed+extract mechanism (pyshim.ExtractNamed) under its own randomized
// package prefix.
package discovery
