package tree

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// smallFixtureTree returns a two-module tree with a mix of class/method
// depth, used by the behavior tests below:
//
//	app1.tests               (module)
//	  app1.tests.FooTest      (class)
//	    app1.tests.FooTest.test_a  (method)
//	    app1.tests.FooTest.test_b  (method)
//	app2.tests                (module)
//	  app2.tests.BarTest      (class)
//	    app2.tests.BarTest.test_c  (method)
func smallFixtureTree() discovery.Tree {
	return discovery.Tree{
		Engine: discovery.EngineDjango,
		Roots: []discovery.Node{
			{
				ID: "app1.tests", Label: "app1/tests.py", Kind: discovery.KindModule,
				Children: []discovery.Node{
					{
						ID: "app1.tests.FooTest", Label: "FooTest", Kind: discovery.KindClass,
						Children: []discovery.Node{
							{ID: "app1.tests.FooTest.test_a", Label: "test_a", Kind: discovery.KindMethod},
							{ID: "app1.tests.FooTest.test_b", Label: "test_b", Kind: discovery.KindMethod},
						},
					},
				},
			},
			{
				ID: "app2.tests", Label: "app2/tests.py", Kind: discovery.KindModule,
				Children: []discovery.Node{
					{
						ID: "app2.tests.BarTest", Label: "BarTest", Kind: discovery.KindClass,
						Children: []discovery.Node{
							{ID: "app2.tests.BarTest.test_c", Label: "test_c", Kind: discovery.KindMethod},
						},
					},
				},
			},
		},
	}
}

// syntheticTree builds a tree with exactly modules*classesPerModule*
// methodsPerClass method (test) nodes, using the same dotted id scheme
// discovery.ParseScanJSON validates.
func syntheticTree(modules, classesPerModule, methodsPerClass int) discovery.Tree {
	t := discovery.Tree{Engine: discovery.EngineDjango}
	for mi := 0; mi < modules; mi++ {
		modID := fmt.Sprintf("app%d.tests", mi)
		mod := discovery.Node{ID: modID, Label: fmt.Sprintf("app%d/tests.py", mi), Kind: discovery.KindModule}
		for ci := 0; ci < classesPerModule; ci++ {
			clsID := fmt.Sprintf("%s.Class%d", modID, ci)
			cls := discovery.Node{ID: clsID, Label: fmt.Sprintf("Class%d", ci), Kind: discovery.KindClass}
			for mti := 0; mti < methodsPerClass; mti++ {
				methID := fmt.Sprintf("%s.test_%d", clsID, mti)
				cls.Children = append(cls.Children, discovery.Node{ID: methID, Label: fmt.Sprintf("test_%d", mti), Kind: discovery.KindMethod})
			}
			mod.Children = append(mod.Children, cls)
		}
		t.Roots = append(t.Roots, mod)
	}
	return t
}

func down(m Model) Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	return m
}

func up(m Model) Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	return m
}

func toggleCollapse(m Model) Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return m
}

func toggleSelect(m Model) Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	return m
}

func TestNew_FlattensAllExpandedByDefault(t *testing.T) {
	m := New(smallFixtureTree(), 10)

	rows := m.VisibleRows()

	wantIDs := []string{
		"app1.tests",
		"app1.tests.FooTest",
		"app1.tests.FooTest.test_a",
		"app1.tests.FooTest.test_b",
		"app2.tests",
		"app2.tests.BarTest",
		"app2.tests.BarTest.test_c",
	}
	if len(rows) != len(wantIDs) {
		t.Fatalf("VisibleRows() len = %d, want %d (rows=%+v)", len(rows), len(wantIDs), rows)
	}
	for i, id := range wantIDs {
		if rows[i].ID != id {
			t.Errorf("rows[%d].ID = %q, want %q", i, rows[i].ID, id)
		}
	}
	if rows[0].Depth != 0 || rows[1].Depth != 1 || rows[2].Depth != 2 {
		t.Errorf("unexpected depths: module=%d class=%d method=%d", rows[0].Depth, rows[1].Depth, rows[2].Depth)
	}
	if rows[0].Kind != KindModule || rows[1].Kind != KindClass || rows[2].Kind != KindMethod {
		t.Errorf("unexpected kinds: %v %v %v", rows[0].Kind, rows[1].Kind, rows[2].Kind)
	}
}

