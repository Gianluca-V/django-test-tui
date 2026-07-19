// Package tree implements the custom flattened, windowed tree component
// used to browse and select discovered Django tests. Bubble Tea/Bubbles has
// no first-party hierarchical widget, so the design calls for a custom
// flattened []node + windowed render: only the currently-visible slice
// [offset, offset+height) is ever rendered, so View() cost is O(visible),
// not O(total tree size) -- required to stay fluid against a project with
// thousands of tests.
package tree

import (
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// Kind identifies what a tree node represents. This is a type alias (not
// a duplicate enum) for discovery.Kind -- ui/tree already imports
// internal/discovery for discovery.Tree, so reusing its Kind here keeps
// exactly one taxonomy definition in the codebase instead of two parallel
// ones that could drift (see design: "Tree model generalization" --
// "internal/ui/tree drops its own local Kind enum, reuses
// discovery.Kind").
type Kind = discovery.Kind

const (
	KindModule   = discovery.KindModule
	KindClass    = discovery.KindClass
	KindMethod   = discovery.KindMethod
	KindFunction = discovery.KindFunction
)

// SelState is the tri-state selection state of a node: a parent node is
// Selected only when every descendant is Selected, Partial when some but
// not all descendants are Selected, and Unselected when none are.
type SelState int

const (
	Unselected SelState = iota
	Selected
	Partial
)

// node is the internal tree representation. Parent pointers make tri-state
// selection propagation (child -> ancestors) and collapse-scoped
// flattening cheap without re-walking the whole tree from the root.
type node struct {
	id       string
	label    string
	kind     Kind
	depth    int
	parent   *node
	children []*node

	collapsed bool
	sel       SelState
}

// Row is one flattened, currently-visible tree row, returned by
// VisibleRows for rendering. It is a read-only snapshot -- callers cannot
// mutate the underlying tree through it.
type Row struct {
	ID          string
	Label       string
	Kind        Kind
	Depth       int
	Collapsed   bool
	HasChildren bool
	Sel         SelState
}

// KeyMap is the tree component's own key bindings. The root model's help
// footer merges these with the global key map (see the bubbletea-tui
// skill's "Keybinding help footer" decision gate).
type KeyMap struct {
	Up     key.Binding
	Down   key.Binding
	Toggle key.Binding
	Select key.Binding
}

// DefaultKeyMap returns the tree component's default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Up:     key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
		Down:   key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
		Toggle: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "expand/collapse")),
		Select: key.NewBinding(key.WithKeys(" ", "x"), key.WithHelp("space", "select")),
	}
}

// ShortHelp satisfies help.KeyMap.
func (k KeyMap) ShortHelp() []key.Binding {
	return []key.Binding{k.Up, k.Down, k.Toggle, k.Select}
}

// FullHelp satisfies help.KeyMap.
func (k KeyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{{k.Up, k.Down}, {k.Toggle, k.Select}}
}

// Model is the tree component's Bubble Tea model. It is a plain,
// immutable-by-convention value: Update returns the updated Model rather
// than mutating the receiver in place (see the bubbletea-tui skill's hard
// rule). The node graph (roots/byID) is built once by New and never
// replaced; only per-node collapsed/sel fields and the flat/cursor/offset
// bookkeeping change across Update calls.
type Model struct {
	keys KeyMap

	roots []*node
	byID  map[string]*node

	// flat is the flattened, visibility-filtered node list in display
	// order (children of a collapsed node are excluded). It is rebuilt
	// only when the visible set changes (a collapse/expand toggle) --
	// never on plain cursor movement -- so navigating a large tree stays
	// O(1) per keystroke instead of O(total nodes).
	flat []*node

	cursor int
	offset int
	height int

	// flattenCount counts full rebuildFlat runs. It exists to let tests
	// prove cursor movement does not trigger an O(total nodes) rebuild --
	// it is not used by production logic.
	flattenCount int
}

