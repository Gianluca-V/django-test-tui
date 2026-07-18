package ui

import (
	"reflect"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/ui/fallback"
	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
)

// fakeEnvResolver is a test double for environment.Resolver -- internal/ui
// depends only on this interface, never internal/environment's concrete
// DefaultResolver, so tests never touch the real filesystem/PATH.
type fakeEnvResolver struct {
	interps     []environment.Interpreter
	detectErr   error
	settings    []string
	settingsErr error
}

func (f fakeEnvResolver) Detect() ([]environment.Interpreter, error) { return f.interps, f.detectErr }
func (f fakeEnvResolver) SettingsModules() ([]string, error)         { return f.settings, f.settingsErr }

func TestModel_Init_DetectsEnvironmentWhenResolverProvided(t *testing.T) {
	resolver := fakeEnvResolver{interps: []environment.Interpreter{{Path: "/x/python", Source: "venv"}}}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithEnvironment(resolver)

	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() cmd = nil, want a batch including discovery and environment detection")
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("Init() cmd() = %T, want tea.BatchMsg (discover + env detect)", msg)
	}

	var sawEnv bool
	for _, sub := range batch {
		if _, ok := sub().(envDetectedMsg); ok {
			sawEnv = true
		}
	}
	if !sawEnv {
		t.Fatal("Init()'s batch did not include an environment-detection command")
	}
}

func TestModel_Init_NilEnvResolver_SkipsDetection(t *testing.T) {
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, &fakeTestRunner{})

	cmd := m.Init()
	msg := cmd()

	// No resolver wired -- Init() must behave exactly as it did before
	// PR3 (a single unbatched discovery command), proving a nil resolver
	// is truly a no-op, mirroring the nil-store precedent from PR2.
	if _, ok := msg.(treeDiscoveredMsg); !ok {
		t.Fatalf("Init() cmd() = %T, want treeDiscoveredMsg (unbatched, no resolver wired)", msg)
	}
}

func TestModel_EnvDetectedMsg_PopulatesPickerScreen(t *testing.T) {
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithEnvironment(fakeEnvResolver{})

	interp := environment.Interpreter{Path: "/x/python", Source: "venv"}
	updated, cmd := m.Update(envDetectedMsg{interpreters: []environment.Interpreter{interp}})
	if cmd != nil {
		t.Fatalf("Update(envDetectedMsg) cmd = %v, want nil", cmd)
	}
	mm := updated.(Model)

	if !mm.pickerScreen.Editing() {
		t.Error("pickerScreen.Editing() = false after a single-interpreter envDetectedMsg, want true (fast path)")
	}
}