func TestModel_CursorMovement(t *testing.T) {
	m := New(smallFixtureTree(), 10)

	if m.Cursor() != 0 {
		t.Fatalf("initial Cursor() = %d, want 0", m.Cursor())
	}

	m = down(m)
	if m.Cursor() != 1 {
		t.Fatalf("after down, Cursor() = %d, want 1", m.Cursor())
	}

	m = up(m)
	if m.Cursor() != 0 {
		t.Fatalf("after up, Cursor() = %d, want 0", m.Cursor())
	}

	// Up at the top must clamp, not go negative.
	m = up(m)
	if m.Cursor() != 0 {
		t.Fatalf("up at top, Cursor() = %d, want clamped to 0", m.Cursor())
	}

	// Down past the bottom must clamp at len(flat)-1 (7 rows total: 0..6).
	for i := 0; i < 20; i++ {
		m = down(m)
	}
	if m.Cursor() != 6 {
		t.Fatalf("down past bottom, Cursor() = %d, want clamped to 6", m.Cursor())
	}
}

func TestModel_ToggleCollapse_ModuleHidesAndRevealsChildren(t *testing.T) {
	m := New(smallFixtureTree(), 10)

	// Cursor starts on the first module row (app1.tests).
	m = toggleCollapse(m)

	rows := m.VisibleRows()
	wantIDs := []string{
		"app1.tests",
		"app2.tests",
		"app2.tests.BarTest",
		"app2.tests.BarTest.test_c",
	}
	if len(rows) != len(wantIDs) {
		t.Fatalf("after collapsing app1.tests, VisibleRows() len = %d, want %d (rows=%+v)", len(rows), len(wantIDs), rows)
	}
	for i, id := range wantIDs {
		if rows[i].ID != id {
			t.Errorf("rows[%d].ID = %q, want %q", i, rows[i].ID, id)
		}
	}
	if !rows[0].Collapsed {
		t.Errorf("rows[0].Collapsed = false, want true after toggling")
	}

	// Toggle again to re-expand.
	m = toggleCollapse(m)
	rows = m.VisibleRows()
	if len(rows) != 7 {
		t.Fatalf("after re-expanding app1.tests, VisibleRows() len = %d, want 7", len(rows))
	}
	if rows[0].Collapsed {
		t.Errorf("rows[0].Collapsed = true, want false after re-expanding")
	}
}

func TestModel_ToggleCollapse_ClassHidesMethods(t *testing.T) {
	m := New(smallFixtureTree(), 10)
	m = down(m) // cursor -> app1.tests.FooTest (class row)

	m = toggleCollapse(m)

	rows := m.VisibleRows()
	wantIDs := []string{
		"app1.tests",
		"app1.tests.FooTest",
		"app2.tests",
		"app2.tests.BarTest",
		"app2.tests.BarTest.test_c",
	}
	if len(rows) != len(wantIDs) {
		t.Fatalf("after collapsing FooTest, VisibleRows() len = %d, want %d (rows=%+v)", len(rows), len(wantIDs), rows)
	}
	for i, id := range wantIDs {
		if rows[i].ID != id {
			t.Errorf("rows[%d].ID = %q, want %q", i, rows[i].ID, id)
		}
	}
}

func TestModel_ToggleCollapse_MethodIsNoOp(t *testing.T) {
	m := New(smallFixtureTree(), 10)
	m = down(m) // FooTest (class)
	m = down(m) // test_a (method, leaf)

	before := m.VisibleRows()
	m = toggleCollapse(m)
	after := m.VisibleRows()

	if len(before) != len(after) {
		t.Fatalf("toggling a leaf method changed row count: before=%d after=%d", len(before), len(after))
	}
	for i := range before {
		if before[i].ID != after[i].ID {
			t.Errorf("row %d ID changed after no-op toggle: %q -> %q", i, before[i].ID, after[i].ID)
		}
	}
}

