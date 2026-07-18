// Package discovery holds project/test-tree detection: Django
// project-root detection via manage.py presence (FindProjectRoot), and a
// standalone embedded Python ast-scan script (Scan) producing a validated
// test tree (Tree/ModuleNode/ClassNode/MethodNode) whose ids match the
// shim's own dotted id scheme ("<module>.<Class>.<method>") -- see
// internal/pyshim. Scan takes an already-resolved Interpreter{Path,Args}
// value; interpreter resolution itself is owned by internal/environment
// from Phase 3 onward (relocated from this package -- see
// internal/environment's package doc), and this package never imports
// it (design: "internal/discovery never imports internal/environment").
//
// Discovery never boots Django and never imports the target project; the
// ast-scan script is pure static analysis, reusing internal/pyshim's
// embed+extract mechanism (pyshim.ExtractNamed) under its own randomized
// package prefix.
package discovery
