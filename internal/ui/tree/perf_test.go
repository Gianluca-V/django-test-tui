package tree

import (
	tea "github.com/charmbracelet/bubbletea"
	"testing"
)

// TestModel_WindowedRenderIsOVisible is the performance guard for the
// custom tree component against a synthetic 5000-test tree (the design's
// explicit scale target: "must scale to thousands of tests"). It proves
// two separate O(visible) properties that VisibleRows()/View() alone
// cannot prove by row-count assertions:
//
//  1. VisibleRows() never returns more than `height` rows, regardless of
//     how many of the 5000 tests exist -- the render path is bounded by
//     the window, not the tree size.
//  2. Cursor navigation (moveCursor/clampOffset) across the whole 5000-test
//     tree never triggers rebuildFlat -- it is pure O(1) bookkeeping per
//     keystroke, not an O(total nodes) re-flatten. rebuildFlat only runs
//     when the visible set changes (a collapse/expand toggle), which is
//     asserted separately below.
func TestModel_WindowedRenderIsOVisible(t *testing.T) {
	const (
		modules          = 100
		classesPerModule = 10
		methodsPerClass  = 5 // 100 * 10 * 5 = 5000 test methods
		height           = 20
	)

	tr := syntheticTree(modules, classesPerModule, methodsPerClass)
	m := New(tr, height)

	totalNodes := modules + modules*classesPerModule + modules*classesPerModule*methodsPerClass
	if len(m.flat) != totalNodes {
		t.Fatalf("synthetic tree flat len = %d, want %d (fixture builder is wrong, guard would be meaningless)", len(m.flat), totalNodes)
	}

	rows := m.VisibleRows()
	if len(rows) != height {
		t.Fatalf("VisibleRows() len = %d, want exactly height=%d for a %d-node tree", len(rows), height, totalNodes)
	}

	flattenCountAfterNew := m.flattenCount
	if flattenCountAfterNew != 1 {
		t.Fatalf("flattenCount after New() = %d, want 1 (exactly one initial flatten)", flattenCountAfterNew)
	}

	// Walk the cursor across the ENTIRE 5000-test tree. If moveCursor
	// triggered a rebuildFlat per step, this would be an O(n^2) scan over
	// n=5000+ nodes and flattenCount would climb into the thousands.
	for i := 0; i < totalNodes+50; i++ {
		m = down(m)

		rows := m.VisibleRows()
		if len(rows) > height {
			t.Fatalf("step %d: VisibleRows() len = %d, exceeds height=%d", i, len(rows), height)
		}
	}

	if m.flattenCount != flattenCountAfterNew {
		t.Fatalf("flattenCount after %d cursor moves = %d, want unchanged at %d -- cursor movement must not re-flatten the tree", totalNodes+50, m.flattenCount, flattenCountAfterNew)
	}

	// Cursor must have clamped at the last row, not walked off the end.
	if m.Cursor() != totalNodes-1 {
		t.Fatalf("Cursor() after overshoot = %d, want clamped to %d", m.Cursor(), totalNodes-1)
	}

	// Sanity: collapsing DOES rebuild flat (proves flattenCount is a real
	// signal, not a counter that never increments).
	m2 := New(tr, height)
	m2 = toggleCollapse(m2) // collapses the first module (5000-tree root)
	if m2.flattenCount != 2 {
		t.Fatalf("flattenCount after one collapse toggle = %d, want 2", m2.flattenCount)
	}
}

// BenchmarkModel_VisibleRows_5000Tests provides an empirical, run-with
// -bench measurement to accompany the structural O(visible) guard above:
// the per-call cost of VisibleRows() against a 5000-test tree should stay
// flat regardless of where the cursor/offset sits in the tree.
func BenchmarkModel_VisibleRows_5000Tests(b *testing.B) {
	tr := syntheticTree(100, 10, 5) // 5000 test methods
	m := New(tr, 20)
	for i := 0; i < 2000; i++ {
		var cmd tea.Cmd
		m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyDown})
		_ = cmd
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.VisibleRows()
	}
}
