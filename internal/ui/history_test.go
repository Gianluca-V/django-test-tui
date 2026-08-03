package ui

import (
	"errors"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/persistence"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
)

// fakeStore is a test double for persistence.Store -- internal/ui depends
// only on this interface, never internal/persistence's concrete
// *SQLiteStore, so tests never touch a real SQLite file.
type fakeStore struct {
	mu sync.Mutex

	runs    []persistence.RunSummary
	listErr error

	detail    persistence.RunDetail
	detailOk  bool
	detailErr error

	saved   []persistence.RunRecord
	saveErr error
	saveID  int64
}

func (f *fakeStore) ListRuns() ([]persistence.RunSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs, f.listErr
}

func (f *fakeStore) GetRun(id int64) (persistence.RunDetail, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.detail, f.detailOk, f.detailErr
}

func (f *fakeStore) SaveRun(rec persistence.RunRecord) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved = append(f.saved, rec)
	return f.saveID, f.saveErr
}

func (f *fakeStore) savedRuns() []persistence.RunRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]persistence.RunRecord(nil), f.saved...)
}

func fixedClock(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

func TestModel_Init_LoadsHistoryWhenStoreProvided(t *testing.T) {
	store := &fakeStore{runs: []persistence.RunSummary{{ID: 1, Passed: 1}}}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(store)

	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() cmd = nil, want a batch including discovery and history load")
	}

	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("Init() cmd() = %T, want tea.BatchMsg (discover + history load)", msg)
	}

	var sawHistory bool
	for _, sub := range batch {
		switch sub().(type) {
		case historyLoadedMsg:
			sawHistory = true
		}
	}
	if !sawHistory {
		t.Fatal("Init()'s batch did not include a history-loading command")
	}
}

func TestModel_Init_NilStore_SkipsHistoryLoad(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})

	cmd := m.Init()
	msg := cmd()

	// No store wired -- Init() must still behave exactly as it did before
	// PR2 (a single unbatched discovery command), proving a nil store is
	// truly a no-op rather than changing existing discovery-only behavior.
	if _, ok := msg.(treeDiscoveredMsg); !ok {
		t.Fatalf("Init() cmd() = %T, want treeDiscoveredMsg (unbatched, no store wired)", msg)
	}
}

func TestModel_HistoryLoadedMsg_PopulatesHistoryScreen(t *testing.T) {
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(&fakeStore{})

	runs := []persistence.RunSummary{{ID: 1, Passed: 2}}
	updated, cmd := m.Update(historyLoadedMsg{runs: runs})
	if cmd != nil {
		t.Fatalf("Update(historyLoadedMsg) cmd = %v, want nil", cmd)
	}
	mm := updated.(Model)

	id, ok := mm.historyScreen.SelectedRunID()
	if !ok || id != 1 {
		t.Errorf("historyScreen.SelectedRunID() = (%d, %v), want (1, true)", id, ok)
	}
}