// New builds a Model from a discovery.Tree. height is the number of rows
// the windowed view renders at once. All nodes start expanded and
// unselected.
//
// The walk is a generic recursive descent over discovery.Node.Children --
// arbitrary depth, not a fixed Module->Class->Method walk -- so it renders
// both engines' trees unchanged: Django's fixed 3-level shape, and
// pytest's arbitrary-depth shape (bare module-level functions, nested
// classes to any depth) alike (see design: "Tree model generalization",
// "ui/tree's rows are already a flattened []Node{ID,Depth,...} list ...
// rendering is already depth-agnostic").
func New(t discovery.Tree, height int) Model {
	m := Model{
		keys:   DefaultKeyMap(),
		byID:   make(map[string]*node),
		height: height,
	}

	for _, root := range t.Roots {
		m.roots = append(m.roots, buildNode(root, nil, 0, m.byID))
	}

	m.rebuildFlat()
	return m
}

// buildNode recursively converts one discovery.Node subtree into the
// internal, parent-linked *node representation, at the given depth.
func buildNode(dn discovery.Node, parent *node, depth int, byID map[string]*node) *node {
	n := &node{id: dn.ID, label: dn.Label, kind: dn.Kind, depth: depth, parent: parent}
	byID[n.id] = n
	for _, c := range dn.Children {
		n.children = append(n.children, buildNode(c, n, depth+1, byID))
	}
	return n
}

// Cursor returns the current cursor position as an index into the
// flattened, visibility-filtered row list.
func (m Model) Cursor() int {
	return m.cursor
}

// SetHeight updates the visible window height -- e.g. in response to a
// tea.WindowSizeMsg at the root model -- and re-clamps the scroll offset
// so the cursor stays within the (possibly now smaller or larger) window.
// It never touches the tree structure or triggers a rebuildFlat.
func (m Model) SetHeight(h int) Model {
	m.height = h
	m.clampOffset()
	return m
}

// VisibleRows returns the currently-windowed slice of rows -- at most
// height rows, starting at the current scroll offset. This is the only
// rendering entry point: it never walks the full tree, only the
// already-flattened list, so its cost is O(visible), independent of total
// tree size.
func (m Model) VisibleRows() []Row {
	start := m.offset
	end := m.offset + m.height
	if end > len(m.flat) {
		end = len(m.flat)
	}
	if start > end {
		start = end
	}

	rows := make([]Row, 0, end-start)
	for i := start; i < end; i++ {
		rows = append(rows, rowFromNode(m.flat[i]))
	}
	return rows
}

func rowFromNode(n *node) Row {
	return Row{
		ID:          n.id,
		Label:       n.label,
		Kind:        n.kind,
		Depth:       n.depth,
		Collapsed:   n.collapsed,
		HasChildren: len(n.children) > 0,
		Sel:         n.sel,
	}
}

// SelectedLabels returns the minimal set of dotted-path ids covering every
// selected node, for translating a tree selection into a manage.py test
// selection (see design: "Arbitrary-scope selection"). A fully Selected
// node contributes only its own id -- manage.py test runs everything under
// that path, so descendants of a fully-selected node are never separately
// listed. A Partial node is walked into instead, so only its actually
// Selected descendants are included. Order matches tree order (roots, then
// depth-first children), which is stable and deterministic across calls.
func (m Model) SelectedLabels() []string {
	var out []string
	for _, r := range m.roots {
		collectSelectedLabels(r, &out)
	}
	return out
}

func collectSelectedLabels(n *node, out *[]string) {
	switch n.sel {
	case Selected:
		*out = append(*out, n.id)
	case Partial:
		for _, c := range n.children {
			collectSelectedLabels(c, out)
		}
	}
}

// Update handles a tea.Msg. Only tea.KeyMsg is currently handled; other
// message types are ignored (returned unchanged), matching the
// bubbletea-tui skill's per-sub-model routing contract.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}

	switch {
	case key.Matches(keyMsg, m.keys.Down):
		m.moveCursor(1)
	case key.Matches(keyMsg, m.keys.Up):
		m.moveCursor(-1)
	case key.Matches(keyMsg, m.keys.Toggle):
		m.toggleCollapse()
	case key.Matches(keyMsg, m.keys.Select):
		m.toggleSelect()
	}

	return m, nil
}

