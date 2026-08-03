package settings

import (
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func rune1(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }

func typeRunes(m Model, s string) Model {
	for _, r := range s {
		m, _ = m.Update(rune1(r))
	}
	return m
}

// TestEnumField_CyclesEngine proves space cycles the Engine enum through its
// options and flags a (non-discovery) change.
func TestEnumField_CyclesEngine(t *testing.T) {
	m := New(Values{})
	// cursor starts on fEngine.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	if m.Values().Engine != "django" {
		t.Fatalf("after one cycle, Engine = %q, want %q", m.Values().Engine, "django")
	}
	if !m.Changed() || m.DiscoveryChanged() {
		t.Errorf("Changed=%v DiscoveryChanged=%v, want changed but not a discovery change", m.Changed(), m.DiscoveryChanged())
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	if m.Values().Engine != "pytest" {
		t.Errorf("after two cycles, Engine = %q, want %q", m.Values().Engine, "pytest")
	}
}

// TestTextField_EditsSettingsModule proves entering a text field, typing, and
// confirming updates the value.
func TestTextField_EditsSettingsModule(t *testing.T) {
	m := New(Values{})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown}) // -> fSettingsModule
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.Editing() {
		t.Fatal("after enter on a text field, Editing() = false, want true")
	}
	m = typeRunes(m, "myapp.settings.test")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if m.Editing() {
		t.Error("after confirming, Editing() = true, want false")
	}
	if m.Values().SettingsModule != "myapp.settings.test" {
		t.Errorf("SettingsModule = %q, want %q", m.Values().SettingsModule, "myapp.settings.test")
	}
}

// TestListField_AddMarksDiscoveryChange proves adding a source root flags a
// DISCOVERY change (so the root re-runs discovery), not just a plain change.
func TestListField_AddMarksDiscoveryChange(t *testing.T) {
	m := New(Values{})
	// Navigate to Source roots (index fSourceRoots = 3).
	for i := 0; i < fSourceRoots; i++ {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // enter list editor
	m, _ = m.Update(rune1('a'))                     // add mode
	if !m.Editing() {
		t.Fatal("after 'a' in list editor, Editing() = false, want true")
	}
	m = typeRunes(m, "BackEnd/apps")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if !m.DiscoveryChanged() {
		t.Error("DiscoveryChanged() = false, want true after adding a source root")
	}
	if got, want := m.Values().SourceRoots, []string{"BackEnd/apps"}; !reflect.DeepEqual(got, want) {
		t.Errorf("SourceRoots = %v, want %v", got, want)
	}
}

// TestBoolField_TogglesDBInstall proves navigating to the guided-DB-install
// toggle and pressing space flips it (a non-discovery change).
func TestBoolField_TogglesDBInstall(t *testing.T) {
	m := New(Values{})
	for i := 0; i < fDBInstallEnabled; i++ {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	if !m.Values().DBInstallEnabled {
		t.Fatal("after space, DBInstallEnabled = false, want true")
	}
	if !m.Changed() || m.DiscoveryChanged() {
		t.Errorf("Changed=%v DiscoveryChanged=%v, want a non-discovery change", m.Changed(), m.DiscoveryChanged())
	}
}

// TestEnumField_CyclesDBEngine proves the DB install engine enum cycles
// through postgres/mysql.
func TestEnumField_CyclesDBEngine(t *testing.T) {
	m := New(Values{DBInstallEngine: "postgres"})
	for i := 0; i < fDBInstallEngine; i++ {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	if m.Values().DBInstallEngine != "mysql" {
		t.Errorf("after cycle, DBInstallEngine = %q, want %q", m.Values().DBInstallEngine, "mysql")
	}
}

// TestClearChanged proves the root can consume-and-reset both flags.
func TestClearChanged(t *testing.T) {
	m := New(Values{})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace}) // cycle engine -> changed
	if !m.Changed() {
		t.Fatal("precondition: Changed() = false")
	}
	m = m.ClearChanged()
	if m.Changed() || m.DiscoveryChanged() {
		t.Error("after ClearChanged(), flags still set")
	}
}
