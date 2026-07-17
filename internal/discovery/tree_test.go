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

func TestParseScanJSON_SingleModuleSingleClass(t *testing.T) {
	data := readTestdata(t, "scan-golden-simple.json")

	tree, err := ParseScanJSON(data)
	if err != nil {
		t.Fatalf("ParseScanJSON() error = %v", err)
	}

	if len(tree.Modules) != 1 {
		t.Fatalf("len(Modules) = %d, want 1", len(tree.Modules))
	}
	mod := tree.Modules[0]
	if mod.ID != "app1.tests" {
		t.Errorf("module id = %q, want %q", mod.ID, "app1.tests")
	}
	if mod.Path != "app1/tests.py" {
		t.Errorf("module path = %q, want %q", mod.Path, "app1/tests.py")
	}
	if len(mod.Classes) != 1 {
		t.Fatalf("len(Classes) = %d, want 1", len(mod.Classes))
	}
	cls := mod.Classes[0]
	if cls.ID != "app1.tests.MyTest" {
		t.Errorf("class id = %q, want %q", cls.ID, "app1.tests.MyTest")
	}
	if len(cls.Methods) != 2 {
		t.Fatalf("len(Methods) = %d, want 2", len(cls.Methods))
	}
	wantMethodIDs := []string{"app1.tests.MyTest.test_foo", "app1.tests.MyTest.test_bar"}
	for i, m := range cls.Methods {
		if m.ID != wantMethodIDs[i] {
			t.Errorf("method[%d] id = %q, want %q", i, m.ID, wantMethodIDs[i])
		}
	}
}

func TestParseScanJSON_MultiModuleMultiClassNestedPackagePath(t *testing.T) {
	// Triangulation: different shape (2 modules, one with 2 classes, one
	// nested under a "tests" package) forces the parser to be real
	// unmarshal-plus-validation logic, not a hardcoded single-node
	// response.
	data := readTestdata(t, "scan-golden-multi-module.json")

	tree, err := ParseScanJSON(data)
	if err != nil {
		t.Fatalf("ParseScanJSON() error = %v", err)
	}

	if len(tree.Modules) != 2 {
		t.Fatalf("len(Modules) = %d, want 2", len(tree.Modules))
	}
	if len(tree.Modules[0].Classes) != 2 {
		t.Fatalf("modules[0] len(Classes) = %d, want 2", len(tree.Modules[0].Classes))
	}
	nested := tree.Modules[1]
	if nested.ID != "app2.tests.test_models" {
		t.Errorf("nested module id = %q, want %q", nested.ID, "app2.tests.test_models")
	}
	if nested.Classes[0].Methods[0].ID != "app2.tests.test_models.ModelTest.test_creation" {
		t.Errorf("nested method id = %q, want %q", nested.Classes[0].Methods[0].ID, "app2.tests.test_models.ModelTest.test_creation")
	}
}

func TestParseScanJSON_EmptyModulesIsValidNotAnError(t *testing.T) {
	data := readTestdata(t, "scan-empty.json")

	tree, err := ParseScanJSON(data)
	if err != nil {
		t.Fatalf("ParseScanJSON() error = %v", err)
	}
	if len(tree.Modules) != 0 {
		t.Errorf("len(Modules) = %d, want 0", len(tree.Modules))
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