func TestModel_ToggleSelect_MethodPropagatesTriStateUpward(t *testing.T) {
	m := New(smallFixtureTree(), 10)
	m = down(m) // FooTest (class)
	m = down(m) // test_a (method)

	m = toggleSelect(m)

	rows := m.VisibleRows()
	byID := rowsByID(rows)

	if byID["app1.tests.FooTest.test_a"].Sel != Selected {
		t.Fatalf("test_a Sel = %v, want Selected", byID["app1.tests.FooTest.test_a"].Sel)
	}
	if byID["app1.tests.FooTest.test_b"].Sel != Unselected {
		t.Fatalf("test_b Sel = %v, want Unselected (untouched sibling)", byID["app1.tests.FooTest.test_b"].Sel)
	}
	if byID["app1.tests.FooTest"].Sel != Partial {
		t.Fatalf("FooTest Sel = %v, want Partial (one of two methods selected)", byID["app1.tests.FooTest"].Sel)
	}
	if byID["app1.tests"].Sel != Partial {
		t.Fatalf("app1.tests Sel = %v, want Partial (propagates through class to module)", byID["app1.tests"].Sel)
	}
	if byID["app2.tests"].Sel != Unselected {
		t.Fatalf("app2.tests Sel = %v, want Unselected (untouched sibling module)", byID["app2.tests"].Sel)
	}

	// Select the sibling method too -> class and module become fully Selected.
	m = down(m) // test_b
	m = toggleSelect(m)

	rows = m.VisibleRows()
	byID = rowsByID(rows)
	if byID["app1.tests.FooTest"].Sel != Selected {
		t.Fatalf("FooTest Sel = %v, want Selected once both methods selected", byID["app1.tests.FooTest"].Sel)
	}
	if byID["app1.tests"].Sel != Selected {
		t.Fatalf("app1.tests Sel = %v, want Selected once its only class is fully selected", byID["app1.tests"].Sel)
	}
}

func TestModel_ToggleSelect_ModuleSelectsAllDescendants(t *testing.T) {
	m := New(smallFixtureTree(), 10)

	m = toggleSelect(m) // select app1.tests (module, cursor starts there)

	rows := m.VisibleRows()
	byID := rowsByID(rows)
	for _, id := range []string{"app1.tests", "app1.tests.FooTest", "app1.tests.FooTest.test_a", "app1.tests.FooTest.test_b"} {
		if byID[id].Sel != Selected {
			t.Errorf("%s Sel = %v, want Selected after selecting the module", id, byID[id].Sel)
		}
	}
	if byID["app2.tests"].Sel != Unselected {
		t.Errorf("app2.tests Sel = %v, want Unselected (different module)", byID["app2.tests"].Sel)
	}

	// Toggling the (now fully-Selected) module again must clear the whole subtree.
	m = toggleSelect(m)
	rows = m.VisibleRows()
	byID = rowsByID(rows)
	for _, id := range []string{"app1.tests", "app1.tests.FooTest", "app1.tests.FooTest.test_a", "app1.tests.FooTest.test_b"} {
		if byID[id].Sel != Unselected {
			t.Errorf("%s Sel = %v, want Unselected after deselecting the module", id, byID[id].Sel)
		}
	}
}

func TestModel_VisibleRows_WindowBoundedRegardlessOfOffset(t *testing.T) {
	tr := syntheticTree(3, 2, 4) // 3 modules, 2 classes, 4 methods -> 3+6+24 = 33 nodes
	m := New(tr, 5)

	rows := m.VisibleRows()
	if len(rows) != 5 {
		t.Fatalf("VisibleRows() len = %d, want height 5", len(rows))
	}

	for i := 0; i < 10; i++ {
		m = down(m)
	}
	rows = m.VisibleRows()
	if len(rows) != 5 {
		t.Fatalf("after scrolling, VisibleRows() len = %d, want height 5", len(rows))
	}
}

func TestModel_SetHeight_ReclampsOffsetAroundCursor(t *testing.T) {
	tr := syntheticTree(3, 2, 4) // 33 nodes total
	m := New(tr, 5)

	for i := 0; i < 10; i++ {
		m = down(m)
	}
	if m.Cursor() != 10 {
		t.Fatalf("Cursor() = %d, want 10", m.Cursor())
	}
	rows := m.VisibleRows()
	if len(rows) != 5 {
		t.Fatalf("VisibleRows() len = %d, want 5 before resize", len(rows))
	}
	if rows[len(rows)-1].ID != m.flat[m.cursor].id {
		t.Fatalf("cursor row not within the pre-resize window: last visible=%q, cursor row=%q", rows[len(rows)-1].ID, m.flat[m.cursor].id)
	}

	// Shrinking the window must keep the cursor visible.
	m = m.SetHeight(2)
	rows = m.VisibleRows()
	if len(rows) != 2 {
		t.Fatalf("VisibleRows() len = %d, want 2 after SetHeight(2)", len(rows))
	}
	cursorVisible := false
	for _, r := range rows {
		if r.ID == m.flat[m.cursor].id {
			cursorVisible = true
		}
	}
	if !cursorVisible {
		t.Fatalf("cursor row %q not visible after shrinking the window, rows=%+v", m.flat[m.cursor].id, rows)
	}

	// Growing the window must reveal more rows, still containing the cursor.
	m = m.SetHeight(33)
	rows = m.VisibleRows()
	if len(rows) != 33 {
		t.Fatalf("VisibleRows() len = %d, want 33 (whole tree) after SetHeight(33)", len(rows))
	}
}

