// Package settings implements the in-app Settings panel: a multi-section
// editor for the flat runner.yaml configuration (engine, Django
// entrypoint/settings module, and the discovery source roots + test base
// classes). Edits are surfaced to the root ui.Model (via Changed/Values),
// which persists them to the auto-generated runner.local.yaml overlay and,
// for the discovery-affecting fields, re-runs discovery so they take effect
// immediately.
//
// This sub-model owns only UI state; it never touches the filesystem or the
// config/engine packages -- persistence and re-discovery are the root
// model's job (design: "UI depends on interfaces, not concretes"). The
// nested environment.profiles/providers config (Postgres, Docker Compose,
// tcp_wait, guided DB install) is a separate later phase; this panel covers
// the flat scalar/list config that the overlay merge already supports.
package settings

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/ui/theme"
)

// Values is the flat, editable configuration this panel exposes -- a plain
// data mirror of the runner.yaml subset it covers, passed to/from the root
// model's SettingsStore (which maps it to config.ProjectConfig).
type Values struct {
	Engine          string // "" (auto), "django", or "pytest"
	SettingsModule  string
	ManagePy        string
	SourceRoots     []string
	TestBaseClasses []string
	TestArgs        []string // extra `manage.py test` flags, e.g. ["--keepdb"]
	Parallel        string   // "" (off), "auto", or a positive integer (--parallel)
	Coverage        bool     // measure line coverage (wraps the run in `coverage run`)

	// Quick DB setup: the composition root turns these into a canonical
	// environment profile ("database") with a compose provider (brings the
	// DB up) and a tcp_wait provider (waits for it). Empty leaves the
	// environment config untouched.
	ComposeFile    string
	ComposeService string
	DBHost         string
	DBPort         string // kept as text; parsed to an int on persist

	DBInstallEnabled bool
	DBInstallEngine  string // "postgres" or "mysql"
}

type fieldKind int

const (
	kindEnum fieldKind = iota
	kindText
	kindList
	kindBool
)

// Field indices (display order).
const (
	fEngine = iota
	fSettingsModule
	fManagePy
	fSourceRoots
	fTestBaseClasses
	fTestArgs
	fParallel
	fCoverage
	fComposeFile
	fComposeService
	fDBHost
	fDBPort
	fDBInstallEnabled
	fDBInstallEngine
	fieldCount
)

var engineOptions = []string{"", "django", "pytest"}
var dbEngineOptions = []string{"postgres", "mysql"}

func fieldLabel(i int) string {
	switch i {
	case fEngine:
		return "Engine"
	case fSettingsModule:
		return "Django settings module"
	case fManagePy:
		return "Django entrypoint (manage.py)"
	case fSourceRoots:
		return "Discovery source roots"
	case fTestBaseClasses:
		return "Test base classes"
	case fTestArgs:
		return "Extra test flags (e.g. --keepdb)"
	case fParallel:
		return "Parallel workers (auto or N)"
	case fCoverage:
		return "Coverage (line coverage report)"
	case fComposeFile:
		return "Docker Compose file"
	case fComposeService:
		return "Compose service"
	case fDBHost:
		return "DB host (wait)"
	case fDBPort:
		return "DB port (wait)"
	case fDBInstallEnabled:
		return "Guided DB install"
	case fDBInstallEngine:
		return "DB install engine"
	default:
		return "?"
	}
}

func fieldKindOf(i int) fieldKind {
	switch i {
	case fEngine, fDBInstallEngine:
		return kindEnum
	case fSettingsModule, fManagePy, fParallel, fComposeFile, fComposeService, fDBHost, fDBPort:
		return kindText
	case fSourceRoots, fTestBaseClasses, fTestArgs:
		return kindList
	case fDBInstallEnabled, fCoverage:
		return kindBool
	default:
		return kindText
	}
}

// isDiscoveryField reports whether editing field i changes what discovery
// finds (so the root should re-run discovery live).
func isDiscoveryField(i int) bool { return i == fSourceRoots || i == fTestBaseClasses }

// Model is the Settings panel's Bubble Tea sub-model.
type Model struct {
	v      Values
	cursor int

	// text editing (kindText fields)
	editingText bool
	textInput   textinput.Model

	// list editing (kindList fields) -- a focused sub-editor over one
	// field's []string (add/remove).
	editingList bool
	listField   int
	listCursor  int
	listAdding  bool
	listInput   textinput.Model

	changed          bool
	discoveryChanged bool

	width, height int
}

// New returns a Settings panel seeded with v (the merged runner.yaml +
// overlay config).
func New(v Values) Model {
	ti := textinput.New()
	ti.CharLimit = 256

	li := textinput.New()
	li.CharLimit = 128
	li.Prompt = "add: "

	return Model{v: v, textInput: ti, listInput: li}
}

// SetSize records the panel's content window.
func (m Model) SetSize(width, height int) Model {
	m.width, m.height = width, height
	w := width - 8
	if w < 4 {
		w = 4
	}
	m.textInput.Width = w
	m.listInput.Width = w
	return m
}

// Values returns the current configuration.
func (m Model) Values() Values { return m.v }

