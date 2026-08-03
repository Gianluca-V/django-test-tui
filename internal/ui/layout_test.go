package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// applyWindowSize is a small helper that feeds a tea.WindowSizeMsg and
// returns the updated Model, so layout tests exercise the framed (non-
// fallback) View path.
func applyWindowSize(t *testing.T, m Model, w, h int) Model {
	t.Helper()
	updated, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return updated.(Model)
}

// TestView_TwoPanelDashboard_ShowsTestsAndRightPanelTogether locks in the
// core of the multi-panel redesign: once sized and discovery is ready, the
// Discovery screen renders BOTH the Tests sidebar (the tree, with its
// modules) AND the right main panel simultaneously, inside rounded borders
// -- not one screen at a time.
func TestView_TwoPanelDashboard_ShowsTestsAndRightPanelTogether(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})
	m = applyWindowSize(t, m, 100, 30)
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)

	view := m.View()

	// Left (Tests) panel: the tree's module row is present.
	if !strings.Contains(view, "app1/tests.py") {
		t.Errorf("View() missing the Tests sidebar content (tree module row)")
	}
	// Both panel titles render side by side (Tests sidebar + Run main panel).
	if !strings.Contains(view, "Tests") {
		t.Errorf("View() missing the %q panel title", "Tests")
	}
	if !strings.Contains(view, "Run") {
		t.Errorf("View() missing the %q panel title", "Run")
	}
	// Rounded-border chrome is present (a lipgloss RoundedBorder corner).
	if !strings.Contains(view, "╮") && !strings.Contains(view, "╭") {
		t.Errorf("View() missing rounded-border chrome; got no ╭/╮ corners")
	}
}

// TestView_PreSize_FallsBackToPlainStacking proves the size guard: with no
// WindowSizeMsg yet (width/height still zero), View avoids the framed
// layout so size-less unit tests stay on the simple, stable output path.
func TestView_PreSize_FallsBackToPlainStacking(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})
	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)

	view := m.View()

	// No rounded border is drawn before a size is known.
	if strings.Contains(view, "╭") || strings.Contains(view, "╮") {
		t.Errorf("pre-size View() unexpectedly drew rounded-border chrome")
	}
	// The tree content is still shown (plain stacking).
	if !strings.Contains(view, "app1/tests.py") {
		t.Errorf("pre-size View() missing tree content")
	}
}
