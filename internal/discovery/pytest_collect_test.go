package discovery

import (
	"strings"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

func collectItem(id, kind string) pyshim.Event {
	return pyshim.Event{V: pyshim.SchemaVersion, Event: pyshim.EventCollectItem, ID: id, Kind: kind}
}

func collectFinish(total int) pyshim.Event {
	return pyshim.Event{V: pyshim.SchemaVersion, Event: pyshim.EventCollectFinish, Total: total}
}

func collectError(nodeid, traceback string) pyshim.Event {
	return pyshim.Event{V: pyshim.SchemaVersion, Event: pyshim.EventCollectError, NodeID: nodeid, Traceback: traceback}
}

func TestParsePytestCollectEvents_BareModuleLevelFunctions(t *testing.T) {
	events := []pyshim.Event{
		collectItem("test_mod.py::test_a", "function"),
		collectItem("test_mod.py::test_b", "function"),
		collectFinish(2),
	}

	tree, err := ParsePytestCollectEvents(events)
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}
	if tree.Engine != EnginePytest {
		t.Errorf("Engine = %q, want %q", tree.Engine, EnginePytest)
	}
	if len(tree.Roots) != 1 {
		t.Fatalf("len(Roots) = %d, want 1 module root", len(tree.Roots))
	}
	mod := tree.Roots[0]
	if mod.ID != "test_mod.py" || mod.Kind != KindModule {
		t.Fatalf("module = %+v, want id=test_mod.py kind=KindModule", mod)
	}
	if len(mod.Children) != 2 {
		t.Fatalf("len(module.Children) = %d, want 2 bare functions", len(mod.Children))
	}
	for i, wantID := range []string{"test_mod.py::test_a", "test_mod.py::test_b"} {
		c := mod.Children[i]
		if c.ID != wantID {
			t.Errorf("child[%d].ID = %q, want %q", i, c.ID, wantID)
		}
		if c.Kind != KindFunction {
			t.Errorf("child[%d].Kind = %v, want KindFunction", i, c.Kind)
		}
		if c.Label != strings.TrimPrefix(wantID, "test_mod.py::") {
			t.Errorf("child[%d].Label = %q, want the bare function name", i, c.Label)
		}
	}
}

func TestParsePytestCollectEvents_NestedClassesArbitraryDepth(t *testing.T) {
	events := []pyshim.Event{
		collectItem("test_mod.py::Outer::Inner::test_deep", "method"),
		collectFinish(1),
	}

	tree, err := ParsePytestCollectEvents(events)
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}

	mod := nodeByID(tree.Roots, "test_mod.py")
	if mod == nil || mod.Kind != KindModule {
		t.Fatalf("module node not found/wrong kind: %+v", tree.Roots)
	}
	outer := nodeByID(tree.Roots, "test_mod.py::Outer")
	if outer == nil || outer.Kind != KindClass || outer.Label != "Outer" {
		t.Fatalf("Outer class node wrong/missing: %+v", outer)
	}
	inner := nodeByID(tree.Roots, "test_mod.py::Outer::Inner")
	if inner == nil || inner.Kind != KindClass || inner.Label != "Inner" {
		t.Fatalf("Inner nested class node wrong/missing: %+v", inner)
	}
	leaf := nodeByID(tree.Roots, "test_mod.py::Outer::Inner::test_deep")
	if leaf == nil || leaf.Kind != KindMethod || leaf.Label != "test_deep" {
		t.Fatalf("leaf method node wrong/missing: %+v", leaf)
	}

	// Validate() must accept this depth-4 pytest tree without error --
	// proves the decoder output is itself valid per validatePytestNodes.
	if err := tree.validate(); err != nil {
		t.Fatalf("validate() error = %v, want nil for a decoded nested-class tree", err)
	}
}

func TestParsePytestCollectEvents_ParametrizeIDsSurfaceDistinctly(t *testing.T) {
	events := []pyshim.Event{
		collectItem("test_mod.py::test_p[1]", "function"),
		collectItem("test_mod.py::test_p[2]", "function"),
		collectFinish(2),
	}

	tree, err := ParsePytestCollectEvents(events)
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}
	mod := tree.Roots[0]
	if len(mod.Children) != 2 {
		t.Fatalf("len(Children) = %d, want 2 distinct parametrize nodes", len(mod.Children))
	}
	if mod.Children[0].ID == mod.Children[1].ID {
		t.Fatalf("parametrize node ids collided: %q", mod.Children[0].ID)
	}
}

func TestParsePytestCollectEvents_MixedFunctionsAndClassesUnderOneModule(t *testing.T) {
	events := []pyshim.Event{
		collectItem("test_mod.py::test_bare", "function"),
		collectItem("test_mod.py::FooTest::test_method", "method"),
		collectFinish(2),
	}

	tree, err := ParsePytestCollectEvents(events)
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}
	if len(tree.Roots) != 1 {
		t.Fatalf("len(Roots) = %d, want 1 (both items share one module)", len(tree.Roots))
	}
	mod := tree.Roots[0]
	if len(mod.Children) != 2 {
		t.Fatalf("len(module.Children) = %d, want 2 (bare function + class)", len(mod.Children))
	}
}

