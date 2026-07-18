package history

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/persistence"
)

func twoRuns() []persistence.RunSummary {
	// Built in time.Local (not UTC) deliberately: runItem.Title() renders
	// StartedAt.Local(), so asserting on it in a timezone-independent way
	// means constructing the fixture already in local time -- otherwise
	// this test's expected string would only match on a UTC host.
	return []persistence.RunSummary{
		{
			ID:         2,
			StartedAt:  time.Date(2026, 7, 18, 10, 0, 0, 0, time.Local),
			DurationMs: 500,
			Selection:  []string{"app1.tests"},
			Passed:     3, Failed: 1,
		},
		{
			ID:         1,
			StartedAt:  time.Date(2026, 7, 18, 9, 0, 0, 0, time.Local),
			DurationMs: 250,
			Selection:  nil,
			Passed:     5,
		},
	}
}

func TestModel_View_BeforeAnyLoad_ShowsLoadingState(t *testing.T) {
	m := New()

	view := m.View()

	if !strings.Contains(view, "loading") {
		t.Errorf("View() = %q, want it to mention loading before SetRuns has ever been called", view)
	}
}

func TestModel_SetRuns_EmptyList_ShowsEmptyState(t *testing.T) {
	m := New().SetRuns(nil, nil)

	view := m.View()

	if !strings.Contains(view, "no runs yet") {
		t.Errorf("View() = %q, want an explicit empty-history state", view)
	}
}

func TestModel_SetRuns_LoadError_ShowsActionableErrorNotCrash(t *testing.T) {
	wantErr := errors.New("disk full")
	m := New().SetRuns(nil, wantErr)

	view := m.View()

	if !strings.Contains(view, "disk full") {
		t.Errorf("View() = %q, want it to surface the load error %q", view, wantErr)
	}
}

func TestModel_SetRuns_WithRuns_ListsBothRuns(t *testing.T) {
	m := New().SetRuns(twoRuns(), nil)

	view := m.View()

	if !strings.Contains(view, "2026-07-18 10:00:00") {
		t.Errorf("View() = %q, want the newer run's timestamp rendered", view)
	}
	if !strings.Contains(view, "2026-07-18 09:00:00") {
		t.Errorf("View() = %q, want the older run's timestamp rendered", view)
	}
}

func TestModel_SelectedRunID_DefaultsToFirstItem(t *testing.T) {
	m := New().SetRuns(twoRuns(), nil)

	id, ok := m.SelectedRunID()
	if !ok {
		t.Fatal("SelectedRunID() ok = false, want true with runs loaded")
	}
	if id != 2 {
		t.Errorf("SelectedRunID() = %d, want 2 (the first/newest item, cursor starts at 0)", id)
	}
}

func TestModel_SelectedRunID_MovesWithCursor(t *testing.T) {
	m := New().SetRuns(twoRuns(), nil)

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})

	id, ok := m.SelectedRunID()
	if !ok {
		t.Fatal("SelectedRunID() ok = false, want true")
	}
	if id != 1 {
		t.Errorf("SelectedRunID() after moving down = %d, want 1 (the second item)", id)
	}
}

func TestModel_SelectedRunID_EmptyList_ReturnsFalse(t *testing.T) {
	m := New().SetRuns(nil, nil)

	_, ok := m.SelectedRunID()
	if ok {
		t.Error("SelectedRunID() ok = true, want false for an empty run list")
	}
}

func TestModel_SetDetail_SwitchesToDetailPhaseAndRendersPerTestBreakdown(t *testing.T) {
	m := New().SetRuns(twoRuns(), nil)

	detail := persistence.RunDetail{
		RunSummary: persistence.RunSummary{ID: 2, Passed: 1, Failed: 1},
		TestResults: []persistence.TestResultRecord{
			{NodeID: "app1.tests.FooTest.test_a", Outcome: "PASS", DurationMs: 5},
			{NodeID: "app1.tests.FooTest.test_b", Outcome: "FAIL", DurationMs: 9, Traceback: "AssertionError: boom"},
		},
	}
	m = m.SetDetail(detail, true, nil)

	if !m.ShowingDetail() {
		t.Fatal("ShowingDetail() = false, want true after SetDetail")
	}
	view := m.View()
	if !strings.Contains(view, "app1.tests.FooTest.test_a") || !strings.Contains(view, "app1.tests.FooTest.test_b") {
		t.Errorf("View() = %q, want both test node ids rendered", view)
	}
	if !strings.Contains(view, "AssertionError: boom") {
		t.Errorf("View() = %q, want the failing test's traceback rendered", view)
	}
}

func TestModel_SetDetail_NotFound_ShowsMessageNotCrash(t *testing.T) {
	m := New().SetRuns(twoRuns(), nil)

	m = m.SetDetail(persistence.RunDetail{}, false, nil)

	if !m.ShowingDetail() {
		t.Fatal("ShowingDetail() = false, want true even for a not-found result (still a valid detail phase)")
	}
	if !strings.Contains(m.View(), "not found") {
		t.Errorf("View() = %q, want an explicit not-found message", m.View())
	}
}

func TestModel_SetDetail_Error_ShowsErrorNotCrash(t *testing.T) {
	m := New().SetRuns(twoRuns(), nil)
	wantErr := errors.New("query failed")

	m = m.SetDetail(persistence.RunDetail{}, false, wantErr)

	if !strings.Contains(m.View(), "query failed") {
		t.Errorf("View() = %q, want it to surface the detail load error", m.View())
	}
}

func TestModel_CloseDetail_ReturnsToListPhaseWithListStatePreserved(t *testing.T) {
	m := New().SetRuns(twoRuns(), nil)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown}) // select the second run
	detail := persistence.RunDetail{RunSummary: persistence.RunSummary{ID: 1}}
	m = m.SetDetail(detail, true, nil)

	m = m.CloseDetail()

	if m.ShowingDetail() {
		t.Fatal("ShowingDetail() = true, want false after CloseDetail")
	}
	id, ok := m.SelectedRunID()
	if !ok || id != 1 {
		t.Errorf("SelectedRunID() after CloseDetail = (%d, %v), want (1, true) -- list cursor must survive a detail round trip", id, ok)
	}
}

func TestModel_SelectedRunID_WhileShowingDetail_ReturnsFalse(t *testing.T) {
	m := New().SetRuns(twoRuns(), nil)
	m = m.SetDetail(persistence.RunDetail{RunSummary: persistence.RunSummary{ID: 2}}, true, nil)

	_, ok := m.SelectedRunID()
	if ok {
		t.Error("SelectedRunID() ok = true while showing detail, want false -- prevents a stray 'enter' from re-triggering a load")
	}
}

func TestModel_SetSize_ResizesListAndViewport(t *testing.T) {
	m := New().SetSize(80, 24)

	if got := m.list.Width(); got != 80 {
		t.Errorf("list width = %d, want 80", got)
	}
	if got := m.viewport.Width; got != 80 {
		t.Errorf("viewport width = %d, want 80", got)
	}
}
