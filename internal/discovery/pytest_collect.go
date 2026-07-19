package discovery

import (
	"strings"

	"github.com/gianluca-v/django-test-tui/internal/pyshim"
)

// collectBuilderNode is the mutable, pointer-based intermediate shape
// used while building a pytest Tree from a stream of collect_item events:
// unlike ParseScanJSON's linear module->class->method walk (which never
// needs to look an already-built node back up), collect-only events
// arrive as a flat list of LEAF ids only -- pytest's own
// pytest_collection_finish hook walks session.items, which contains
// leaves exclusively, never intermediate module/class nodes -- so
// ancestor Module/Class nodes must be found-or-created on demand as each
// leaf's id is parsed. byPath (keyed by the exact "::"-joined ancestor
// path, matching pytest's own nodeid scheme) makes that O(1) instead of
// re-walking the tree per event.
type collectBuilderNode struct {
	id       string
	label    string
	kind     Kind
	children []*collectBuilderNode
}

// ensureCollectNode finds or creates the node at pathSegs (its "::"-
// joined path is its id), creating any missing ancestors on demand with a
// best-effort kind (a length-1 path is always a module; anything deeper
// defaults to KindClass, since only the terminal segment of a genuine
// collect_item ever carries an explicit leaf kind from the wire -- see
// ParsePytestCollectEvents/ReconcileRuntimeIDs, the two callers).
func ensureCollectNode(byPath map[string]*collectBuilderNode, roots *[]*collectBuilderNode, pathSegs []string, kind Kind) *collectBuilderNode {
	key := strings.Join(pathSegs, "::")
	if n, ok := byPath[key]; ok {
		return n
	}

	n := &collectBuilderNode{id: key, label: pathSegs[len(pathSegs)-1], kind: kind}
	byPath[key] = n

	if len(pathSegs) == 1 {
		*roots = append(*roots, n)
		return n
	}

	parentSegs := pathSegs[:len(pathSegs)-1]
	parentKey := strings.Join(parentSegs, "::")
	parent, ok := byPath[parentKey]
	if !ok {
		parentKind := KindClass
		if len(parentSegs) == 1 {
			parentKind = KindModule
		}
		parent = ensureCollectNode(byPath, roots, parentSegs, parentKind)
	}
	parent.children = append(parent.children, n)
	return n
}

func toDiscoveryNode(n *collectBuilderNode) Node {
	out := Node{ID: n.id, Label: n.label, Kind: n.kind}
	for _, c := range n.children {
		out.Children = append(out.Children, toDiscoveryNode(c))
	}
	return out
}

// ParsePytestCollectEvents decodes a sequence of pyshim.Event -- observed
// from a pytest `--collect-only` invocation (see engine.PytestInvocation,
// CollectOnly: true) -- into an engine-tagged pytest Tree. No text
// scraping of pytest's own CLI output is involved: every id comes from
// the plugin's structured collect_item/collect_error/collect_finish
// NDJSON events (see design: "Discovery").
//
// Node hierarchy is derived purely from each collect_item's pytest
// nodeid: "::"-separated segments, where segment 0 is always the file
// path (KindModule) and every subsequent non-terminal segment is a
// (possibly nested) KindClass; the terminal segment's Kind (KindMethod vs
// KindFunction) comes directly from the item's own reported "kind" field
// -- no plugin.py protocol change was needed beyond what PR2b already
// emits (_item_kind already distinguishes method vs function; see that
// function's own doc comment: "PR3 ... owns the full kind taxonomy" --
// this decoder is that ownership, assigning Module/Class kinds to every
// ancestor segment Go-side, purely from the id string).
//
// collect_error events are never dropped: they populate Tree.Errors,
// deduped Python-side already by nodeid (see plugin.py's
// _collect_errors_seen), so a broken module never prevents the rest of
// discovery from completing.
func ParsePytestCollectEvents(events []pyshim.Event) (Tree, error) {
	byPath := map[string]*collectBuilderNode{}
	var roots []*collectBuilderNode
	var errs []CollectError

	for _, ev := range events {
		switch ev.Event {
		case pyshim.EventCollectItem:
			segs := strings.Split(ev.ID, "::")
			if len(segs) == 0 || segs[0] == "" {
				continue
			}
			leafKind := KindFunction
			if ev.Kind == "method" {
				leafKind = KindMethod
			}
			ensureCollectNode(byPath, &roots, segs, leafKind)
		case pyshim.EventCollectError:
			errs = append(errs, CollectError{NodeID: ev.NodeID, Traceback: ev.Traceback})
		case pyshim.EventCollectFinish:
			// Total is informational only (session.items' post-collection
			// count); the decoder doesn't currently cross-check it against
			// the number of collect_item events observed, since a
			// collect_error-only collection pass legitimately reports
			// total=0 with zero collect_item events.
		}
	}

	tree := Tree{Engine: EnginePytest, Errors: errs}
	for _, r := range roots {
		tree.Roots = append(tree.Roots, toDiscoveryNode(r))
	}

	if err := tree.validate(); err != nil {
		return Tree{}, err
	}
	return tree, nil
}

