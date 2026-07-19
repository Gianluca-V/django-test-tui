package discovery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read testdata/%s: %v", name, err)
	}
	return data
}

// nodeByID finds a node anywhere in roots (depth-first) by exact ID, or
// nil if absent -- a small test helper for asserting against the new
// recursive Node shape without hand-walking indices.
func nodeByID(roots []Node, id string) *Node {
	for i := range roots {
		if roots[i].ID == id {
			return &roots[i]
		}
		if found := nodeByID(roots[i].Children, id); found != nil {
			return found
		}
	}
	return nil
}

func TestParseScanJSON_SingleModuleSingleClass(t *testing.T) {
	data := readTestdata(t, "scan-golden-simple.json")

	tree, err := ParseScanJSON(data)
	if err != nil {
		t.Fatalf("ParseScanJSON() error = %v", err)
	}

	if tree.Engine != EngineDjango {
		t.Errorf("Engine = %q, want %q", tree.Engine, EngineDjango)
	}
	if len(tree.Roots) != 1 {
		t.Fatalf("len(Roots) = %d, want 1", len(tree.Roots))
	}
	mod := tree.Roots[0]
	if mod.Kind != KindModule {
		t.Errorf("module kind = %v, want KindModule", mod.Kind)
	}
	if mod.ID != "app1.tests" {
		t.Errorf("module id = %q, want %q", mod.ID, "app1.tests")
	}
	if mod.Label != "app1/tests.py" {
		t.Errorf("module label = %q, want %q", mod.Label, "app1/tests.py")
	}
	if len(mod.Children) != 1 {
		t.Fatalf("len(module.Children) = %d, want 1", len(mod.Children))
	}
	cls := mod.Children[0]
	if cls.Kind != KindClass {
		t.Errorf("class kind = %v, want KindClass", cls.Kind)
	}
	if cls.ID != "app1.tests.MyTest" {
		t.Errorf("class id = %q, want %q", cls.ID, "app1.tests.MyTest")
	}
	if len(cls.Children) != 2 {
		t.Fatalf("len(class.Children) = %d, want 2", len(cls.Children))
	}
	wantMethodIDs := []string{"app1.tests.MyTest.test_foo", "app1.tests.MyTest.test_bar"}
	for i, m := range cls.Children {
		if m.Kind != KindMethod {
			t.Errorf("method[%d] kind = %v, want KindMethod", i, m.Kind)
		}
		if m.ID != wantMethodIDs[i] {
			t.Errorf("method[%d] id = %q, want %q", i, m.ID, wantMethodIDs[i])
		}
	}
}

func TestParseScanJSON_MultiModuleMultiClassNestedPackagePath(t *testing.T) {
	// Triangulation: different shape (2 modules, one with 2 classes, one
	// nested under a "tests" package) forces the parser to be real
	// unmarshal-plus-conversion logic, not a hardcoded single-node
	// response.
	data := readTestdata(t, "scan-golden-multi-module.json")

	tree, err := ParseScanJSON(data)
	if err != nil {
		t.Fatalf("ParseScanJSON() error = %v", err)
	}

	if len(tree.Roots) != 2 {
		t.Fatalf("len(Roots) = %d, want 2", len(tree.Roots))
	}
	if len(tree.Roots[0].Children) != 2 {
		t.Fatalf("roots[0] len(Children) = %d, want 2", len(tree.Roots[0].Children))
	}
	nested := tree.Roots[1]
	if nested.ID != "app2.tests.test_models" {
		t.Errorf("nested module id = %q, want %q", nested.ID, "app2.tests.test_models")
	}
	got := nested.Children[0].Children[0].ID
	if got != "app2.tests.test_models.ModelTest.test_creation" {
		t.Errorf("nested method id = %q, want %q", got, "app2.tests.test_models.ModelTest.test_creation")
	}
}

func TestParseScanJSON_EmptyModulesIsValidNotAnError(t *testing.T) {
	data := readTestdata(t, "scan-empty.json")

	tree, err := ParseScanJSON(data)
	if err != nil {
		t.Fatalf("ParseScanJSON() error = %v", err)
	}
	if len(tree.Roots) != 0 {
		t.Errorf("len(Roots) = %d, want 0", len(tree.Roots))
	}
}

func TestParseScanJSON_RejectsClassIDNotMatchingModulePrefix(t *testing.T) {
	data := readTestdata(t, "scan-invalid-class-id.json")

	_, err := ParseScanJSON(data)
	if err == nil {
		t.Fatal("ParseScanJSON() error = nil, want error for mismatched class id")
	}
	if !strings.Contains(err.Error(), "wrong.id.MyTest") {
		t.Errorf("error = %v, want it to mention the offending id", err)
	}
}