func TestModel_RunCompleted_PersistsRunAndRefreshesHistory(t *testing.T) {
	store := &fakeStore{saveID: 42}
	startedAt := time.Date(2026, 7, 18, 8, 0, 0, 0, time.UTC)
	finishedAt := startedAt.Add(3 * time.Second)

	clockCalls := 0
	clock := func() time.Time {
		clockCalls++
		if clockCalls == 1 {
			return startedAt
		}
		return finishedAt
	}

	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(store).withClock(clock)

	handle := newFakeRunHandle()
	updated, _ := m.Update(runStartedMsg{gen: 0, selection: []string{"app1.tests.FooTest.test_a"}, handle: handle})
	m = updated.(Model)
	if m.runStartedAt != startedAt {
		t.Fatalf("runStartedAt = %v, want %v (from the injected clock's first call)", m.runStartedAt, startedAt)
	}

	batch := runscreen.EventBatchMsg{
		Gen: 0,
		Events: []pyshim.Event{
			{Event: pyshim.EventTestStart, ID: "app1.tests.FooTest.test_a"},
			{Event: pyshim.EventTestEnd, ID: "app1.tests.FooTest.test_a", Outcome: pyshim.OutcomePass, DurationMs: 7},
			{
				Event:  pyshim.EventRunEnd,
				Passed: 1, Failed: 0, Errored: 0, Skipped: 0,
				ExpectedFailures: 0, UnexpectedSuccesses: 0,
			},
		},
		Closed: true,
	}
	updated, cmd := m.Update(batch)
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("Update(EventBatchMsg with run_end) cmd = nil, want a save-run command dispatched")
	}
	// Drain whatever cmd(s) were produced (save + any nested batch) so the
	// fake store actually observes the SaveRun call, mirroring how a real
	// tea.Program would execute them.
	drainCmd(t, cmd)

	saved := store.savedRuns()
	if len(saved) != 1 {
		t.Fatalf("store.savedRuns() len = %d, want 1", len(saved))
	}
	rec := saved[0]
	if rec.Passed != 1 {
		t.Errorf("saved RunRecord.Passed = %d, want 1", rec.Passed)
	}
	if rec.DurationMs != 3000 {
		t.Errorf("saved RunRecord.DurationMs = %d, want 3000 (finishedAt - startedAt)", rec.DurationMs)
	}
	if len(rec.Selection) != 1 || rec.Selection[0] != "app1.tests.FooTest.test_a" {
		t.Errorf("saved RunRecord.Selection = %v, want [app1.tests.FooTest.test_a]", rec.Selection)
	}
	if len(rec.TestResults) != 1 || rec.TestResults[0].NodeID != "app1.tests.FooTest.test_a" || rec.TestResults[0].Outcome != "PASS" {
		t.Errorf("saved RunRecord.TestResults = %+v, want one PASS result for app1.tests.FooTest.test_a", rec.TestResults)
	}
}

// TestModel_RunCancelled_PersistsPartialResults covers the behavior change
// (user request): a cancelled run must ALSO be persisted, with whatever
// per-test results it produced before cancellation, so the history keeps
// every executed test -- not only fully-completed runs.
func TestModel_RunCancelled_PersistsPartialResults(t *testing.T) {
	store := &fakeStore{}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(store).withClock(fixedClock(time.Now()))

	handle := newFakeRunHandle()
	updated, _ := m.Update(runStartedMsg{gen: 0, selection: []string{"a"}, handle: handle})
	m = updated.(Model)

	// One test finished before the user cancels, then the channel closes
	// with no run_end -> StateCancelled with one recorded result.
	updated, _ = m.Update(runscreen.EventBatchMsg{Gen: 0, Events: []pyshim.Event{
		{Event: pyshim.EventTestStart, ID: "a"},
		{Event: pyshim.EventTestEnd, ID: "a", Outcome: pyshim.OutcomePass, DurationMs: 5},
	}})
	m = updated.(Model)
	updated, _ = m.cancelActiveRun()
	m = updated.(Model)
	updated, cmd := m.Update(runscreen.EventBatchMsg{Gen: 0, Closed: true})
	m = updated.(Model)
	if m.runScreen.State() != runscreen.StateCancelled {
		t.Fatalf("runScreen.State() = %v, want StateCancelled", m.runScreen.State())
	}
	if cmd != nil {
		drainCmd(t, cmd)
	}

	saved := store.savedRuns()
	if len(saved) != 1 {
		t.Fatalf("store.savedRuns() len = %d, want 1 -- a cancelled run must now be persisted", len(saved))
	}
	// The derived summary reflects the one test that ran (EffectiveCounts).
	if saved[0].Passed != 1 {
		t.Errorf("saved cancelled run Passed = %d, want 1 (derived from rows)", saved[0].Passed)
	}
	if len(saved[0].TestResults) != 1 {
		t.Errorf("saved cancelled run TestResults len = %d, want 1", len(saved[0].TestResults))
	}
}

// TestModel_RunIncomplete_PersistsPartialResults is the companion: an
// incomplete run (channel closed with no run_end, no cancel) is also
// persisted now.
func TestModel_RunIncomplete_PersistsPartialResults(t *testing.T) {
	store := &fakeStore{}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(store).withClock(fixedClock(time.Now()))

	handle := newFakeRunHandle()
	updated, _ := m.Update(runStartedMsg{gen: 0, selection: []string{"a"}, handle: handle})
	m = updated.(Model)

	updated, cmd := m.Update(runscreen.EventBatchMsg{Gen: 0, Closed: true})
	m = updated.(Model)
	if m.runScreen.State() != runscreen.StateIncomplete {
		t.Fatalf("runScreen.State() = %v, want StateIncomplete", m.runScreen.State())
	}
	if cmd != nil {
		drainCmd(t, cmd)
	}

	if len(store.savedRuns()) != 1 {
		t.Errorf("store.savedRuns() len = %d, want 1 -- an incomplete run must now be persisted", len(store.savedRuns()))
	}
}