func TestParsePytestCollectEvents_CollectErrorSurfacedNotDropped(t *testing.T) {
	events := []pyshim.Event{
		collectItem("test_good.py::test_it", "function"),
		collectError("test_broken.py", "ImportError: nonexistent_module"),
		collectFinish(1),
	}

	tree, err := ParsePytestCollectEvents(events)
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}
	if len(tree.Errors) != 1 {
		t.Fatalf("len(Errors) = %d, want 1", len(tree.Errors))
	}
	if tree.Errors[0].NodeID != "test_broken.py" {
		t.Errorf("Errors[0].NodeID = %q, want %q", tree.Errors[0].NodeID, "test_broken.py")
	}
	if tree.Errors[0].Traceback != "ImportError: nonexistent_module" {
		t.Errorf("Errors[0].Traceback = %q, want the collection traceback", tree.Errors[0].Traceback)
	}
	// The good module's own tree must still be intact -- a collection
	// error must never take down the rest of discovery.
	if len(tree.Roots) != 1 || tree.Roots[0].ID != "test_good.py" {
		t.Fatalf("Roots = %+v, want test_good.py's module unaffected by the sibling collection error", tree.Roots)
	}
}

func TestParsePytestCollectEvents_NoItems_EmptyValidTree(t *testing.T) {
	tree, err := ParsePytestCollectEvents([]pyshim.Event{collectFinish(0)})
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}
	if len(tree.Roots) != 0 {
		t.Errorf("Roots = %+v, want empty for a zero-item collect-only pass", tree.Roots)
	}
}

// --- NDJSON wire-format integration: proves the JSON field names
// ("id"/"kind" for collect_item, "nodeid"/"traceback" for collect_error,
// "total" for collect_finish) actually round-trip through pyshim.Decoder,
// not just through hand-built pyshim.Event values above. ---

func TestParsePytestCollectEvents_RealNDJSONWireFormat(t *testing.T) {
	ndjson := `{"v":1,"event":"collect_item","id":"test_mod.py::test_a","kind":"function"}
{"v":1,"event":"collect_item","id":"test_mod.py::FooTest::test_b","kind":"method"}
{"v":1,"event":"collect_error","nodeid":"test_broken.py","traceback":"boom"}
{"v":1,"event":"collect_finish","total":2}
`
	dec := pyshim.NewDecoder(strings.NewReader(ndjson))
	var events []pyshim.Event
	for {
		ev, err := dec.Next()
		if err != nil {
			break
		}
		events = append(events, ev)
	}
	if dec.MalformedCount() != 0 {
		t.Fatalf("MalformedCount() = %d, want 0 (all four lines must decode cleanly)", dec.MalformedCount())
	}

	tree, err := ParsePytestCollectEvents(events)
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}
	if len(tree.Roots) != 1 {
		t.Fatalf("len(Roots) = %d, want 1", len(tree.Roots))
	}
	if len(tree.Errors) != 1 || tree.Errors[0].NodeID != "test_broken.py" {
		t.Fatalf("Errors = %+v, want one collect_error for test_broken.py", tree.Errors)
	}
}

// --- Node-id reconciliation invariant (task 3.6) ---

func TestTree_NodeIDSet_WalksEveryDepth(t *testing.T) {
	tree, err := ParsePytestCollectEvents([]pyshim.Event{
		collectItem("test_mod.py::Outer::test_deep", "method"),
		collectItem("test_mod.py::test_bare", "function"),
	})
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}

	got := tree.NodeIDSet()
	for _, want := range []string{"test_mod.py", "test_mod.py::Outer", "test_mod.py::Outer::test_deep", "test_mod.py::test_bare"} {
		if _, ok := got[want]; !ok {
			t.Errorf("NodeIDSet() missing %q; set=%v", want, got)
		}
	}
}

func TestTree_ReconcileRuntimeIDs_AddsUnreconciledIDAsNewLeaf_NeverDropped(t *testing.T) {
	tree, err := ParsePytestCollectEvents([]pyshim.Event{
		collectItem("test_mod.py::test_a", "function"),
	})
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}

	// test_a was seen in collect-only; test_new was NOT (e.g. a
	// residual-nondeterminism gap between the collect-only pass and the
	// run pass -- see design's "Node-id reconciliation invariant").
	reconciled := tree.ReconcileRuntimeIDs([]string{"test_mod.py::test_a", "test_mod.py::test_new"})

	set := reconciled.NodeIDSet()
	if _, ok := set["test_mod.py::test_new"]; !ok {
		t.Fatalf("ReconcileRuntimeIDs() did not add the un-reconciled runtime id; set=%v", set)
	}
	// The originally-known id must still be present too -- reconciliation
	// must never drop existing nodes.
	if _, ok := set["test_mod.py::test_a"]; !ok {
		t.Fatalf("ReconcileRuntimeIDs() lost a pre-existing node id; set=%v", set)
	}

	// The reconciled id must be a real leaf node under its module, not a
	// dangling/unreachable entry.
	added := nodeByID(reconciled.Roots, "test_mod.py::test_new")
	if added == nil {
		t.Fatalf("test_mod.py::test_new not reachable from Roots: %+v", reconciled.Roots)
	}
	if len(added.Children) != 0 {
		t.Errorf("reconciled leaf has children = %+v, want none", added.Children)
	}
}

func TestTree_ReconcileRuntimeIDs_NoGap_ReturnsEquivalentTree(t *testing.T) {
	tree, err := ParsePytestCollectEvents([]pyshim.Event{
		collectItem("test_mod.py::test_a", "function"),
	})
	if err != nil {
		t.Fatalf("ParsePytestCollectEvents() error = %v", err)
	}

	reconciled := tree.ReconcileRuntimeIDs([]string{"test_mod.py::test_a"})

	beforeSet := tree.NodeIDSet()
	afterSet := reconciled.NodeIDSet()
	if len(beforeSet) != len(afterSet) {
		t.Fatalf("reconciliation with no gap changed the node count: before=%d after=%d", len(beforeSet), len(afterSet))
	}
	for id := range beforeSet {
		if _, ok := afterSet[id]; !ok {
			t.Errorf("id %q lost after a no-op reconciliation", id)
		}
	}
}