func TestParseScanJSON_RejectsMethodIDNotMatchingClassPrefix(t *testing.T) {
	data := readTestdata(t, "scan-invalid-method-id.json")

	_, err := ParseScanJSON(data)
	if err == nil {
		t.Fatal("ParseScanJSON() error = nil, want error for mismatched method id")
	}
}

func TestParseScanJSON_RejectsMalformedJSON(t *testing.T) {
	data := readTestdata(t, "scan-malformed.json")

	_, err := ParseScanJSON(data)
	if err == nil {
		t.Fatal("ParseScanJSON() error = nil, want error for malformed JSON")
	}
}

// --- NEW: django-path validate() direct coverage [JD5] ---
//
// Tree.validate() had ZERO direct test coverage before this restructure
// (internal/discovery/tree_test.go only exercised it indirectly through
// ParseScanJSON's golden/invalid fixtures above). These tests construct
// Node trees directly, proving validateDjangoNodes's invariant
// independent of the ast-scan JSON decode path -- the mandatory
// regression guard for this slice (see design: "Test coverage gap").

func djangoTree(roots ...Node) Tree {
	return Tree{Engine: EngineDjango, Roots: roots}
}

func TestValidateDjangoNodes_ValidFixedDepthThreeTree_Passes(t *testing.T) {
	tree := djangoTree(Node{
		ID: "app1.tests", Label: "app1/tests.py", Kind: KindModule,
		Children: []Node{
			{
				ID: "app1.tests.FooTest", Label: "FooTest", Kind: KindClass,
				Children: []Node{
					{ID: "app1.tests.FooTest.test_a", Label: "test_a", Kind: KindMethod},
					{ID: "app1.tests.FooTest.test_b", Label: "test_b", Kind: KindMethod},
				},
			},
		},
	})

	if err := tree.validate(); err != nil {
		t.Fatalf("validate() error = %v, want nil for a well-formed fixed-depth-3 django tree", err)
	}
}

func TestValidateDjangoNodes_EmptyModuleID_Fails(t *testing.T) {
	tree := djangoTree(Node{ID: "", Label: "app1/tests.py", Kind: KindModule})

	err := tree.validate()
	if err == nil {
		t.Fatal("validate() error = nil, want error for an empty module id")
	}
	if !strings.Contains(err.Error(), "app1/tests.py") {
		t.Errorf("error = %v, want it to mention the offending path", err)
	}
}

func TestValidateDjangoNodes_ClassIDNotDottedFromModule_Fails(t *testing.T) {
	tree := djangoTree(Node{
		ID: "app1.tests", Label: "app1/tests.py", Kind: KindModule,
		Children: []Node{
			{ID: "wrong.id.MyTest", Label: "MyTest", Kind: KindClass},
		},
	})

	err := tree.validate()
	if err == nil {
		t.Fatal("validate() error = nil, want error for a class id not dotted from its module")
	}
	if !strings.Contains(err.Error(), "wrong.id.MyTest") {
		t.Errorf("error = %v, want it to mention the offending id", err)
	}
}

func TestValidateDjangoNodes_MethodIDNotDottedFromClass_Fails(t *testing.T) {
	tree := djangoTree(Node{
		ID: "app1.tests", Label: "app1/tests.py", Kind: KindModule,
		Children: []Node{
			{
				ID: "app1.tests.MyTest", Label: "MyTest", Kind: KindClass,
				Children: []Node{
					{ID: "app1.tests.MyTest.test_wrong_name", Label: "test_foo", Kind: KindMethod},
				},
			},
		},
	})

	err := tree.validate()
	if err == nil {
		t.Fatal("validate() error = nil, want error for a method id not dotted from its class")
	}
}

func TestValidateDjangoNodes_MethodWithChildren_Fails(t *testing.T) {
	// A django method must be a true leaf (fixed depth 3) -- a method
	// somehow carrying its own children must be rejected, not silently
	// accepted/ignored.
	tree := djangoTree(Node{
		ID: "app1.tests", Label: "app1/tests.py", Kind: KindModule,
		Children: []Node{
			{
				ID: "app1.tests.MyTest", Label: "MyTest", Kind: KindClass,
				Children: []Node{
					{
						ID: "app1.tests.MyTest.test_a", Label: "test_a", Kind: KindMethod,
						Children: []Node{{ID: "app1.tests.MyTest.test_a.nope", Label: "nope", Kind: KindMethod}},
					},
				},
			},
		},
	})

	err := tree.validate()
	if err == nil {
		t.Fatal("validate() error = nil, want error for a django method carrying children")
	}
}

