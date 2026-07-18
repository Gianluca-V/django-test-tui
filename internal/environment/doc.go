// Package environment implements the Phase-3 thin-slice environment
// manager: Python interpreter detection (venv -> Poetry -> Pipenv ->
// system python3/python -> Windows-only `py -3` final tier) and
// DJANGO_SETTINGS_MODULE/profile candidate discovery, exposed behind the
// Resolver interface so internal/ui depends only on an interface, never a
// concrete implementation (design: "UI depends on interfaces, not
// concretes").
//
// This package owns the interpreter-resolution implementation from Phase
// 3 onward -- it was relocated here from internal/discovery (which owned
// it as a Phase-1 minimal slice, a single first-match-wins resolution
// function with no profile management). internal/discovery never imports
// this package (design: package layout, "internal/discovery never imports
// internal/environment"); cmd/runner is the sole place that wires this
// package's concrete DefaultResolver into both discovery/runner's
// interpreter selection and internal/ui's environment.Resolver interface.
//
// Unlike the retired discovery.InterpreterResolver.Resolve (which stopped
// at the first tier that resolved), DefaultResolver.Detect enumerates
// every tier that resolves successfully: the environment picker screen
// (spec: environment-manager, "Multiple interpreters found") must be able
// to list every real option, not just the highest-priority one. The
// run-time default when the user has made no explicit picker selection is
// still Detect()'s first entry, which follows the same priority order the
// retired resolver used -- so run behavior is unchanged when no explicit
// environment profile has been picked.
package environment
