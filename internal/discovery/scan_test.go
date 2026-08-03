package discovery

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func findRealPythonInterpreter(t *testing.T) Interpreter {
	t.Helper()
	for _, name := range []string{"python3", "python"} {
		if path, err := exec.LookPath(name); err == nil {
			return Interpreter{Path: path}
		}
	}
	t.Skip("no python3/python interpreter found on PATH; skipping real ast-scan integration test")
	return Interpreter{}
}

// TestScan_RealPythonAgainstFixtureDjangoProject is the real-Python
// integration test for the ast-scan script: it exercises the actual
// embedded script via a real interpreter against a fixture project
// (internal/discovery/testdata/fixture_project), not a golden JSON
// fixture -- proving the script itself (not just the Go-side JSON
// parser, see tree_test.go) does the right thing: TestCase-subclass
// detection via both ast.Name and ast.Attribute base forms, test_*
// method filtering, non-test-class exclusion, and migrations/ dir
// pruning.
func TestScan_RealPythonAgainstFixtureDjangoProject(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-subprocess integration test in -short mode")
	}
	interp := findRealPythonInterpreter(t)

	tree, err := Scan(interp, "testdata/fixture_project", nil, nil)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if tree.Engine != EngineDjango {
		t.Errorf("Engine = %q, want %q", tree.Engine, EngineDjango)
	}
	if len(tree.Roots) != 2 {
		t.Fatalf("len(Roots) = %d, want 2 (migrations/ dir must be pruned); got %+v", len(tree.Roots), tree.Roots)
	}

	var app1, app2 *Node
	for i := range tree.Roots {
		switch tree.Roots[i].ID {
		case "app1.tests":
			app1 = &tree.Roots[i]
		case "app2.tests.test_models":
			app2 = &tree.Roots[i]
		}
	}
	if app1 == nil {
		t.Fatalf("app1.tests module not found in %+v", tree.Roots)
	}
	if len(app1.Children) != 1 {
		t.Fatalf("app1.tests len(Children) = %d, want 1 (NotATestClass must be excluded)", len(app1.Children))
	}
	cls := app1.Children[0]
	if cls.ID != "app1.tests.SimpleMathTest" {
		t.Errorf("class id = %q, want %q", cls.ID, "app1.tests.SimpleMathTest")
	}
	if len(cls.Children) != 2 {
		t.Fatalf("len(Children) = %d, want 2 (helper_not_a_test must be excluded); got %+v", len(cls.Children), cls.Children)
	}

	if app2 == nil {
		t.Fatalf("app2.tests.test_models module not found in %+v (unittest.TestCase via attribute base must resolve)", tree.Roots)
	}
	if app2.Children[0].ID != "app2.tests.test_models.ModelBehaviorTest" {
		t.Errorf("nested class id = %q", app2.Children[0].ID)
	}
}

// TestScan_NonExistentProjectDirReturnsError proves a bad projectDir
// surfaces as a Go error (actionable) rather than a panic or silent
// empty tree. It still spawns a real interpreter subprocess (Scan's
// extraction + exec.Command path), so it is -short-skippable like every
// other real-subprocess test in this codebase.
func TestScan_NonExistentProjectDirReturnsError(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-subprocess integration test in -short mode")
	}
	interp := findRealPythonInterpreter(t)

	_, err := Scan(interp, "testdata/this_directory_does_not_exist", nil, nil)
	if err == nil {
		t.Fatal("Scan() error = nil, want error for a non-existent project dir")
	}
}