// NodeIDSet returns the set of every node ID in the tree (all kinds, at
// every depth) -- used to reconcile static (collect-only) discovery
// against the runtime nodeids a live run actually reports (see design:
// "Node-id reconciliation invariant").
func (t Tree) NodeIDSet() map[string]struct{} {
	out := make(map[string]struct{})
	var walk func([]Node)
	walk = func(nodes []Node) {
		for _, n := range nodes {
			out[n.ID] = struct{}{}
			walk(n.Children)
		}
	}
	walk(t.Roots)
	return out
}

// ReconcileRuntimeIDs returns a copy of t with a new leaf node added for
// every id in runtimeIDs that is NOT already present in t (by exact ID
// match) -- e.g. a test a live run actually executed and reported, but
// an earlier collect-only discovery pass never saw, due to residual
// cwd/rootdir/config non-determinism between the two invocations (see
// design's mitigation: "an un-reconciled runtime id ... is added as a new
// leaf node, never silently dropped"). Both passes are expected to be
// invoked with identical cwd/rootdir (see engine.Pytest.Discover and the
// run invocation both taking the same project root), so this path should
// rarely trigger in practice; it exists as a defensive guard against
// silently dropping a test result the UI would otherwise never show.
//
// Each reconciled id is parsed the same way a collect_item id is (module
// + optional intermediate class segments + leaf), nesting under any
// already-known ancestor path in t. Since a bare runtime id string alone
// carries no explicit method-vs-function kind, the leaf kind is inferred
// from segment count: exactly 2 segments (module + leaf) is treated as a
// bare KindFunction, 3+ as KindMethod -- an approximation acceptable only
// for this rare reconciliation-gap case (a genuine collect_item always
// supplies its authoritative kind on the wire instead).
func (t Tree) ReconcileRuntimeIDs(runtimeIDs []string) Tree {
	known := t.NodeIDSet()
	var missing []string
	for _, id := range runtimeIDs {
		if _, ok := known[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return t
	}

	byPath := map[string]*collectBuilderNode{}
	var roots []*collectBuilderNode
	var seed func(n Node) *collectBuilderNode
	seed = func(n Node) *collectBuilderNode {
		b := &collectBuilderNode{id: n.ID, label: n.Label, kind: n.Kind}
		byPath[n.ID] = b
		for _, c := range n.Children {
			b.children = append(b.children, seed(c))
		}
		return b
	}
	for _, r := range t.Roots {
		roots = append(roots, seed(r))
	}

	for _, id := range missing {
		segs := strings.Split(id, "::")
		if len(segs) == 0 || segs[0] == "" {
			continue
		}
		leafKind := KindFunction
		if len(segs) >= 3 {
			leafKind = KindMethod
		}
		ensureCollectNode(byPath, &roots, segs, leafKind)
	}

	out := Tree{Engine: t.Engine, Errors: t.Errors}
	for _, r := range roots {
		out.Roots = append(out.Roots, toDiscoveryNode(r))
	}
	return out
}