func TestValidateDjangoNodes_WrongKindAtEachLevel_Fails(t *testing.T) {
	tests := []struct {
		name string
		tree Tree
	}{
		{
			name: "root is not a module",
			tree: djangoTree(Node{ID: "app1.tests", Label: "app1/tests.py", Kind: KindClass}),
		},
		{
			name: "module child is not a class",
			tree: djangoTree(Node{
				ID: "app1.tests", Label: "app1/tests.py", Kind: KindModule,
				Children: []Node{{ID: "app1.tests.test_bare", Label: "test_bare", Kind: KindFunction}},
			}),
		},
		{
			name: "class child is not a method",
			tree: djangoTree(Node{
				ID: "app1.tests", Label: "app1/tests.py", Kind: KindModule,
				Children: []Node{{
					ID: "app1.tests.FooTest", Label: "FooTest", Kind: KindClass,
					Children: []Node{{ID: "app1.tests.FooTest.Nested", Label: "Nested", Kind: KindClass}},
				}},
			}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.tree.validate(); err == nil {
				t.Fatalf("validate() error = nil, want error (%s)", tt.name)
			}
		})
	}
}

// --- NEW: pytest-path validate() arbitrary-depth coverage ---

func pytestTree(roots ...Node) Tree {
	return Tree{Engine: EnginePytest, Roots: roots}
}

func TestValidatePytestNodes_BareModuleLevelFunctions_Passes(t *testing.T) {
	tree := pytestTree(Node{
		ID: "test_mod.py", Label: "test_mod.py", Kind: KindModule,
		Children: []Node{
			{ID: "test_mod.py::test_a", Label: "test_a", Kind: KindFunction},
			{ID: "test_mod.py::test_b", Label: "test_b", Kind: KindFunction},
		},
	})

	if err := tree.validate(); err != nil {
		t.Fatalf("validate() error = %v, want nil for module->bare-function pytest tree", err)
	}
}

func TestValidatePytestNodes_NestedClassesArbitraryDepth_Passes(t *testing.T) {
	// module -> Outer (class) -> Inner (nested class) -> method: depth 4,
	// which the django validator would reject outright (fixed depth 3).
	tree := pytestTree(Node{
		ID: "test_mod.py", Label: "test_mod.py", Kind: KindModule,
		Children: []Node{
			{
				ID: "test_mod.py::Outer", Label: "Outer", Kind: KindClass,
				Children: []Node{
					{
						ID: "test_mod.py::Outer::Inner", Label: "Inner", Kind: KindClass,
						Children: []Node{
							{ID: "test_mod.py::Outer::Inner::test_deep", Label: "test_deep", Kind: KindMethod},
						},
					},
				},
			},
		},
	})

	if err := tree.validate(); err != nil {
		t.Fatalf("validate() error = %v, want nil for an arbitrary-depth nested-class pytest tree", err)
	}
}

func TestValidatePytestNodes_MixedFunctionsAndClassesUnderOneModule_Passes(t *testing.T) {
	tree := pytestTree(Node{
		ID: "test_mod.py", Label: "test_mod.py", Kind: KindModule,
		Children: []Node{
			{ID: "test_mod.py::test_bare", Label: "test_bare", Kind: KindFunction},
			{
				ID: "test_mod.py::FooTest", Label: "FooTest", Kind: KindClass,
				Children: []Node{{ID: "test_mod.py::FooTest::test_method", Label: "test_method", Kind: KindMethod}},
			},
		},
	})

	if err := tree.validate(); err != nil {
		t.Fatalf("validate() error = %v, want nil for mixed bare-function + class siblings", err)
	}
}

func TestValidatePytestNodes_FunctionWithChildren_Fails(t *testing.T) {
	tree := pytestTree(Node{
		ID: "test_mod.py", Label: "test_mod.py", Kind: KindModule,
		Children: []Node{
			{
				ID: "test_mod.py::test_bare", Label: "test_bare", Kind: KindFunction,
				Children: []Node{{ID: "test_mod.py::test_bare::nope", Label: "nope", Kind: KindFunction}},
			},
		},
	})

	err := tree.validate()
	if err == nil {
		t.Fatal("validate() error = nil, want error for a pytest function node carrying children")
	}
}

func TestValidatePytestNodes_EmptyID_Fails(t *testing.T) {
	tree := pytestTree(Node{ID: "", Label: "test_mod.py", Kind: KindModule})

	if err := tree.validate(); err == nil {
		t.Fatal("validate() error = nil, want error for an empty pytest node id")
	}
}