// View renders the currently-visible window.
func (m Model) View() string {
	rows := m.VisibleRows()

	var b strings.Builder
	for i, r := range rows {
		if m.offset+i == m.cursor {
			b.WriteString("> ")
		} else {
			b.WriteString("  ")
		}

		b.WriteString(strings.Repeat("  ", r.Depth))
		b.WriteString(checkboxGlyph(r.Sel))

		switch {
		case !r.HasChildren:
			b.WriteString("  ")
		case r.Collapsed:
			b.WriteString("▶ ")
		default:
			b.WriteString("▼ ")
		}

		b.WriteString(r.Label)
		b.WriteString("\n")
	}
	return b.String()
}

func checkboxGlyph(s SelState) string {
	switch s {
	case Selected:
		return "[x] "
	case Partial:
		return "[~] "
	default:
		return "[ ] "
	}
}

// moveCursor shifts the cursor by delta, clamped to the flattened row
// range, and adjusts the scroll offset to keep it in view. It never
// touches the tree structure or rebuilds flat -- pure O(1) bookkeeping.
func (m *Model) moveCursor(delta int) {
	if len(m.flat) == 0 {
		return
	}

	m.cursor += delta
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.flat) {
		m.cursor = len(m.flat) - 1
	}

	m.clampOffset()
}

// clampOffset keeps the scroll window containing the cursor, and within
// the bounds of the flattened list.
func (m *Model) clampOffset() {
	if m.height <= 0 {
		return
	}

	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+m.height {
		m.offset = m.cursor - m.height + 1
	}

	maxOffset := len(m.flat) - m.height
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.offset > maxOffset {
		m.offset = maxOffset
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

// toggleCollapse expands or collapses the node under the cursor.
// Leaf (method) nodes have no children and are a no-op, matching the
// design's "expand/collapse (module/class)" scope -- methods are never
// collapsible.
func (m *Model) toggleCollapse() {
	if len(m.flat) == 0 {
		return
	}

	cur := m.flat[m.cursor]
	if len(cur.children) == 0 {
		return
	}

	cur.collapsed = !cur.collapsed
	m.rebuildFlat()
}

// toggleSelect toggles the tri-state selection of the node under the
// cursor: a Partial or Unselected node becomes fully Selected (and so do
// all its descendants); a fully Selected node becomes fully Unselected.
// Ancestors are then recomputed bottom-up so a parent shows Partial when
// some but not all of its descendants are Selected.
func (m *Model) toggleSelect() {
	if len(m.flat) == 0 {
		return
	}

	cur := m.flat[m.cursor]

	target := Selected
	if cur.sel == Selected {
		target = Unselected
	}

	setSubtreeSelection(cur, target)
	recomputeAncestorSelection(cur.parent)
}

func setSubtreeSelection(n *node, s SelState) {
	n.sel = s
	for _, c := range n.children {
		setSubtreeSelection(c, s)
	}
}

func recomputeAncestorSelection(n *node) {
	for n != nil {
		allSelected, allUnselected := true, true
		for _, c := range n.children {
			if c.sel != Selected {
				allSelected = false
			}
			if c.sel != Unselected {
				allUnselected = false
			}
		}

		switch {
		case allSelected:
			n.sel = Selected
		case allUnselected:
			n.sel = Unselected
		default:
			n.sel = Partial
		}

		n = n.parent
	}
}

// rebuildFlat recomputes the flattened, visibility-filtered row list from
// the tree structure. It is O(total tree nodes) and is only called when
// the visible set actually changes (a collapse/expand toggle) -- never on
// plain cursor movement.
func (m *Model) rebuildFlat() {
	m.flattenCount++

	m.flat = m.flat[:0]
	for _, r := range m.roots {
		m.flat = appendVisible(m.flat, r)
	}

	if m.cursor >= len(m.flat) {
		m.cursor = len(m.flat) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}

	m.clampOffset()
}

func appendVisible(flat []*node, n *node) []*node {
	flat = append(flat, n)
	if n.collapsed {
		return flat
	}
	for _, c := range n.children {
		flat = appendVisible(flat, c)
	}
	return flat
}
