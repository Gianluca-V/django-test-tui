package discovery

import (
	"encoding/json"
	"fmt"
)

// Kind identifies what a discovered test tree node represents. Defined
// once here -- not duplicated in internal/ui/tree -- so both the Django
// ast-scan decoder (ParseScanJSON, below) and the pytest collect-only
// decoder (pytest_collect.go) speak the same vocabulary, and
// internal/ui/tree's row walker can render either engine's tree without a
// second, parallel enum (see design: "Tree model generalization").
type Kind int

const (
	KindModule Kind = iota
	KindClass
	KindMethod
	KindFunction // pytest-only: a bare module-level `def test_*` function
)

// Engine tag values for Tree.Engine.
const (
	EngineDjango = "django"
	EnginePytest = "pytest"
)

// Node is one node in a discovered test tree: a module, a (possibly
// nested) class, a method, or -- pytest only -- a bare function. Children
// is empty for leaf nodes (Method, Function).
//
// Label is the node's own short display name: for a Django module it is
// the module's file path (e.g. "app1/tests.py", matching the
// pre-restructure ModuleNode.Path field exactly); for every other node
// (Class, Method, Function, and pytest modules) it is the node's own
// short name (e.g. "FooTest", "test_a") as opposed to ID's full
// dotted/"::" path. Label doubles as the "expected own-name" input to the
// Django dotted-id invariant check in validateDjangoNodes below.
//
// This is a deliberate, documented deviation from the design's literal
// `Node{ID,Kind,Children}` pseudocode: a display label is required by the
// UI regardless (internal/ui/tree previously rendered a module's file
// Path, not its dotted id), and reusing one field for both the display
// label and the dotted-id invariant's "child's own name" input avoids a
// redundant third field with overlapping semantics.
type Node struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     Kind   `json:"kind"`
	Children []Node `json:"children,omitempty"`
}

// CollectError is one deduped pytest collection failure observed during a
// collect-only discovery pass (see pytest_collect.go /
// ParsePytestCollectEvents) -- a broken test module (or, on a non-root
// directory, a broken conftest.py) that pytest itself could not import.
// Never silently dropped: surfaced on Tree.Errors instead of a node, so a
// discovery-time failure is visible without inventing a synthetic tree
// node kind for it (see design: "pytest_collectreport(report)").
type CollectError struct {
	NodeID    string `json:"nodeid"`
	Traceback string `json:"traceback,omitempty"`
}

// Tree is the parsed, validated, engine-tagged result of a discovery
// pass: a forest of Nodes (one root per top-level module, in scan/
// collection order), plus any collection errors observed (pytest only --
// always empty for Django, whose ast-scan has no equivalent partial-
// failure mode).
type Tree struct {
	Engine string         `json:"engine"`
	Roots  []Node         `json:"roots"`
	Errors []CollectError `json:"errors,omitempty"`
}

// --- Django ast-scan JSON decoding ---

// rawScanTree/rawScanModule/rawScanClass/rawScanMethod mirror the
// ast-scan Python script's actual JSON output shape exactly -- the script
// itself is unchanged by this restructure -- so ParseScanJSON can
// unmarshal it, then convert into the unified engine-tagged Node/Tree
// shape used everywhere else in Go.
type rawScanTree struct {
	Modules []rawScanModule `json:"modules"`
}

type rawScanModule struct {
	ID      string         `json:"id"`
	Path    string         `json:"path"`
	Classes []rawScanClass `json:"classes"`
}

type rawScanClass struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Methods []rawScanMethod `json:"methods"`
}