func TestModel_NilStore_RunCompleted_DoesNotCrashAndDoesNotSave(t *testing.T) {
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{})

	handle := newFakeRunHandle()
	updated, _ := m.Update(runStartedMsg{gen: 0, selection: []string{"a"}, handle: handle})
	m = updated.(Model)

	updated, _ = m.Update(runscreen.EventBatchMsg{
		Gen:    0,
		Events: []pyshim.Event{{Event: pyshim.EventRunEnd, Passed: 1}},
		Closed: true,
	})
	m = updated.(Model)

	if m.runScreen.State() != runscreen.StateCompleted {
		t.Fatalf("runScreen.State() = %v, want StateCompleted", m.runScreen.State())
	}
	// No panic reaching here is the assertion -- a nil store must be a
	// true no-op, per design: "ui depends on interfaces, not concretes".
}

func TestModel_RunSavedMsg_Success_RefreshesHistory(t *testing.T) {
	store := &fakeStore{runs: []persistence.RunSummary{{ID: 9, Passed: 1}}}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(store)

	updated, cmd := m.Update(runSavedMsg{})
	if cmd == nil {
		t.Fatal("Update(runSavedMsg{}) cmd = nil, want a history-refresh command")
	}
	msg := cmd()
	if _, ok := msg.(historyLoadedMsg); !ok {
		t.Fatalf("Update(runSavedMsg{}) cmd() = %T, want historyLoadedMsg", msg)
	}
	_ = updated
}

func TestModel_RunSavedMsg_Failure_SurfacesNoteWithoutCrashing(t *testing.T) {
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(&fakeStore{})

	updated, cmd := m.Update(runSavedMsg{err: errors.New("disk full")})
	if cmd != nil {
		t.Fatalf("Update(runSavedMsg{err}) cmd = %v, want nil", cmd)
	}
	mm := updated.(Model)
	if mm.runNote == "" {
		t.Fatal("runNote is empty, want a note describing the save failure")
	}
}

func TestModel_OpenHistoryDetail_DispatchesLoadAndSetsDetailOnResult(t *testing.T) {
	store := &fakeStore{
		runs:     []persistence.RunSummary{{ID: 5, Passed: 1}},
		detail:   persistence.RunDetail{RunSummary: persistence.RunSummary{ID: 5, Passed: 1}},
		detailOk: true,
	}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(store)
	updated, _ := m.Update(historyLoadedMsg{runs: store.runs})
	m = updated.(Model)
	m.screen = ScreenHistory

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("Update(enter) on ScreenHistory cmd = nil, want a detail-load command")
	}
	msg := cmd()
	detailMsg, ok := msg.(historyDetailLoadedMsg)
	if !ok {
		t.Fatalf("cmd() = %T, want historyDetailLoadedMsg", msg)
	}

	updated, _ = m.Update(detailMsg)
	m = updated.(Model)
	if !m.historyScreen.ShowingDetail() {
		t.Fatal("historyScreen.ShowingDetail() = false, want true after historyDetailLoadedMsg")
	}
}

func TestModel_HistoryBack_ClosesDetailOnlyWhenShowingDetail(t *testing.T) {
	store := &fakeStore{runs: []persistence.RunSummary{{ID: 5}}}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(store)
	updated, _ := m.Update(historyLoadedMsg{runs: store.runs})
	m = updated.(Model)
	m.screen = ScreenHistory
	m.historyScreen = m.historyScreen.SetDetail(persistence.RunDetail{RunSummary: persistence.RunSummary{ID: 5}}, true, nil)

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)

	if m.historyScreen.ShowingDetail() {
		t.Fatal("historyScreen.ShowingDetail() = true after esc, want false")
	}
	if m.screen != ScreenHistory {
		t.Fatalf("screen = %v after closing detail, want to stay on ScreenHistory", m.screen)
	}
}

// drainCmd recursively executes cmd (and, if it produces a tea.BatchMsg,
// every sub-command in it) -- mirroring how a real tea.Program drives
// commands to completion, since a unit test has no Program to do this for
// it.
func drainCmd(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			drainCmd(t, sub)
		}
	}
}