// Editing reports whether a text/list input is focused (root routes all keys
// here while true, so values containing global keybinding letters are typed).
func (m Model) Editing() bool { return m.editingText || m.listAdding }

// Changed reports whether any value mutated since the last ClearChanged.
func (m Model) Changed() bool { return m.changed }

// DiscoveryChanged reports whether a discovery-affecting field (source roots
// / test base classes) mutated since the last ClearChanged -- the root's
// signal to re-run discovery, not just persist.
func (m Model) DiscoveryChanged() bool { return m.discoveryChanged }

// ClearChanged resets both change flags once the root has consumed them.
func (m Model) ClearChanged() Model {
	m.changed = false
	m.discoveryChanged = false
	return m
}

// Update satisfies the sub-model Update contract used by the root ui.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch {
	case m.editingText:
		return m.updateText(keyMsg)
	case m.editingList:
		return m.updateList(keyMsg)
	default:
		return m.updateFields(keyMsg)
	}
}

// updateFields handles navigation and per-kind activation over the field
// list.
func (m Model) updateFields(keyMsg tea.KeyMsg) (Model, tea.Cmd) {
	switch keyMsg.String() {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < fieldCount-1 {
			m.cursor++
		}
	case " ", "left", "right", "h", "l":
		switch fieldKindOf(m.cursor) {
		case kindEnum:
			m.cycleEnum(m.cursor, keyMsg.String() == "left" || keyMsg.String() == "h")
			m.markChanged(m.cursor)
		case kindBool:
			m.toggleBool(m.cursor)
			m.markChanged(m.cursor)
		}
	case "enter", "e":
		switch fieldKindOf(m.cursor) {
		case kindText:
			m.editingText = true
			m.textInput.SetValue(m.textValue(m.cursor))
			return m, m.textInput.Focus()
		case kindList:
			m.editingList = true
			m.listField = m.cursor
			m.listCursor = 0
		}
	}
	return m, nil
}

func (m Model) updateText(keyMsg tea.KeyMsg) (Model, tea.Cmd) {
	switch keyMsg.Type {
	case tea.KeyEnter:
		m.setTextValue(m.cursor, strings.TrimSpace(m.textInput.Value()))
		m.editingText = false
		m.textInput.Blur()
		m.markChanged(m.cursor)
		return m, nil
	case tea.KeyEsc:
		m.editingText = false
		m.textInput.Blur()
		return m, nil
	}
	var cmd tea.Cmd
	m.textInput, cmd = m.textInput.Update(keyMsg)
	return m, cmd
}

// updateList handles the focused list sub-editor (add/remove entries).
func (m Model) updateList(keyMsg tea.KeyMsg) (Model, tea.Cmd) {
	items := m.listItems(m.listField)

	if m.listAdding {
		switch keyMsg.Type {
		case tea.KeyEnter:
			name := strings.TrimSpace(m.listInput.Value())
			if m.isValidListEntry(items, name) {
				items = append(items, name)
				m.setListItems(m.listField, items)
				m.listCursor = len(items) - 1
				m.markChanged(m.listField)
			}
			m.listInput.SetValue("")
			m.listInput.Blur()
			m.listAdding = false
			return m, nil
		case tea.KeyEsc:
			m.listInput.SetValue("")
			m.listInput.Blur()
			m.listAdding = false
			return m, nil
		}
		var cmd tea.Cmd
		m.listInput, cmd = m.listInput.Update(keyMsg)
		return m, cmd
	}

	switch keyMsg.String() {
	case "up", "k":
		if m.listCursor > 0 {
			m.listCursor--
		}
	case "down", "j":
		if m.listCursor < len(items)-1 {
			m.listCursor++
		}
	case "a":
		m.listAdding = true
		return m, m.listInput.Focus()
	case "d", "delete", "backspace":
		if len(items) > 0 && m.listCursor >= 0 && m.listCursor < len(items) {
			items = append(items[:m.listCursor], items[m.listCursor+1:]...)
			m.setListItems(m.listField, items)
			if m.listCursor >= len(items) && m.listCursor > 0 {
				m.listCursor = len(items) - 1
			}
			m.markChanged(m.listField)
		}
	case "esc":
		m.editingList = false
	}
	return m, nil
}

func (m *Model) markChanged(field int) {
	m.changed = true
	if isDiscoveryField(field) {
		m.discoveryChanged = true
	}
}

// boolValue returns the current value of a kindBool field.
func (m Model) boolValue(field int) bool {
	switch field {
	case fCoverage:
		return m.v.Coverage
	default: // fDBInstallEnabled
		return m.v.DBInstallEnabled
	}
}

// toggleBool flips a kindBool field.
func (m *Model) toggleBool(field int) {
	switch field {
	case fCoverage:
		m.v.Coverage = !m.v.Coverage
	default: // fDBInstallEnabled
		m.v.DBInstallEnabled = !m.v.DBInstallEnabled
	}
}