func TestModel_SelectedLabels_NoSelection_IsEmpty(t *testing.T) {
	m := New(smallFixtureTree(), 10)

	got := m.SelectedLabels()
	if len(got) != 0 {
		t.Fatalf("SelectedLabels() = %v, want empty (nothing selected)", got)
	}
}

func TestModel_SelectedLabels_SingleMethod(t *testing.T) {
	m := New(smallFixtureTree(), 10)
	m = down(m) // FooTest (class)
	m = down(m) // test_a (method)
	m = toggleSelect(m)

	got := m.SelectedLabels()
	want := []string{"app1.tests.FooTest.test_a"}
	if !equalStrings(got, want) {
		t.Fatalf("SelectedLabels() = %v, want %v", got, want)
	}
}

// TestModel_SelectedLabels_FullySelectedModule_ContributesOnlyItsOwnID
// proves the minimal-covering-set contract: a fully Selected node
// contributes its own dotted id directly (manage.py test runs everything
// under that path) -- its descendants are never separately listed.
func TestModel_SelectedLabels_FullySelectedModule_ContributesOnlyItsOwnID(t *testing.T) {
	m := New(smallFixtureTree(), 10)
	m = toggleSelect(m) // select app1.tests (module, cursor starts there)

	got := m.SelectedLabels()
	want := []string{"app1.tests"}
	if !equalStrings(got, want) {
		t.Fatalf("SelectedLabels() = %v, want %v (only the module id, no descendant ids)", got, want)
	}
}

// TestModel_SelectedLabels_PartialSelection_WalksIntoDescendants proves the
// other half: a Partial node is walked into so only its actually-Selected
// descendants appear, never the Partial node's own id (running "the whole
// partial subtree" would run more than what's checked).
func TestModel_SelectedLabels_PartialSelection_WalksIntoDescendants(t *testing.T) {
	m := New(smallFixtureTree(), 10)
	m = down(m) // FooTest (class)
	m = down(m) // test_a (method)
	m = toggleSelect(m)

	got := m.SelectedLabels()
	want := []string{"app1.tests.FooTest.test_a"}
	if !equalStrings(got, want) {
		t.Fatalf("SelectedLabels() = %v, want %v (FooTest/app1.tests stay Partial, walked into rather than listed)", got, want)
	}
}

