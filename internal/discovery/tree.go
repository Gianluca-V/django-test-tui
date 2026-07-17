package discovery

import (
	"encoding/json"
	"fmt"
)

// Tree is the parsed, validated result of the ast-scan script: one entry
// per discovered test module, in scan order.
type Tree struct {
	Modules []ModuleNode `json:"modules"`
}

// ModuleNode is one Python test module (a single .py file) discovered by
// the ast-scan script.
type ModuleNode struct {
	// ID is the dotted module path (e.g. "app1.tests"), matching the
	// shim's id scheme exactly: NDJSON `test_start`/`test_end` events use
	// ids of the form "<module>.<Class>.<method>", so ModuleNode.ID is the
	// "<module>" prefix those runtime ids are built from -- required so a
	// later reconciliation pass (UI side) can match statically discovered
	// nodes against runtime events by id.
	ID string `json:"id"`

	// Path is the module's file path, relative to the scanned project
	// root.
	Path string `json:"path"`

	Classes []ClassNode `json:"classes"`
}

// ClassNode is one test class (heuristically: a top-level class whose
// bases include something named "TestCase") within a module.
type ClassNode struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Methods []MethodNode `json:"methods"`
}

// MethodNode is one test method (a function whose name starts with
// "test") within a class.
type MethodNode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ParseScanJSON parses and validates the ast-scan script's JSON output.
// Validation enforces the "stable ids matching the shim's id scheme"
// contract: every ClassNode.ID must equal its module's ID plus "."  plus
// the class name, and every MethodNode.ID must equal its class's ID plus
// "." plus the method name -- exactly the dotted-path scheme the shim's
// own test_start/test_end NDJSON events use.
func ParseScanJSON(data []byte) (Tree, error) {
	var tree Tree
	if err := json.Unmarshal(data, &tree); err != nil {
		return Tree{}, fmt.Errorf("discovery: parse ast-scan output: %w", err)
	}
	if err := tree.validate(); err != nil {
		return Tree{}, err
	}
	return tree, nil
}

func (t Tree) validate() error {
	for _, mod := range t.Modules {
		if mod.ID == "" {
			return fmt.Errorf("discovery: module at path %q has empty id", mod.Path)
		}
		for _, cls := range mod.Classes {
			wantClassID := mod.ID + "." + cls.Name
			if cls.ID != wantClassID {
				return fmt.Errorf("discovery: class id %q does not match expected %q (module %q)", cls.ID, wantClassID, mod.ID)
			}
			for _, m := range cls.Methods {
				wantMethodID := cls.ID + "." + m.Name
				if m.ID != wantMethodID {
					return fmt.Errorf("discovery: method id %q does not match expected %q (class %q)", m.ID, wantMethodID, cls.ID)
				}
			}
		}
	}
	return nil
}