func (m *Model) cycleEnum(field int, backward bool) {
	opts := engineOptions
	if field == fDBInstallEngine {
		opts = dbEngineOptions
	}
	cur := m.textValue(field)
	idx := 0
	for i, o := range opts {
		if o == cur {
			idx = i
			break
		}
	}
	if backward {
		idx = (idx - 1 + len(opts)) % len(opts)
	} else {
		idx = (idx + 1) % len(opts)
	}
	m.setTextValue(field, opts[idx])
}

// textValue returns the current value of a text/enum field as a string.
func (m Model) textValue(field int) string {
	switch field {
	case fEngine:
		return m.v.Engine
	case fSettingsModule:
		return m.v.SettingsModule
	case fManagePy:
		return m.v.ManagePy
	case fParallel:
		return m.v.Parallel
	case fComposeFile:
		return m.v.ComposeFile
	case fComposeService:
		return m.v.ComposeService
	case fDBHost:
		return m.v.DBHost
	case fDBPort:
		return m.v.DBPort
	case fDBInstallEngine:
		if m.v.DBInstallEngine == "" {
			return "postgres"
		}
		return m.v.DBInstallEngine
	default:
		return ""
	}
}

func (m *Model) setTextValue(field int, val string) {
	switch field {
	case fEngine:
		m.v.Engine = val
	case fSettingsModule:
		m.v.SettingsModule = val
	case fManagePy:
		m.v.ManagePy = val
	case fParallel:
		m.v.Parallel = val
	case fComposeFile:
		m.v.ComposeFile = val
	case fComposeService:
		m.v.ComposeService = val
	case fDBHost:
		m.v.DBHost = val
	case fDBPort:
		m.v.DBPort = val
	case fDBInstallEngine:
		m.v.DBInstallEngine = val
	}
}

func (m Model) listItems(field int) []string {
	switch field {
	case fSourceRoots:
		return append([]string(nil), m.v.SourceRoots...)
	case fTestArgs:
		return append([]string(nil), m.v.TestArgs...)
	default:
		return append([]string(nil), m.v.TestBaseClasses...)
	}
}

func (m *Model) setListItems(field int, items []string) {
	switch field {
	case fSourceRoots:
		m.v.SourceRoots = items
	case fTestArgs:
		m.v.TestArgs = items
	default:
		m.v.TestBaseClasses = items
	}
}

func (m Model) isValidListEntry(items []string, name string) bool {
	if name == "" || strings.ContainsAny(name, " \t\n\r") {
		return false
	}
	for _, e := range items {
		if e == name {
			return false
		}
	}
	return true
}

// View renders the Settings panel: the field list, or the focused list
// sub-editor.
func (m Model) View() string {
	if m.editingList {
		return m.listView()
	}

	var b strings.Builder
	b.WriteString(theme.Text("Settings"))
	b.WriteString(theme.Muted("  (saved automatically to runner.local.yaml)"))
	b.WriteString("\n\n")

	for i := 0; i < fieldCount; i++ {
		if i == m.cursor {
			b.WriteString(theme.Cursor("> "))
		} else {
			b.WriteString("  ")
		}
		b.WriteString(fieldLabel(i))
		b.WriteString(theme.Muted(": "))
		if m.editingText && i == m.cursor {
			b.WriteString(m.textInput.View())
		} else {
			b.WriteString(m.fieldDisplay(i))
		}
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(theme.Muted(m.hint()))
	b.WriteString("\n")
	return b.String()
}

func (m Model) fieldDisplay(i int) string {
	switch fieldKindOf(i) {
	case kindBool:
		if m.boolValue(i) {
			return theme.Pass("on")
		}
		return theme.Muted("off")
	case kindEnum:
		v := m.textValue(i)
		if i == fEngine && v == "" {
			return "auto"
		}
		return v
	case kindList:
		items := m.listItems(i)
		if len(items) == 0 {
			return theme.Muted("(none)")
		}
		return strings.Join(items, ", ")
	default: // text
		v := m.textValue(i)
		if v == "" {
			return theme.Muted("(default)")
		}
		return v
	}
}

func (m Model) hint() string {
	switch fieldKindOf(m.cursor) {
	case kindEnum:
		return "space/←/→ cycle · ↑/↓ move"
	case kindBool:
		return "space toggle · ↑/↓ move"
	case kindList:
		return "enter edit list · ↑/↓ move"
	default:
		return "enter edit · ↑/↓ move"
	}
}

func (m Model) listView() string {
	items := m.listItems(m.listField)
	var b strings.Builder
	b.WriteString(theme.Text(fieldLabel(m.listField)))
	b.WriteString("\n\n")
	if len(items) == 0 {
		b.WriteString(theme.Muted("  (none)"))
		b.WriteString("\n")
	}
	for i, it := range items {
		if i == m.listCursor && !m.listAdding {
			b.WriteString(theme.Cursor("> "))
		} else {
			b.WriteString("  ")
		}
		b.WriteString(it)
		b.WriteString("\n")
	}
	b.WriteString("\n")
	if m.listAdding {
		b.WriteString(m.listInput.View())
		b.WriteString("\n")
		b.WriteString(theme.Muted("enter add · esc cancel"))
	} else {
		b.WriteString(theme.Muted("a add · d remove · esc back"))
	}
	b.WriteString("\n")
	return b.String()
}
