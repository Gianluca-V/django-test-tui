package discovery

import (
	"os/exec"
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

	tree, err := Scan(interp, "testdata/fixture_project")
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

	_, err := Scan(interp, "testdata/this_directory_does_not_exist")
	if err == nil {
		t.Fatal("Scan() error = nil, want error for a non-existent project dir")
	}
}