// TestScan_CustomTestBaseClass_IsDiscoveredOnlyWhenDeclared is the
// real-Python integration test for discovery.test_base_classes (the config
// the user needed): a test class inheriting from a CUSTOM base whose name
// does not contain "TestCase" (BaseServiceTest) is invisible with the built-in
// heuristic, and becomes discoverable once that base name is declared --
// proving both the negative (why only some apps showed up) and the fix.
func TestScan_CustomTestBaseClass_IsDiscoveredOnlyWhenDeclared(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-subprocess integration test in -short mode")
	}
	interp := findRealPythonInterpreter(t)

	dir := t.TempDir()
	// Mirrors the reported project: an app whose tests inherit from a
	// project-local BaseServiceTest (defined in a non-test base.py the scanner
	// never opens), plus one that inherits directly from a *TestCase.
	const orders = `from tests.base import BaseServiceTest


class OrdersTests(BaseServiceTest):
    def test_create(self):
        pass
`
	const billing = `from rest_framework.test import APITestCase


class BillingTests(APITestCase):
    def test_list(self):
        pass
`
	if err := os.WriteFile(filepath.Join(dir, "test_orders.py"), []byte(orders), 0o644); err != nil {
		t.Fatalf("write test_orders.py: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test_billing.py"), []byte(billing), 0o644); err != nil {
		t.Fatalf("write test_billing.py: %v", err)
	}

	// Without declaring BaseServiceTest: only the APITestCase-based module is
	// found (the exact symptom the user reported).
	tree, err := Scan(interp, dir, nil, nil)
	if err != nil {
		t.Fatalf("Scan(nil) error = %v", err)
	}
	if got := moduleIDs(tree); len(got) != 1 || got[0] != "test_billing" {
		t.Fatalf("Scan(nil) modules = %v, want only [test_billing] (BaseServiceTest not yet declared)", got)
	}

	// Declaring BaseServiceTest makes the orders module discoverable too.
	tree, err = Scan(interp, dir, []string{"BaseServiceTest"}, nil)
	if err != nil {
		t.Fatalf("Scan([BaseServiceTest]) error = %v", err)
	}
	got := moduleIDs(tree)
	if len(got) != 2 {
		t.Fatalf("Scan([BaseServiceTest]) modules = %v, want both test_orders and test_billing", got)
	}
	found := map[string]bool{}
	for _, id := range got {
		found[id] = true
	}
	if !found["test_orders"] || !found["test_billing"] {
		t.Fatalf("Scan([BaseServiceTest]) modules = %v, want both apps present", got)
	}
}

// moduleIDs collects the discovered modules' dotted ids from a Tree in
// order, for concise assertions.
func moduleIDs(tree Tree) []string {
	ids := make([]string, 0, len(tree.Roots))
	for _, r := range tree.Roots {
		ids = append(ids, r.ID)
	}
	return ids
}

// TestScan_SourceRoots_IdRelativeToImportRoot is the real-Python regression
// test for the reported bug (Django raising "module 'BackEnd.apps' has no
// attribute 'users'"): a project whose apps live under BackEnd/apps and are
// imported via a sys.path entry there. Without a source root, discovery
// emits the filesystem-path id BackEnd.apps.users.tests (which Django cannot
// resolve at run time); declaring BackEnd/apps as a source root makes the id
// users.tests -- exactly how the target imports it.
func TestScan_SourceRoots_IdRelativeToImportRoot(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-subprocess integration test in -short mode")
	}
	interp := findRealPythonInterpreter(t)

	dir := t.TempDir()
	appDir := filepath.Join(dir, "BackEnd", "apps", "users")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatalf("mkdir app tree: %v", err)
	}
	const tests = `from django.test import TestCase


class UsersTest(TestCase):
    def test_login(self):
        pass
`
	if err := os.WriteFile(filepath.Join(appDir, "tests.py"), []byte(tests), 0o644); err != nil {
		t.Fatalf("write tests.py: %v", err)
	}

	// Default (no source root): id is the filesystem path from the project
	// root -- the broken value that does not match the runtime import path.
	tree, err := Scan(interp, dir, nil, nil)
	if err != nil {
		t.Fatalf("Scan(no roots) error = %v", err)
	}
	if got := moduleIDs(tree); len(got) != 1 || got[0] != "BackEnd.apps.users.tests" {
		t.Fatalf("Scan(no roots) module ids = %v, want [BackEnd.apps.users.tests]", got)
	}

	// With BackEnd/apps declared as a source root: id is relative to it, so
	// it matches how the target actually imports the module.
	tree, err = Scan(interp, dir, nil, []string{"BackEnd/apps"})
	if err != nil {
		t.Fatalf("Scan(source root) error = %v", err)
	}
	got := moduleIDs(tree)
	if len(got) != 1 || got[0] != "users.tests" {
		t.Fatalf("Scan([BackEnd/apps]) module ids = %v, want [users.tests]", got)
	}
	// The per-test leaf id must also be rebased, since that is what the run
	// selection passes to Django.
	leaf := tree.Roots[0].Children[0].Children[0].ID
	if leaf != "users.tests.UsersTest.test_login" {
		t.Errorf("leaf id = %q, want %q", leaf, "users.tests.UsersTest.test_login")
	}
}