func TestModel_ConfirmedEnvironmentProfile_UsedByNextRun(t *testing.T) {
	runner := &fakeTestRunner{handle: newFakeRunHandle()}
	interp := environment.Interpreter{Path: "/x/python", Source: "venv"}
	m := NewModel(fakeDiscoverer{tree: smallDiscoveredTree()}, runner).WithEnvironment(fakeEnvResolver{interps: []environment.Interpreter{interp}})

	updated, _ := m.Update(treeDiscoveredMsg{tree: smallDiscoveredTree()})
	m = updated.(Model)
	updated, _ = m.Update(envDetectedMsg{interpreters: []environment.Interpreter{interp}})
	m = updated.(Model)
	m.screen = ScreenEnvironment

	// Confirm the fast-path-selected interpreter with a typed settings
	// module -- deliberately includes 'r'/'c'/'f'/'q', letters that
	// collide with root global keybindings, proving the root model routes
	// them to the picker's text input instead of triggering run/cancel/
	// rerun-failed/quit while editing.
	for _, r := range "config.settings_qa" {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if runner.startCount() != 0 {
		t.Fatalf("runner.startCount() = %d after typing into the settings input, want 0 (must not have quit/run/cancelled)", runner.startCount())
	}

	if m.envProfile.SettingsModule != "config.settings_qa" {
		t.Fatalf("m.envProfile.SettingsModule = %q, want %q after confirming", m.envProfile.SettingsModule, "config.settings_qa")
	}

	m.screen = ScreenDiscovery
	updated, cmd := m.startRunFromSelection()
	m = updated.(Model)
	drainCmd(t, cmd)

	if runner.startCount() != 1 {
		t.Fatalf("runner.startCount() = %d, want 1", runner.startCount())
	}
	if runner.lastProfile().SettingsModule != "config.settings_qa" {
		t.Fatalf("runner.lastProfile().SettingsModule = %q, want %q", runner.lastProfile().SettingsModule, "config.settings_qa")
	}
	if !reflect.DeepEqual(runner.lastProfile().Interpreter, interp) {
		t.Fatalf("runner.lastProfile().Interpreter = %+v, want %+v", runner.lastProfile().Interpreter, interp)
	}
}

func TestModel_QuitKeyDuringSettingsEditing_DoesNotQuit(t *testing.T) {
	interp := environment.Interpreter{Path: "/x/python", Source: "venv"}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithEnvironment(fakeEnvResolver{})
	updated, _ := m.Update(envDetectedMsg{interpreters: []environment.Interpreter{interp}})
	m = updated.(Model)
	m.screen = ScreenEnvironment
	if !m.pickerScreen.Editing() {
		t.Fatal("precondition: pickerScreen.Editing() = false, want true")
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	m = updated.(Model)

	if cmd != nil {
		msg := cmd()
		if _, ok := msg.(tea.QuitMsg); ok {
			t.Fatal("Update('q') while editing dispatched tea.Quit, want the key routed to the settings input instead")
		}
	}
	if !m.pickerScreen.Editing() {
		t.Error("pickerScreen.Editing() = false after typing 'q', want still true (still editing, not quit)")
	}
}

func TestModel_RunCompleted_PersistsEnvProfileLabel(t *testing.T) {
	store := &fakeStore{saveID: 1}
	interp := environment.Interpreter{Path: "/x/python", Source: "venv"}
	m := NewModel(fakeDiscoverer{}, &fakeTestRunner{}).WithStore(store).withClock(fixedClock(time.Now()))

	handle := newFakeRunHandle()
	updated, _ := m.Update(runStartedMsg{
		gen:       0,
		selection: []string{"a"},
		handle:    handle,
		profile:   environment.Profile{Interpreter: interp, SettingsModule: "myproj.settings"},
	})
	m = updated.(Model)

	updated, cmd := m.Update(runscreen.EventBatchMsg{
		Gen:    0,
		Events: []pyshim.Event{{Event: pyshim.EventRunEnd, Passed: 1}},
		Closed: true,
	})
	m = updated.(Model)
	drainCmd(t, cmd)

	saved := store.savedRuns()
	if len(saved) != 1 {
		t.Fatalf("store.savedRuns() len = %d, want 1", len(saved))
	}
	if want := "venv | myproj.settings"; saved[0].EnvProfile != want {
		t.Errorf("saved RunRecord.EnvProfile = %q, want %q", saved[0].EnvProfile, want)
	}
}

func TestModel_FallbackRerun_ReusesOriginalRunProfile(t *testing.T) {
	runner := &fakeTestRunner{handle: newFakeRunHandle()}
	interp := environment.Interpreter{Path: "/x/python", Source: "venv"}
	m := NewModel(fakeDiscoverer{}, runner)

	handle := newFakeRunHandle()
	profile := environment.Profile{Interpreter: interp, SettingsModule: "myproj.settings"}
	updated, _ := m.Update(runStartedMsg{gen: 0, selection: []string{"a"}, handle: handle, profile: profile})
	m = updated.(Model)

	updated, _ = m.Update(fallbackSignalMsg{gen: 0, signal: pyshim.FallbackSignal{}})
	m = updated.(Model)
	updated, cmd := m.Update(fallback.ConfirmedMsg{})
	m = updated.(Model)
	drainCmd(t, cmd)

	if runner.fallbackStartCount() != 1 {
		t.Fatalf("runner.fallbackStartCount() = %d, want 1", runner.fallbackStartCount())
	}
	if got := runner.lastFallbackProfile(); got.SettingsModule != "myproj.settings" || !reflect.DeepEqual(got.Interpreter, interp) {
		t.Fatalf("runner.lastFallbackProfile() = %+v, want the original run's profile %+v", got, profile)
	}
}
