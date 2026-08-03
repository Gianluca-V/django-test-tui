"""Standalone AST-based Django test discovery scanner.

Emits a single JSON object on stdout describing every discovered test
module/class/method in a project directory, using the exact same dotted
id scheme the NDJSON shim's test_start/test_end events use
("<module>.<Class>.<method>"). This script never imports the target
project or Django itself -- pure `ast` static analysis, so discovery is
safe even against a project with no working virtualenv, no configured
settings, or import errors of its own.

Usage: python scan.py <project_dir> [extra_base_class ...]

Any names passed after <project_dir> are extra test base-class names: a
class counts as a test class if one of its DIRECT base names contains
"TestCase" (the built-in default, covering TestCase/APITestCase/
SimpleTestCase/...) OR exactly matches one of these extra names. This is
how a project whose tests inherit from a custom base (e.g. BaseServiceTest,
declared via runner.yaml's discovery.test_base_classes) is discovered,
since pure static analysis cannot follow that base's own inheritance across
files.
"""
import ast
import json
import os
import sys

SKIP_DIRS = {
    ".venv", "venv", "env", "__pycache__", ".git",
    "node_modules", "site-packages", "migrations",
}

TEST_FILE_EXACT = {"tests.py"}


def is_test_file(filename):
    if filename in TEST_FILE_EXACT:
        return True
    if filename.startswith("test_") and filename.endswith(".py"):
        return True
    if filename.endswith("_test.py"):
        return True
    return False


def base_name(base):
    if isinstance(base, ast.Name):
        return base.id
    if isinstance(base, ast.Attribute):
        return base.attr
    return ""


def is_test_class(node, extra_bases):
    for b in node.bases:
        name = base_name(b)
        if "TestCase" in name:
            return True
        if name in extra_bases:
            return True
    return False


def is_test_method(node):
    return isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)) and node.name.startswith("test")


def module_id(rel_path):
    without_ext = rel_path[:-3] if rel_path.endswith(".py") else rel_path
    return without_ext.replace(os.sep, ".").replace("/", ".")


def resolve_roots(project_dir, source_roots):
    """Return the absolute import roots to compute module ids against, the
    project dir first (the always-available fallback) followed by each
    configured source root (a directory the target adds to sys.path, e.g.
    "BackEnd/apps")."""
    roots = [os.path.abspath(project_dir)]
    for r in source_roots:
        roots.append(os.path.abspath(os.path.join(project_dir, r)))
    return roots


def pick_root(abs_path, roots):
    """Return the DEEPEST configured root that contains abs_path, so a test
    module's dotted id matches the way the target actually imports it (via
    the sys.path entry that root represents), not its filesystem path from
    the project root."""
    best = roots[0]
    for r in roots:
        try:
            if os.path.commonpath([abs_path, r]) == r and len(r) > len(best):
                best = r
        except ValueError:
            # Different drives on Windows -> not a containing root.
            continue
    return best


def scan_file(abs_path, mod_id, display_path, extra_bases):
    try:
        with open(abs_path, "r", encoding="utf-8") as f:
            source = f.read()
        tree = ast.parse(source, filename=abs_path)
    except (SyntaxError, OSError, UnicodeDecodeError):
        return None

    classes = []
    for node in tree.body:
        if not isinstance(node, ast.ClassDef) or not is_test_class(node, extra_bases):
            continue
        methods = []
        for item in node.body:
            if is_test_method(item):
                methods.append({
                    "id": "{}.{}.{}".format(mod_id, node.name, item.name),
                    "name": item.name,
                })
        if not methods:
            continue
        classes.append({
            "id": "{}.{}".format(mod_id, node.name),
            "name": node.name,
            "methods": methods,
        })

    if not classes:
        return None

    return {
        "id": mod_id,
        "path": display_path,
        "classes": classes,
    }


def scan(project_dir, extra_bases, source_roots):
    roots = resolve_roots(project_dir, source_roots)
    modules = []
    for root, dirs, files in os.walk(project_dir):
        dirs[:] = [d for d in dirs if d not in SKIP_DIRS and not d.startswith(".")]
        for filename in files:
            if not is_test_file(filename):
                continue
            abs_path = os.path.abspath(os.path.join(root, filename))
            # The dotted id is relative to the deepest source root (matching
            # how the target imports the module); the displayed path stays
            # relative to the project root (a stable, human-readable label).
            import_root = pick_root(abs_path, roots)
            mod_id = module_id(os.path.relpath(abs_path, import_root))
            display_path = os.path.relpath(abs_path, project_dir).replace(os.sep, "/")
            mod = scan_file(abs_path, mod_id, display_path, extra_bases)
            if mod is not None:
                modules.append(mod)
    modules.sort(key=lambda m: m["path"])
    return {"modules": modules}


def parse_args(argv):
    """Parse the scanner CLI: the first positional is the project dir; any
    number of `--base <Name>` (extra test base classes) and `--root <dir>`
    (source roots on sys.path) flags follow. A tiny hand-rolled parser
    keeps this script dependency-free and stdlib-argparse-free."""
    if not argv:
        return None, frozenset(), []
    project_dir = argv[0]
    extra_bases = []
    source_roots = []
    i = 1
    while i < len(argv):
        arg = argv[i]
        if arg == "--base" and i + 1 < len(argv):
            extra_bases.append(argv[i + 1])
            i += 2
        elif arg == "--root" and i + 1 < len(argv):
            source_roots.append(argv[i + 1])
            i += 2
        else:
            i += 1
    return project_dir, frozenset(extra_bases), source_roots


def main():
    project_dir, extra_bases, source_roots = parse_args(sys.argv[1:])
    if project_dir is None:
        print("usage: scan.py <project_dir> [--base <Name>]... [--root <dir>]...", file=sys.stderr)
        return 2
    if not os.path.isdir(project_dir):
        print("astscan: not a directory: {}".format(project_dir), file=sys.stderr)
        return 1
    result = scan(project_dir, extra_bases, source_roots)
    json.dump(result, sys.stdout)
    return 0


if __name__ == "__main__":
    sys.exit(main())