func TestModel_SelectedLabels_MixedAcrossModules_PreservesTreeOrder(t *testing.T) {
	m := New(smallFixtureTree(), 10)

	// Select app1.tests.FooTest.test_b (method 2 of module 1).
	m = down(m) // FooTest (class)
	m = down(m) // test_a
	m = down(m) // test_b
	m = toggleSelect(m)

	// Select the whole of app2.tests (module).
	m = down(m) // app2.tests (module)
	m = toggleSelect(m)

	got := m.SelectedLabels()
	want := []string{"app1.tests.FooTest.test_b", "app2.tests"}
	if !equalStrings(got, want) {
		t.Fatalf("SelectedLabels() = %v, want %v (tree order: module1 methods before module2)", got, want)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func rowsByID(rows []Row) map[string]Row {
	out := make(map[string]Row, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out
}

// pytestFixtureTree mixes a bare module-level function with a nested
// class (arbitrary depth beyond django's fixed module->class->method) --
// the shape ui/tree's generalized walker must render correctly (see
// design: "Tree model generalization", task 3.5):
//
//	test_mod.py                              (module)
//	  test_mod.py::test_bare                  (function, direct child of module)
//	  test_mod.py::Outer                      (class)
//	    test_mod.py::Outer::Inner             (nested class)
//	      test_mod.py::Outer::Inner::test_deep (method, depth 3 under the module)
func pytestFixtureTree() discovery.Tree {
	return discovery.Tree{
		Engine: discovery.EnginePytest,
		Roots: []discovery.Node{
			{
				ID: "test_mod.py", Label: "test_mod.py", Kind: discovery.KindModule,
				Children: []discovery.Node{
					{ID: "test_mod.py::test_bare", Label: "test_bare", Kind: discovery.KindFunction},
					{
						ID: "test_mod.py::Outer", Label: "Outer", Kind: discovery.KindClass,
						Children: []discovery.Node{
							{
								ID: "test_mod.py::Outer::Inner", Label: "Inner", Kind: discovery.KindClass,
								Children: []discovery.Node{
									{ID: "test_mod.py::Outer::Inner::test_deep", Label: "test_deep", Kind: discovery.KindMethod},
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestNew_PytestArbitraryDepth_BareFunctionAndNestedClassRenderCorrectly(t *testing.T) {
	m := New(pytestFixtureTree(), 10)

	rows := m.VisibleRows()
	wantIDs := []string{
		"test_mod.py",
		"test_mod.py::test_bare",
		"test_mod.py::Outer",
		"test_mod.py::Outer::Inner",
		"test_mod.py::Outer::Inner::test_deep",
	}
	if len(rows) != len(wantIDs) {
		t.Fatalf("VisibleRows() len = %d, want %d (rows=%+v)", len(rows), len(wantIDs), rows)
	}
	for i, id := range wantIDs {
		if rows[i].ID != id {
			t.Errorf("rows[%d].ID = %q, want %q", i, rows[i].ID, id)
		}
	}

	byID := rowsByID(rows)
	if byID["test_mod.py::test_bare"].Kind != KindFunction {
		t.Errorf("test_bare Kind = %v, want KindFunction", byID["test_mod.py::test_bare"].Kind)
	}
	if byID["test_mod.py::test_bare"].Depth != 1 {
		t.Errorf("test_bare Depth = %d, want 1 (direct module child)", byID["test_mod.py::test_bare"].Depth)
	}
	if byID["test_mod.py::Outer::Inner"].Kind != KindClass {
		t.Errorf("Inner Kind = %v, want KindClass (nested class)", byID["test_mod.py::Outer::Inner"].Kind)
	}
	if byID["test_mod.py::Outer::Inner"].Depth != 2 {
		t.Errorf("Inner Depth = %d, want 2 (module->Outer->Inner)", byID["test_mod.py::Outer::Inner"].Depth)
	}
	deep := byID["test_mod.py::Outer::Inner::test_deep"]
	if deep.Kind != KindMethod {
		t.Errorf("test_deep Kind = %v, want KindMethod", deep.Kind)
	}
	if deep.Depth != 3 {
		t.Errorf("test_deep Depth = %d, want 3 (one level deeper than django's fixed depth ever reaches)", deep.Depth)
	}
	if deep.HasChildren {
		t.Errorf("test_deep HasChildren = %v, want false (leaf)", deep.HasChildren)
	}
}

func TestModel_View_RendersPytestFunctionAndNestedClassWithoutCrashing(t *testing.T) {
	m := New(pytestFixtureTree(), 10)

	out := m.View()
	for _, want := range []string{"test_mod.py", "test_bare", "Outer", "Inner", "test_deep"} {
		if !strings.Contains(out, want) {
			t.Errorf("View() output missing %q; output=%q", want, out)
		}
	}
}

func rowLabels(m Model) []string {
	rows := m.VisibleRows()
	labels := make([]string, len(rows))
	for i, r := range rows {
		labels[i] = r.Label
	}
	return labels
}

func typeQuery(m Model, s string) Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	for _, r := range s {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return m
}

// TestSearch_FiltersToMatchesAndAncestors proves typing a query narrows the
// visible rows to matching nodes plus the ancestor path that reaches them,
// revealing matches even under collapsed parents.
func TestSearch_FiltersToMatchesAndAncestors(t *testing.T) {
	m := New(smallFixtureTree(), 50)

	m = typeQuery(m, "test_c")
	if !m.Searching() {
		t.Fatal("after '/', Searching() = false, want true")
	}

	got := rowLabels(m)
	// Only app2's path to test_c should remain: app2/tests.py -> BarTest -> test_c.
	want := []string{"app2/tests.py", "BarTest", "test_c"}
	if len(got) != len(want) {
		t.Fatalf("filtered rows = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("filtered rows = %v, want %v", got, want)
		}
	}

	// Esc clears the filter -> the whole tree returns.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.Searching() {
		t.Error("after esc, Searching() = true, want false")
	}
	if len(rowLabels(m)) <= len(want) {
		t.Errorf("after clearing filter, only %d rows visible, want the full tree back", len(rowLabels(m)))
	}
}

// TestFoldAll_TogglesEveryModule proves 'z' collapses every collapsible node
// (so only top-level module rows show) and toggles back to fully expanded.
func TestFoldAll_TogglesEveryModule(t *testing.T) {
	m := New(smallFixtureTree(), 50)
	expanded := len(rowLabels(m))

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("z")})
	folded := rowLabels(m)
	// Only the two module roots remain.
	if len(folded) != 2 {
		t.Fatalf("after fold-all, visible rows = %v, want just the 2 module roots", folded)
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("z")})
	if len(rowLabels(m)) != expanded {
		t.Errorf("after unfold-all, visible rows = %d, want the original %d", len(rowLabels(m)), expanded)
	}
}