type rawScanMethod struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ParseScanJSON parses and validates the ast-scan script's JSON output
// into an engine-tagged Tree (Engine: EngineDjango). Validation enforces
// the "stable ids matching the shim's id scheme" contract: every class
// Node's ID must equal its module's ID plus "." plus the class's own
// name, and every method Node's ID must equal its class's ID plus "."
// plus the method's own name -- exactly the dotted-path scheme the
// shim's own test_start/test_end NDJSON events use (see validate()).
func ParseScanJSON(data []byte) (Tree, error) {
	var raw rawScanTree
	if err := json.Unmarshal(data, &raw); err != nil {
		return Tree{}, fmt.Errorf("discovery: parse ast-scan output: %w", err)
	}

	tree := Tree{Engine: EngineDjango}
	for _, mod := range raw.Modules {
		modNode := Node{ID: mod.ID, Label: mod.Path, Kind: KindModule}
		for _, cls := range mod.Classes {
			clsNode := Node{ID: cls.ID, Label: cls.Name, Kind: KindClass}
			for _, m := range cls.Methods {
				clsNode.Children = append(clsNode.Children, Node{ID: m.ID, Label: m.Name, Kind: KindMethod})
			}
			modNode.Children = append(modNode.Children, clsNode)
		}
		tree.Roots = append(tree.Roots, modNode)
	}

	if err := tree.validate(); err != nil {
		return Tree{}, err
	}
	return tree, nil
}

// validate dispatches on Tree.Engine: django keeps the exact
// pre-restructure strict invariant (fixed Module->Class->Method depth,
// dotted ids); pytest allows arbitrary depth (bare functions, nested
// classes) -- see design: "Tree model generalization". An unset/unknown
// Engine value falls back to the (stricter) django validation, matching
// ParseScanJSON's pre-restructure behavior exactly for any caller that
// still constructs a bare Tree{Modules...}-shaped value without setting
// Engine.
func (t Tree) validate() error {
	switch t.Engine {
	case EnginePytest:
		return validatePytestNodes(t.Roots)
	default:
		return validateDjangoNodes(t.Roots)
	}
}

// validateDjangoNodes enforces the exact pre-restructure Django
// invariant: every root is KindModule with a non-empty ID, its children
// are exactly KindClass with dotted ids (parent.ID + "." + child.Label),
// and their children are exactly KindMethod (also dotted, and themselves
// leaves) -- fixed depth 3, exactly as the original ModuleNode/ClassNode/
// MethodNode struct shape enforced structurally.
func validateDjangoNodes(roots []Node) error {
	for _, mod := range roots {
		if mod.Kind != KindModule {
			return fmt.Errorf("discovery: django tree root %q has kind %v, want KindModule", mod.ID, mod.Kind)
		}
		if mod.ID == "" {
			return fmt.Errorf("discovery: module at path %q has empty id", mod.Label)
		}
		for _, cls := range mod.Children {
			if cls.Kind != KindClass {
				return fmt.Errorf("discovery: django tree node %q under module %q has kind %v, want KindClass", cls.ID, mod.ID, cls.Kind)
			}
			wantClassID := mod.ID + "." + cls.Label
			if cls.ID != wantClassID {
				return fmt.Errorf("discovery: class id %q does not match expected %q (module %q)", cls.ID, wantClassID, mod.ID)
			}
			for _, m := range cls.Children {
				if m.Kind != KindMethod {
					return fmt.Errorf("discovery: django tree node %q under class %q has kind %v, want KindMethod", m.ID, cls.ID, m.Kind)
				}
				if len(m.Children) != 0 {
					return fmt.Errorf("discovery: django method %q has children, want a leaf (fixed depth 3)", m.ID)
				}
				wantMethodID := cls.ID + "." + m.Label
				if m.ID != wantMethodID {
					return fmt.Errorf("discovery: method id %q does not match expected %q (class %q)", m.ID, wantMethodID, cls.ID)
				}
			}
		}
	}
	return nil
}

// validatePytestNodes enforces the pytest invariant: arbitrary depth is
// allowed (bare functions directly under a module, nested classes to any
// depth, methods under any class) -- the ONLY structural rule is that
// leaf kinds (KindMethod, KindFunction) may not have children (see
// design: "pytest: depth is NOT fixed ... validation enforces only local
// ordering rules generically").
func validatePytestNodes(nodes []Node) error {
	for _, n := range nodes {
		if n.ID == "" {
			return fmt.Errorf("discovery: pytest tree node has empty id (kind %v)", n.Kind)
		}
		if (n.Kind == KindMethod || n.Kind == KindFunction) && len(n.Children) != 0 {
			return fmt.Errorf("discovery: pytest leaf node %q (kind %v) must not have children", n.ID, n.Kind)
		}
		if err := validatePytestNodes(n.Children); err != nil {
			return err
		}
	}
	return nil
}
