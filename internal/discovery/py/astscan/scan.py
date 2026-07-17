"""Standalone AST-based Django test discovery scanner.

Emits a single JSON object on stdout describing every discovered test
module/class/method in a project directory, using the exact same dotted
id scheme the NDJSON shim's test_start/test_end events use
("<module>.<Class>.<method>"). This script never imports the target
project or Django itself -- pure `ast` static analysis, so discovery is
safe even against a project with no working virtualenv, no configured
settings, or import errors of its own.

Usage: python scan.py <project_dir>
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


def is_test_class(node):
    return any("TestCase" in base_name(b) for b in node.bases)


def is_test_method(node):
    return isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)) and node.name.startswith("test")


def module_id(rel_path):
    without_ext = rel_path[:-3] if rel_path.endswith(".py") else rel_path
    return without_ext.replace(os.sep, ".").replace("/", ".")


def scan_file(project_dir, rel_path):
    abs_path = os.path.join(project_dir, rel_path)
    try:
        with open(abs_path, "r", encoding="utf-8") as f:
            source = f.read()
        tree = ast.parse(source, filename=abs_path)
    except (SyntaxError, OSError, UnicodeDecodeError):
        return None

    mod_id = module_id(rel_path)
    classes = []
    for node in tree.body:
        if not isinstance(node, ast.ClassDef) or not is_test_class(node):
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
        "path": rel_path.replace(os.sep, "/"),
        "classes": classes,
    }


def scan(project_dir):
    modules = []
    for root, dirs, files in os.walk(project_dir):
        dirs[:] = [d for d in dirs if d not in SKIP_DIRS and not d.startswith(".")]
        for filename in files:
            if not is_test_file(filename):
                continue
            abs_path = os.path.join(root, filename)
            rel_path = os.path.relpath(abs_path, project_dir)
            mod = scan_file(project_dir, rel_path)
            if mod is not None:
                modules.append(mod)
    modules.sort(key=lambda m: m["path"])
    return {"modules": modules}


def main():
    if len(sys.argv) != 2:
        print("usage: scan.py <project_dir>", file=sys.stderr)
        return 2
    project_dir = sys.argv[1]
    if not os.path.isdir(project_dir):
        print("astscan: not a directory: {}".format(project_dir), file=sys.stderr)
        return 1
    result = scan(project_dir)
    json.dump(result, sys.stdout)
    return 0


if __name__ == "__main__":
    sys.exit(main())
