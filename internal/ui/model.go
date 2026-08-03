// Package ui implements the root Bubble Tea model for the django-test-tui
// runner. It composes the discovery, run, verbose, and history screens
// behind a single Elm-architecture Model/Update/View.
package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/persistence"
	"github.com/gianluca-v/django-test-tui/internal/ui/coverage"
	"github.com/gianluca-v/django-test-tui/internal/ui/enginepicker"
	"github.com/gianluca-v/django-test-tui/internal/ui/fallback"
	"github.com/gianluca-v/django-test-tui/internal/ui/history"
	"github.com/gianluca-v/django-test-tui/internal/ui/installconfirm"
	"github.com/gianluca-v/django-test-tui/internal/ui/picker"
	"github.com/gianluca-v/django-test-tui/internal/ui/profilepicker"
	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
	"github.com/gianluca-v/django-test-tui/internal/ui/settings"
	"github.com/gianluca-v/django-test-tui/internal/ui/theme"
	"github.com/gianluca-v/django-test-tui/internal/ui/tree"
	"github.com/gianluca-v/django-test-tui/internal/ui/verbose"
)

// Screen identifies which top-level screen is currently active. The root
// Model routes tea.Msg to the active screen's sub-model only -- per the
// design's screen/navigation architecture, other screens' state is
// retained untouched while inactive.
type Screen int

const (
	ScreenDiscovery Screen = iota
	// ScreenEnvironment is the environment picker (spec:
	// environment-manager, thin slice -- see internal/ui/picker): it sits
	// right after Discovery in the tab cycle, since picking an
	// interpreter/settings-module profile is naturally a pre-run step.
	ScreenEnvironment
	ScreenRun
	ScreenVerbose
	// ScreenHistory lists persisted past runs (see internal/persistence
	// and internal/ui/history) -- it IS part of the regular tab cycle,
	// the same way ScreenVerbose is, since it is a browsable screen the
	// user navigates to directly rather than a modal opened from another
	// screen.
	ScreenHistory
	// ScreenFallback is reached only via a fallbackSignalMsg (one of the
	// three fallback triggers firing, see internal/ui/fallback) -- it is
	// deliberately NOT part of the tab-cycle order below or the tab bar,
	// the same way a modal confirmation would not be a regular navigable
	// screen.
	ScreenFallback
	// ScreenEnginePicker is reached only via WithEngineChoices (a genuine
	// manage.py+pytest-config coexistence, see internal/ui/enginepicker
	// and spec: engine-selection) -- like ScreenFallback, it is a blocking
	// modal shown BEFORE Discovery ever runs, deliberately NOT part of the
	// tab-cycle order below or the tab bar.
	ScreenEnginePicker
	// ScreenProfilePicker is reached only via WithEnvironmentProfiles (2+
	// named runner.yaml environment profiles configured, spec:
	// profile-picker-ui, "Multiple profiles prompt selection") -- like
	// ScreenEnginePicker, it is a blocking modal shown BEFORE Discovery
	// ever runs, deliberately NOT part of the tab-cycle order below or the
	// tab bar. If a genuine engine coexistence is ALSO pending, the engine
	// picker resolves first (see WithEnvironmentProfiles's screen guard);
	// only once both pickers (whichever apply) have resolved does
	// Discovery run.
	ScreenProfilePicker
	// ScreenDBInstallConfirm is reached only via a non-empty
	// WithDBInstallPrompt command (the composition root detected the
	// profile's DB absent AND environment.install.enabled, spec:
	// guided-db-install/Guided Install Prompt) -- like ScreenEnginePicker
	// and ScreenProfilePicker, it is a blocking modal shown BEFORE
	// Discovery ever runs, deliberately NOT part of the tab-cycle order
	// below or the tab bar. It resolves LAST among the three modals (after
	// any pending engine and/or profile pick, see WithDBInstallPrompt's
	// screen-priority guard) -- only once every pending pick has landed
	// does Discovery run.
	ScreenDBInstallConfirm
	// ScreenSettings is the in-app Settings panel (see internal/ui/settings):
	// a normal, tab-navigable screen (like Verbose/History) where the user
	// edits discovery.test_base_classes live. Added at the end of the const
	// block so the existing screens' iota values are unchanged.
	ScreenSettings
	// ScreenCoverage shows the line-coverage report of the last coverage-enabled
	// run (see internal/ui/coverage) -- a normal, tab-navigable screen. Added
	// at the end of the const block so the existing screens' iota values are
	// unchanged.
	ScreenCoverage
)

// next cycles forward: discovery -> environment -> run -> verbose ->
// history -> discovery.
func (s Screen) next() Screen {
	switch s {
	case ScreenDiscovery:
		return ScreenEnvironment
	case ScreenEnvironment:
		return ScreenRun
	case ScreenRun:
		return ScreenVerbose
	case ScreenVerbose:
		return ScreenHistory
	case ScreenHistory:
		return ScreenSettings
	case ScreenSettings:
		return ScreenCoverage
	default:
		return ScreenDiscovery
	}
}

// prev cycles backward: discovery -> history -> verbose -> run ->
// environment -> discovery.
func (s Screen) prev() Screen {
	switch s {
	case ScreenDiscovery:
		return ScreenCoverage
	case ScreenCoverage:
		return ScreenSettings
	case ScreenSettings:
		return ScreenHistory
	case ScreenHistory:
		return ScreenVerbose
	case ScreenVerbose:
		return ScreenRun
	case ScreenRun:
		return ScreenEnvironment
	default:
		return ScreenDiscovery
	}
}

func (s Screen) label() string {
	switch s {
	case ScreenDiscovery:
		return "Discovery"
	case ScreenEnvironment:
		return "Environment"
	case ScreenRun:
		return "Run"
	case ScreenVerbose:
		return "Verbose"
	case ScreenHistory:
		return "History"
	case ScreenFallback:
		return "Fallback"
	case ScreenEnginePicker:
		return "Engine"
	case ScreenProfilePicker:
		return "Profile"
	case ScreenDBInstallConfirm:
		return "DB Install"
	case ScreenSettings:
		return "Settings"
	case ScreenCoverage:
		return "Coverage"
	default:
		return "?"
	}
}

// discoveryState tracks the lifecycle of the initial discovery.Cmd: it
// starts Loading, and settles into Ready (tree populated) or Error (an
// actionable message is shown instead of a crash -- spec: test-discovery,
// "No project found").
type discoveryState int

const (
	discoveryLoading discoveryState = iota
	discoveryReady
	discoveryError
)

// chromeLines is the number of non-body lines the fullscreen root View
// renders around the active screen's body: the tab bar (1), the status bar
// (1), the surrounding panel's top+bottom rounded border (2), and the panel
// title row (1). It is subtracted from the terminal height when sizing the
// active sub-model's visible window, so a component's own window truly
// matches the content area that fits inside the bordered frame.
const chromeLines = 5

// Model is the root Bubble Tea model. It composes the discovery screen's
// tree component and the run screen's live-results sub-model; verbose is a
// placeholder until a later phase wires captured output.
type Model struct {
	screen Screen
	keys   KeyMap
	help   help.Model

	discoverer     Discoverer
	discoveryState discoveryState
	discoveryErr   error

	tree tree.Model

	// runner starts new test runs; runHandle/runGen/runScreen/runStartErr
	// track the currently (or most recently) active run. runGen guards
	// against stale events from a superseded/cancelled run reaching the
	// current runScreen (see runscreen.EventBatchMsg.Gen). runNote surfaces
	// a one-off status message on the run screen (the rerun-failed
	// "nothing to rerun" edge case, and a run-history save failure).
	// runSelection is the selection the current run was started with --
	// captured so a confirmed fallback re-run (see fallbackScreen below)
	// can re-issue the exact same selection through
	// TestRunner.StartFallback, and so a completed run can be persisted
	// with the selection it ran (see buildRunRecord). runProfile is the
	// same capture for the environment.Profile the run started with (see
	// envProfile below) -- a fallback re-run must replay the exact
	// environment the original run used, even if the user has since
	// changed the picker's selection. runStartedAt is stamped from clock()
	// when the run starts, used to compute the persisted run's
	// duration_ms once it completes.
	runner       TestRunner
	runHandle    RunHandle
	runGen       int
	runScreen    runscreen.Model
	runStartErr  error
	runNote      string
	runSelection []string
	runProfile   environment.Profile
	runStartedAt time.Time

	// runStderr is the captured stderr tail of a run that ended INCOMPLETE
	// (the process died before run_end) -- surfaced in the run view so the
	// user sees the real traceback, not just the bare "incomplete" message.
	// Cleared when a new run starts.
	runStderr string

	// envResolver detects available interpreters/settings-module
	// candidates and is the environment picker screen's data source (see
	// internal/environment and internal/ui/picker). A nil envResolver
	// (the default, until WithEnvironment is called) makes environment
	// detection a no-op -- internal/ui depends only on the
	// environment.Resolver interface, never a concrete implementation
	// (design: "UI depends on interfaces, not concretes"). envProfile is
	// the currently confirmed profile (zero value = no explicit
	// selection, callers fall back to auto-detection), applied to every
	// freshly dispatched run (see startRunFromSelection/rerunFailed).
	// pickerScreen renders whatever has been detected/confirmed so far.
	envResolver  environment.Resolver
	envProfile   environment.Profile
	pickerScreen picker.Model

	// store persists completed primary runs and is the history screen's
	// data source (see internal/persistence and internal/ui/history). A
	// nil store (the default, until WithStore is called) makes history
	// loading/saving a no-op -- internal/ui depends only on the
	// persistence.Store interface, never a concrete implementation (design:
	// "UI depends on interfaces, not concretes"). historyScreen renders
	// whatever has been loaded into it.
	store         persistence.Store
	historyScreen history.Model

	// clock returns the current time -- used only to stamp a persisted
	// run's started_at/duration. Defaults to time.Now in NewModel;
	// deterministic tests override it via the unexported withClock.
	clock func() time.Time

	// verboseScreen shows the currently-open test's full captured detail
	// (see internal/ui/verbose); its zero value is the idle "no test
	// selected" state.
	verboseScreen verbose.Model

	// fallbackScreen is the fallback confirmation prompt/running/summary
	// sub-model (see internal/ui/fallback), activated by a fallbackSignalMsg
	// once one of the three fallback triggers fires. Its zero value is
	// inactive. fallbackHandle is the live FallbackHandle for a confirmed
	// fallback re-run currently in fallback.PhaseRunning -- nil whenever no
	// fallback run is in flight (before confirm, and again once
	// fallbackResultMsg lands). Retained specifically so quitting while
	// PhaseRunning can dispatch Cancel() on it instead of orphaning the
	// spawned process (see cancelFallbackCmd; closes the gap flagged by
	// sdd-verify, obs #76 WARNING).
	fallbackScreen fallback.Model
	fallbackHandle FallbackHandle

	// enginePickerScreen is the engine picker screen's sub-model (see
	// internal/ui/enginepicker), active only when a genuine manage.py+
	// pytest-config coexistence was detected (spec: engine-selection,
	// "Coexistence prompt"). engineSelector receives the user's confirmed
	// choice and applies it to the composition root's engine selection
	// (see EngineSelector) -- a nil engineSelector (the default, until
	// WithEngineChoices is called) means no coexistence was detected, so
	// discovery runs immediately in Init, exactly as every pre-PR4
	// single-engine project always has.
	enginePickerScreen enginepicker.Model
	engineSelector     EngineSelector

	// envProfilePickerScreen is the environment-profile picker screen's
	// sub-model (see internal/ui/profilepicker), active only when 2+ named
	// runner.yaml environment profiles are configured (spec:
	// profile-picker-ui, "Multiple profiles prompt selection"). envProfiles
	// is the full list it was seeded with (kept for View's picker-active
	// check); envProfileSelector receives the user's confirmed choice and
	// applies it to the composition root's environment-profile selection
	// (see EnvironmentProfileSelector) -- a nil envProfileSelector (the
	// default, until WithEnvironmentProfiles is called with 2+ profiles)
	// means 0 or 1 profile is configured, so discovery runs immediately in
	// Init, exactly as every pre-PR5 project. showProfilePicker tracks
	// whether the picker still needs to resolve -- distinct from
	// m.screen==ScreenProfilePicker, since a pending genuine engine
	// coexistence takes screen priority (see WithEnvironmentProfiles) and
	// this flag is what routes back to the profile picker once the engine
	// pick lands.
	envProfiles            []environment.Profile
	envProfilePickerScreen profilepicker.Model
	envProfileSelector     EnvironmentProfileSelector
	showProfilePicker      bool

	// dbInstallScreen is the guided-DB-install confirm screen's sub-model
	// (see internal/ui/installconfirm), active only when the composition
	// root's detection found the profile's declared DB absent AND
	// environment.install.enabled is set (spec: guided-db-install/Guided
	// Install Prompt) -- see WithDBInstallPrompt. showDBInstallPrompt
	// tracks whether it still needs to resolve, mirroring
	// showProfilePicker's own role: a pending engine and/or profile pick
	// takes screen priority over this one (see WithDBInstallPrompt), and
	// this flag is what routes back to it once those land.
	dbInstallScreen     installconfirm.Model
	showDBInstallPrompt bool

	// settingsScreen is the in-app Settings panel (see internal/ui/settings
	// and ScreenSettings). settingsStore persists its edits to the
	// runner.local.yaml overlay and applies them to the engine's discovery
	// base classes -- a nil settingsStore (the default, until WithSettings)
	// leaves the panel read-only. settingsErr surfaces the last overlay-save
	// failure in the panel (never a crash -- saving is best-effort).
	settingsScreen settings.Model
	settingsStore  SettingsStore
	settingsErr    error

	// copyNote is a transient status-bar confirmation shown right after a
	// copy-to-clipboard (the Copy key). It is cleared on the next keypress.
	copyNote string

	// coverageScreen renders the line-coverage report of the last
	// coverage-enabled run (see internal/ui/coverage and ScreenCoverage). It
	// stays empty ("no coverage yet") until a coverageReadyMsg arrives, which
	// only happens when the run handle implements CoverageReporter (i.e.
	// coverage was enabled for that run).
	coverageScreen coverage.Model

	// parallelActive mirrors whether django.parallel is configured (set via
	// WithParallel at construction). It seeds each run screen's parallel-mode
	// degradation notice (see runscreen.WithParallelNotice) -- like test_args,
	// the configured value takes effect on the next launch, so a single
	// construction-time flag is the right granularity.
	parallelActive bool

	width, height int
}

// WithParallel records whether Django parallel execution (django.parallel) is
// configured, so each run screen shows the parallel-mode degradation notice.
// Defaults to false (serial); a no-op seam for every caller that never sets it.
func (m Model) WithParallel(active bool) Model {
	m.parallelActive = active
	return m
}

// NewModel constructs the root Model in its initial state. d is used by
// Init to kick off the initial discovery run; a nil d simply skips
// discovery (Init returns nil), which is only expected in tests that don't
// exercise the discovery flow. r starts new test runs when the user
// triggers "run selected"; a nil r makes that keybinding a no-op.
func NewModel(d Discoverer, r TestRunner) Model {
	return Model{
		screen:         ScreenDiscovery,
		keys:           DefaultKeyMap(),
		help:           help.New(),
		discoverer:     d,
		discoveryState: discoveryLoading,
		// A zero-value discovery.Tree gives the Model a valid (if empty)
		// tree.Model before the first discoverCmd result arrives.
		tree:   tree.New(discovery.Tree{}, defaultTreeHeight),
		runner: r,
		// Seeded as "loaded, empty" rather than history.New()'s own
		// perpetual "loading..." default: until WithStore is called (or
		// while Init()'s loadHistoryCmd is still in flight), there is
		// nothing to load, so the empty-history state is the accurate
		// one to show -- matches the tree's own "valid empty state before
		// the first real data arrives" convention above. Once a store is
		// wired and Init() resolves, historyLoadedMsg overwrites this
		// with the real list (or a real load error).
		historyScreen: history.New().SetRuns(nil, nil),
		// Seeded as "loaded, zero interpreters" rather than picker.New()'s
		// own perpetual "detecting..." default -- mirrors historyScreen's
		// own seeding above (see PR2's precedent: a Model with no resolver
		// wired, or before Init()'s detectEnvironmentCmd resolves, would
		// otherwise show "detecting environment..." forever). Once a
		// resolver IS wired and Init() resolves, the real envDetectedMsg
		// overwrites this seed.
		pickerScreen: picker.New().SetDetected(nil, nil, nil),
		// Seeded via enginepicker.New(nil) (a real, safely-resizable
		// list.Model) rather than the Go zero value -- mirrors
		// pickerScreen/historyScreen's own seeding above. WithEngineChoices
		// overwrites this with the real choices when a coexistence is
		// detected; otherwise a tea.WindowSizeMsg's SetSize call against
		// this seed must never panic even though the picker is never shown.
		enginePickerScreen: enginepicker.New(nil),
		// Seeded via profilepicker.New(nil), mirroring
		// enginePickerScreen's own seeding above -- WithEnvironmentProfiles
		// overwrites this with the real profiles when 2+ are configured;
		// otherwise a tea.WindowSizeMsg's SetSize call against this seed
		// must never panic even though the picker is never shown.
		envProfilePickerScreen: profilepicker.New(nil),
		// Seeded empty; WithSettings overwrites it with the real config when
		// a SettingsStore is wired. A size-msg SetSize against this seed must
		// never panic even though the panel may never be shown.
		settingsScreen: settings.New(settings.Values{}),
		coverageScreen: coverage.New(),
		clock:          time.Now,
	}
}

const defaultTreeHeight = 20

// WithStore returns m with store wired in as the run-history persistence
// backend: completed primary runs are saved through it, and the history
// screen loads its data from it. A nil store (the default) makes both a
// no-op -- e.g. cmd/runner degrading gracefully when the SQLite file
// could not be opened, or a test that doesn't exercise run-history at
// all. cmd/runner wires the real *persistence.SQLiteStore; tests use a
// fake persistence.Store.
func (m Model) WithStore(store persistence.Store) Model {
	m.store = store
	return m
}

// WithEnvironment returns m with resolver wired in as the environment
// picker's interpreter/settings-module detection backend. A nil resolver
// (the default) makes environment detection a no-op -- e.g. a test that
// doesn't exercise the environment picker at all. cmd/runner wires the
// real environment.DefaultResolver-backed adapter; tests use a fake.
func (m Model) WithEnvironment(resolver environment.Resolver) Model {
	m.envResolver = resolver
	return m
}

// WithEngineChoices returns m configured to show the engine-picker screen
// before discovery ever runs (spec: engine-selection, "Coexistence
// prompt") -- an empty choices leaves m unchanged (the default: discovery
// runs immediately in Init, no picker, matching every pre-PR4 single-
// engine project exactly). selector receives the user's confirmed pick.
// cmd/runner calls this only when engine.Detect reports a genuine
// manage.py+pytest-config coexistence with no runner.yaml project.engine
// override.
func (m Model) WithEngineChoices(choices []string, selector EngineSelector) Model {
	if len(choices) == 0 {
		return m
	}
	m.enginePickerScreen = enginepicker.New(choices)
	m.engineSelector = selector
	m.screen = ScreenEnginePicker
	return m
}

// WithEnvironmentProfiles returns m configured to show the profile-picker
// screen before discovery ever runs (spec: profile-picker-ui, "Multiple
// profiles prompt selection") -- fewer than 2 profiles leaves m unchanged
// (the default: discovery runs immediately in Init, no picker, matching
// spec: "Single/no-profile fast path"). selector receives the user's
// confirmed pick. cmd/runner calls this with every named runner.yaml
// environment.profiles entry (see environment.LoadProfiles).
//
// If a genuine engine coexistence is ALSO pending (m.screen is already
// ScreenEnginePicker, see WithEngineChoices), the engine picker keeps
// screen priority -- showProfilePicker is still recorded, so the
// engineSelectedMsg handler routes to the profile picker once the engine
// pick lands, instead of running discovery immediately.
func (m Model) WithEnvironmentProfiles(profiles []environment.Profile, selector EnvironmentProfileSelector) Model {
	if len(profiles) < 2 {
		return m
	}
	m.envProfiles = profiles
	m.envProfilePickerScreen = profilepicker.New(profiles)
	m.envProfileSelector = selector
	m.showProfilePicker = true
	if m.screen != ScreenEnginePicker {
		m.screen = ScreenProfilePicker
	}
	return m
}

// WithDBInstallPrompt returns m configured to show the guided-DB-install
// confirm screen before discovery ever runs (spec: guided-db-install/
// Guided Install Prompt) -- an empty command leaves m unchanged (the
// default: discovery runs immediately in Init, no prompt, matching spec:
// "Flag off -- no prompt" and "DB present -- no prompt"). cmd/runner
// computes command by combining environment.install.enabled, the resolved
// profile's tcp_wait target, and internal/dbinstall.Detect/Command --
// internal/ui never imports internal/dbinstall itself, it only ever
// receives the already-resolved display string (a plain value, not a
// selector interface, since resolving this screen mutates no
// composition-root state).
//
// If a genuine engine coexistence or a 2+ profile pick is ALSO pending
// (m.screen is already ScreenEnginePicker or ScreenProfilePicker), that
// screen keeps priority -- showDBInstallPrompt is still recorded, so the
// engineSelectedMsg/profileSelectedMsg handlers route to this screen once
// their own pick lands, instead of running discovery immediately.
func (m Model) WithDBInstallPrompt(command string) Model {
	if command == "" {
		return m
	}
	m.dbInstallScreen = installconfirm.New(command)
	m.showDBInstallPrompt = true
	if m.screen != ScreenEnginePicker && m.screen != ScreenProfilePicker {
		m.screen = ScreenDBInstallConfirm
	}
	return m
}

// withClock is test-only (unexported): overrides the wall clock used to
// stamp a persisted run's started_at/duration, so tests can inject a
// fixed/stepped fake instead of depending on real time.Now.
func (m Model) withClock(c func() time.Time) Model {
	m.clock = c
	return m
}

// now returns the current time via clock, defaulting to time.Now if clock
// was never set (defensive -- NewModel always sets it, but this guards
// against a bare Model{} constructed outside NewModel).
func (m Model) now() time.Time {
	if m.clock != nil {
		return m.clock()
	}
	return time.Now()
}

// Init satisfies tea.Model: it kicks off the initial discovery run and
// (if a store is wired) the initial history load, both as tea.Cmds --
// never inline, since discovery does real filesystem/subprocess work and
// history loading does real SQLite I/O.
func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	// The engine-picker screen (WithEngineChoices), the profile-picker
	// screen (WithEnvironmentProfiles), and the DB-install confirm screen
	// (WithDBInstallPrompt) must all resolve before Discovery ever runs --
	// see spec: engine-selection, "Coexistence prompt"; profile-picker-ui,
	// "Multiple profiles prompt selection"; guided-db-install/Guided
	// Install Prompt. discoverCmd fires once every pending pick has
	// landed, via the engineSelectedMsg/profileSelectedMsg handlers and
	// the ScreenDBInstallConfirm routing below in Update.
	if m.discoverer != nil && m.screen != ScreenEnginePicker && m.screen != ScreenProfilePicker && m.screen != ScreenDBInstallConfirm {
		cmds = append(cmds, discoverCmd(m.discoverer))
	}
	if m.store != nil {
		cmds = append(cmds, loadHistoryCmd(m.store))
	}
	if m.envResolver != nil {
		cmds = append(cmds, detectEnvironmentCmd(m.envResolver))
	}
	return tea.Batch(cmds...)
}

// Update satisfies tea.Model. Global quit/help/screen-cycling keys are
// handled here, before any routing to sub-models, per the bubbletea-tui
// skill's root-Model contract.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.help.Width = msg.Width
		bodyH := treeViewHeight(msg.Height)
		_, rightW := splitWidths(msg.Width)
		fullW := contentWidth(msg.Width)
		// The tree is the permanent left panel; the run/verbose/history/
		// environment screens render in the right panel (sized to rightW).
		// The blocking modals (engine/profile pickers) render full-width.
		m.tree = m.tree.SetHeight(bodyH)
		m.verboseScreen = m.verboseScreen.SetSize(rightW, bodyH)
		m.historyScreen = m.historyScreen.SetSize(rightW, bodyH)
		m.pickerScreen = m.pickerScreen.SetSize(rightW, bodyH)
		m.runScreen = m.runScreen.SetSize(rightW, bodyH)
		m.settingsScreen = m.settingsScreen.SetSize(rightW, bodyH)
		m.coverageScreen = m.coverageScreen.SetSize(rightW, bodyH)
		m.enginePickerScreen = m.enginePickerScreen.SetSize(fullW, bodyH)
		m.envProfilePickerScreen = m.envProfilePickerScreen.SetSize(fullW, bodyH)
		return m, nil

	case treeDiscoveredMsg:
		if msg.err != nil {
			m.discoveryState = discoveryError
			m.discoveryErr = msg.err
			return m, nil
		}
		m.discoveryState = discoveryReady
		m.tree = tree.New(msg.tree, treeViewHeight(m.height))
		return m, nil

	case runStartedMsg:
		if msg.gen != m.runGen {
			// A newer/older run request raced this one; only the request
			// matching the current generation is authoritative.
			return m, nil
		}
		if msg.err != nil {
			m.runStartErr = msg.err
			m.screen = ScreenRun
			return m, nil
		}
		m.runStartErr = nil
		m.runHandle = msg.handle
		m.runSelection = msg.selection
		m.runProfile = msg.profile
		m.runStartedAt = m.now()
		seed := msg.seed
		if seed == nil {
			// No explicit seed -> default to the selection (the common case,
			// and what every direct runStartedMsg constructor relies on).
			seed = msg.selection
		}
		m.runScreen = runscreen.New(seed, msg.gen, msg.handle.Events()).WithParallelNotice(m.parallelActive)
		m.screen = ScreenRun
		cmds := []tea.Cmd{
			runscreen.WaitForEvents(msg.handle.Events(), msg.gen),
			m.runScreen.SpinnerTick(),
			waitForFallback(msg.handle, msg.gen),
		}
		// If this run measures coverage, start waiting for its post-run report
		// (delivered once the process exits and `coverage json` is parsed). A
		// handle that is not a CoverageReporter (every non-coverage run, every
		// fake) simply contributes no such command.
		if cr, ok := msg.handle.(CoverageReporter); ok {
			cmds = append(cmds, waitForCoverage(cr, msg.gen))
		}
		return m, tea.Batch(cmds...)

	// runscreen.EventBatchMsg and spinner.TickMsg are routed to the run
	// screen unconditionally -- unlike tree key events, which are
	// screen-scoped, run-event delivery must keep updating run state even
	// while the user has navigated to a different screen (see design:
	// "Run-event routing when the Run screen is NOT active"), so the user
	// can switch away and back without losing progress.
	case runscreen.EventBatchMsg:
		wasRunning := m.runScreen.State() == runscreen.StateRunning
		var cmd tea.Cmd
		m.runScreen, cmd = m.runScreen.Update(msg)

		// A run whose handle implements SetupReporter (PR5's profile
		// picker -- environment providers were configured for this
		// profile) surfaces a non-nil SetupError as a run-screen note the
		// instant the run reaches a terminal state (design: "the run
		// screen does if sr,ok:=handle.(SetupReporter); ok &&
		// sr.SetupError()!=nil {...label...}"). Every existing fake/plain
		// RunHandle (the overwhelming majority) simply fails this type
		// assertion, so nothing changes for them.
		// StateCancelled is excluded on purpose: cancelling mid-setup is
		// exactly what makes `docker compose up` exit non-zero, so the
		// pipeline records a SetupError the USER caused deliberately.
		// Reporting it turns a clean cancel into what looks like a Docker
		// crash. Only an uninvited setup failure is worth a note.
		if wasRunning && m.runScreen.State().IsTerminal() && m.runScreen.State() != runscreen.StateCancelled {
			if sr, ok := m.runHandle.(SetupReporter); ok {
				if setupErr := sr.SetupError(); setupErr != nil {
					m.runNote = fmt.Sprintf("setup failed: %v", setupErr)
				}
			}
		}

		// An INCOMPLETE run means the process exited before emitting run_end
		// (a Django boot/collection/DB error or a crash). The bare state
		// message is useless on its own, so surface the captured stderr tail
		// -- the actual traceback -- if the handle exposes it (see
		// StderrSnapshotter; the plain runner.Spawn handle does).
		if wasRunning && m.runScreen.State() == runscreen.StateIncomplete {
			if ss, ok := m.runHandle.(StderrSnapshotter); ok {
				m.runStderr = strings.TrimSpace(string(ss.StderrSnapshot()))
			}
		}

		// Persist exactly once, on the Running -> terminal transition, for
		// EVERY terminal state -- completed, cancelled, or incomplete (user
		// request: run history must keep all executed tests and their
		// results, not only fully-completed runs). buildRunRecord records
		// each per-test row's own outcome, and EffectiveCounts derives the
		// summary from those rows when run_end never arrived (see
		// runscreen.Model.EffectiveCounts).
		if wasRunning && m.runScreen.State().IsTerminal() && m.store != nil {
			rec := buildRunRecord(m.runSelection, m.runProfile, m.runStartedAt, m.now().Sub(m.runStartedAt).Milliseconds(), m.runScreen)
			cmd = tea.Batch(cmd, saveRunCmd(m.store, rec))
		}
		return m, cmd

	// runSavedMsg reports whether the just-completed run was persisted.
	// A failure is surfaced as a run-screen note (never a crash --
	// history is additive to the live result the user already saw); a
	// success refreshes the history list so a freshly completed run
	// appears there without requiring a restart.
	case runSavedMsg:
		if msg.err != nil {
			m.runNote = fmt.Sprintf("could not save run history: %v", msg.err)
			return m, nil
		}
		if m.store != nil {
			return m, loadHistoryCmd(m.store)
		}
		return m, nil

	case historyLoadedMsg:
		m.historyScreen = m.historyScreen.SetRuns(msg.runs, msg.err)
		return m, nil

	case historyDetailLoadedMsg:
		m.historyScreen = m.historyScreen.SetDetail(msg.detail, msg.ok, msg.err)
		return m, nil

	case envDetectedMsg:
		m.pickerScreen = m.pickerScreen.SetDetected(msg.interpreters, msg.settingsCandidates, msg.err)
		return m, nil

	// settingsSavedMsg reports whether the runner.local.yaml overlay was
	// written. A failure is surfaced as a non-blocking note in the Settings
	// panel (never a crash -- the edit is already applied in-memory and
	// discovery has re-run regardless).
	case settingsSavedMsg:
		m.settingsErr = msg.err
		return m, nil

	// copiedMsg upgrades the transient copy confirmation with the fallback
	// file path (or leaves the clipboard-only note if the file write failed)
	// -- see copyToClipboardCmd.
	case copiedMsg:
		if msg.err == nil {
			m.copyNote = "✓ copied to clipboard · also saved to " + msg.path
		}
		return m, nil

	// engineSelectedMsg is produced by selectEngineCmd once the user's
	// engine-picker confirmation has been applied to the composition
	// root's engine selection (see EngineSelector). A nil err means
	// Discovery may now proceed -- dispatched here rather than inline in
	// the picker confirmation branch below, mirroring
	// fallbackStartedMsg's own "apply, then chain the next Cmd" pattern.
	// A non-nil err (defensive -- the picker only ever offers names the
	// composition root itself produced) surfaces exactly like any other
	// discovery failure, via the existing discoveryError state.
	case engineSelectedMsg:
		if msg.err != nil {
			m.discoveryState = discoveryError
			m.discoveryErr = msg.err
			return m, nil
		}
		if m.showProfilePicker {
			// A 2+ profile pick is still pending -- route to it instead of
			// running discovery yet (see WithEnvironmentProfiles's screen
			// priority note).
			m.screen = ScreenProfilePicker
			return m, nil
		}
		if m.showDBInstallPrompt {
			// A DB-install confirm is still pending -- route to it instead
			// of running discovery yet (see WithDBInstallPrompt's screen
			// priority note).
			m.screen = ScreenDBInstallConfirm
			return m, nil
		}
		return m, discoverCmd(m.discoverer)

	// profileSelectedMsg is produced by selectProfileCmd once the user's
	// profile-picker confirmation has been applied to the composition
	// root's environment-profile selection (see EnvironmentProfileSelector).
	// A nil err means Discovery may now proceed -- mirrors engineSelectedMsg
	// exactly. A non-nil err (defensive -- the picker only ever offers
	// names the composition root itself produced) surfaces exactly like any
	// other discovery failure.
	case profileSelectedMsg:
		if msg.err != nil {
			m.discoveryState = discoveryError
			m.discoveryErr = msg.err
			return m, nil
		}
		if m.showDBInstallPrompt {
			// A DB-install confirm is still pending -- route to it instead
			// of running discovery yet (see WithDBInstallPrompt's screen
			// priority note).
			m.screen = ScreenDBInstallConfirm
			return m, nil
		}
		return m, discoverCmd(m.discoverer)

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.runScreen, cmd = m.runScreen.Update(msg)
		return m, cmd

	// fallbackSignalMsg, fallback.ConfirmedMsg/DeclinedMsg, and
	// fallbackResultMsg drive the fallback confirmation flow (see
	// internal/ui/fallback and design: "Fallback triggers"). Like
	// runscreen.EventBatchMsg, the Gen-carrying messages guard against a
	// superseded/cancelled run's signal or result reaching the current
	// fallbackScreen.
	case fallbackSignalMsg:
		if msg.gen != m.runGen || m.fallbackScreen.Active() {
			// Stale generation, or a fallback flow is already in progress
			// for this run (a run can only fire one fallback signal ever,
			// but guard defensively against a duplicate delivery anyway).
			return m, nil
		}
		m.fallbackScreen = fallback.New(msg.signal)
		m.screen = ScreenFallback
		return m, nil

	case coverageReadyMsg:
		if msg.gen != m.runGen {
			// A superseded run's report; the current run owns the panel.
			return m, nil
		}
		m.coverageScreen = m.coverageScreen.SetReport(coverage.Report{
			TotalPercent: msg.report.TotalPercent,
			Files:        toCoverageRows(msg.report.Files),
			Err:          msg.report.Err,
		})
		return m, nil

	case fallback.ConfirmedMsg:
		if !m.fallbackScreen.Active() || m.fallbackScreen.Phase() != fallback.PhasePrompt {
			return m, nil
		}
		// Discard whatever the run screen was showing -- see design:
		// "already-displayed live results are DISCARDED" (trigger (c));
		// applied uniformly for (a)/(b) too, since there is nothing
		// meaningful to preserve at that point either.
		m.runScreen = runscreen.Model{}
		m.runNote = ""
		m.fallbackScreen = m.fallbackScreen.StartRunning()
		return m, startFallbackRunCmd(m.runner, m.runSelection, m.runProfile, m.runGen)

	case fallback.DeclinedMsg:
		if !m.fallbackScreen.Active() || m.fallbackScreen.Phase() != fallback.PhasePrompt {
			return m, nil
		}
		m.fallbackScreen = fallback.Model{}
		m.screen = ScreenRun
		return m, nil

	case fallbackStartedMsg:
		if msg.gen != m.runGen {
			return m, nil
		}
		if msg.err != nil {
			// Nothing was ever spawned; go straight to the terminal result
			// so the summary phase surfaces the start error, same as any
			// other fallbackResultMsg failure.
			return m, func() tea.Msg { return fallbackResultMsg{gen: msg.gen, err: msg.err} }
		}
		m.fallbackHandle = msg.handle
		return m, waitForFallbackResult(msg.handle, msg.gen)

	case fallbackResultMsg:
		if msg.gen != m.runGen {
			return m, nil
		}
		m.fallbackHandle = nil
		m.fallbackScreen = m.fallbackScreen.SetResult(msg.summary, msg.err)
		return m, nil

	case tea.KeyMsg:
		// The copy confirmation is transient: any keypress clears it before
		// handling, so it lingers exactly until the user's next action (the
		// Copy case below re-sets it after this clear).
		m.copyNote = ""

		// The environment picker's settings-module text input can
		// legitimately contain any letter, including every single-letter
		// global keybinding below (q/r/c/f/?) -- a dotted
		// DJANGO_SETTINGS_MODULE path like "config.settings_qa" collides
		// with all four. While the picker's input is focused, every key
		// except ctrl+c (kept as an always-available interrupt) is routed
		// straight to it, bypassing the global switch entirely -- mirrors
		// verbose.Model's own Searching()-gated routing intent, but
		// applied at the root level since (unlike Back) Quit/RunSelected/
		// Cancel/RerunFailed/Help are otherwise completely ungated here.
		if msg.Type != tea.KeyCtrlC && m.screen == ScreenEnvironment && m.pickerScreen.Editing() {
			var cmd tea.Cmd
			m.pickerScreen, cmd = m.pickerScreen.Update(msg)
			if p, ok := m.pickerScreen.ConfirmedProfile(); ok {
				m.envProfile = p
			}
			return m, cmd
		}

		// The verbose detail pane's search input has the exact same
		// collision risk as the picker's settings-module input above: a
		// search query can legitimately contain any letter, including
		// q/r/c/f. While the search input is focused, every key except
		// ctrl+c is routed straight to it, bypassing the global switch
		// entirely -- mirrors the guard above; see verbose.Model.Searching.
		if msg.Type != tea.KeyCtrlC && m.screen == ScreenVerbose && m.verboseScreen.Searching() {
			var cmd tea.Cmd
			m.verboseScreen, cmd = m.verboseScreen.Update(msg)
			return m, cmd
		}

		// The Settings panel's add-a-base-class text input has the same
		// collision risk as the picker/verbose inputs above: a class name
		// can contain q/r/c/f/a/d and other global keybinding letters. While
		// that input is focused, every key except ctrl+c routes straight to
		// it, bypassing the global switch entirely.
		if msg.Type != tea.KeyCtrlC && m.screen == ScreenSettings && m.settingsScreen.Editing() {
			return m.routeSettings(msg)
		}

		// The Discovery tree's search input has the same collision risk: a
		// query can contain any global keybinding letter. While it is focused,
		// every key except ctrl+c routes straight to the tree.
		if msg.Type != tea.KeyCtrlC && m.screen == ScreenDiscovery && m.discoveryState == discoveryReady && m.tree.Searching() {
			var cmd tea.Cmd
			m.tree, cmd = m.tree.Update(msg)
			return m, cmd
		}

		switch {
		case key.Matches(msg, m.keys.Quit):
			var cancelCmds []tea.Cmd
			if m.runHandle != nil && m.runScreen.State() == runscreen.StateRunning {
				// The primary run is still in flight -- cancel it before
				// quitting so the spawned "manage.py test" subprocess (and
				// its tree) is never orphaned. This mirrors the fallback
				// quit-cancel below; on Windows the OS Job Object's
				// KILL_ON_JOB_CLOSE semantics happen to mask this leak
				// incidentally, but Linux has no equivalent auto-kill-on
				// -parent-exit for a Setpgid process group, so without this
				// dispatch the subprocess is reparented to init and keeps
				// running (RunHandle.Cancel() is idempotent, so this is
				// also safe to call alongside the explicit 'c' cancel key).
				cancelCmds = append(cancelCmds, cancelRunCmd(m.runHandle))
			}
			if m.fallbackHandle != nil && m.fallbackScreen.Active() && m.fallbackScreen.Phase() == fallback.PhaseRunning {
				// A confirmed fallback re-run is still in flight -- cancel
				// it before quitting so the spawned degraded-mode
				// subprocess is never orphaned (see cancelFallbackCmd;
				// closes the gap flagged by sdd-verify, obs #76 WARNING).
				cancelCmds = append(cancelCmds, cancelFallbackCmd(m.fallbackHandle))
			}
			if len(cancelCmds) > 0 {
				return m, tea.Batch(append(cancelCmds, tea.Quit)...)
			}
			return m, tea.Quit
		case key.Matches(msg, m.keys.Help):
			m.help.ShowAll = !m.help.ShowAll
			return m, nil
		// Copy is a global yank, but only on the non-modal screens -- the
		// blocking modals (DB-install and fallback confirms) use 'y' as their
		// own confirm key, so it must pass through to them untouched.
		case !isModal(m.screen) && key.Matches(msg, m.keys.Copy):
			if content := m.copyableContent(); content != "" {
				m.copyNote = "✓ copied to clipboard"
				return m, copyToClipboardCmd(content)
			}
			m.copyNote = "nothing to copy here"
			return m, nil
		case m.screen != ScreenFallback && m.screen != ScreenEnginePicker && m.screen != ScreenProfilePicker && m.screen != ScreenDBInstallConfirm && key.Matches(msg, m.keys.NextScreen):
			m.screen = m.screen.next()
			return m, nil
		case m.screen != ScreenFallback && m.screen != ScreenEnginePicker && m.screen != ScreenProfilePicker && m.screen != ScreenDBInstallConfirm && key.Matches(msg, m.keys.PrevScreen):
			m.screen = m.screen.prev()
			return m, nil
		case key.Matches(msg, m.keys.RunSelected):
			return m.startRunFromSelection()
		case key.Matches(msg, m.keys.Cancel):
			return m.cancelActiveRun()
		case m.screen == ScreenRun && key.Matches(msg, m.keys.OpenDetail):
			return m.openDetailFromRunScreen()
		case m.screen == ScreenRun && key.Matches(msg, m.keys.RerunFailed):
			return m.rerunFailed()
		case m.screen == ScreenRun && key.Matches(msg, m.keys.RerunSelected):
			return m.rerunSelected()
		case m.screen == ScreenVerbose && key.Matches(msg, m.keys.Back) && !m.verboseScreen.Searching():
			m.screen = ScreenRun
			return m, nil
		// The fallback prompt/running phases are decided exclusively via
		// fallback.Model's own Confirm/Decline keys (routed below); Back
		// only becomes a valid escape hatch once PhaseSummary is showing
		// (nothing left to confirm/decline by then).
		case m.screen == ScreenFallback && m.fallbackScreen.Phase() == fallback.PhaseSummary && key.Matches(msg, m.keys.Back):
			m.screen = ScreenRun
			return m, nil
		// OpenDetail/Back are reused for the history screen's own
		// list<->detail navigation (see internal/ui/history) -- opening a
		// past run's detail requires dispatching a tea.Cmd against the
		// injected persistence.Store, which the history sub-model has no
		// reference to, so this is root-level orchestration the same way
		// openDetailFromRunScreen is.
		case m.screen == ScreenHistory && key.Matches(msg, m.keys.OpenDetail):
			return m.openHistoryDetail()
		case m.screen == ScreenHistory && m.historyScreen.ShowingDetail() && key.Matches(msg, m.keys.Back):
			return m.closeHistoryDetail()
		}

		switch m.screen {
		case ScreenEnginePicker:
			var cmd tea.Cmd
			m.enginePickerScreen, cmd = m.enginePickerScreen.Update(msg)
			if choice, ok := m.enginePickerScreen.Confirmed(); ok {
				return m.confirmEngineChoice(choice)
			}
			return m, cmd
		case ScreenProfilePicker:
			var cmd tea.Cmd
			m.envProfilePickerScreen, cmd = m.envProfilePickerScreen.Update(msg)
			if choice, ok := m.envProfilePickerScreen.Confirmed(); ok {
				return m.confirmProfileChoice(choice)
			}
			return m, cmd
		case ScreenDBInstallConfirm:
			var cmd tea.Cmd
			m.dbInstallScreen, cmd = m.dbInstallScreen.Update(msg)
			if confirmed, ok := m.dbInstallScreen.Resolved(); ok {
				return m.resolveDBInstallPrompt(confirmed)
			}
			return m, cmd
		case ScreenDiscovery:
			if m.discoveryState == discoveryReady {
				var cmd tea.Cmd
				m.tree, cmd = m.tree.Update(msg)
				return m, cmd
			}
		case ScreenEnvironment:
			var cmd tea.Cmd
			m.pickerScreen, cmd = m.pickerScreen.Update(msg)
			if p, ok := m.pickerScreen.ConfirmedProfile(); ok {
				m.envProfile = p
			}
			return m, cmd
		case ScreenRun:
			var cmd tea.Cmd
			m.runScreen, cmd = m.runScreen.Update(msg)
			return m, cmd
		case ScreenVerbose:
			var cmd tea.Cmd
			m.verboseScreen, cmd = m.verboseScreen.Update(msg)
			return m, cmd
		case ScreenHistory:
			var cmd tea.Cmd
			m.historyScreen, cmd = m.historyScreen.Update(msg)
			return m, cmd
		case ScreenSettings:
			return m.routeSettings(msg)
		case ScreenCoverage:
			var cmd tea.Cmd
			m.coverageScreen, cmd = m.coverageScreen.Update(msg)
			return m, cmd
		case ScreenFallback:
			var cmd tea.Cmd
			m.fallbackScreen, cmd = m.fallbackScreen.Update(msg)
			return m, cmd
		}
		return m, nil
	}

	return m, nil
}

// startRunFromSelection translates the tree's current selection into a
// manage.py test selection (see design: "Selection -> run request") and
// dispatches startRunCmd. It is a no-op when there is no runner wired, the
// discovery screen isn't ready, or a run is already in flight -- the
// design's "synchronous teardown before a new run starts" is enforced here
// at the UI layer by simply refusing to request a new run while the
// current runScreen hasn't reached a terminal state.
func (m Model) startRunFromSelection() (tea.Model, tea.Cmd) {
	if m.runner == nil {
		return m, nil
	}
	if m.screen != ScreenDiscovery || m.discoveryState != discoveryReady {
		return m, nil
	}
	if m.runScreen.State() == runscreen.StateRunning {
		return m, nil
	}

	selection := m.tree.SelectedLabels()
	seed := selection
	if len(selection) == 0 {
		// No explicit selection means "run everything". Pass the discovered
		// root module ids explicitly rather than an empty selection, so the
		// engine loads each test module by its (import-correct) id instead of
		// running its own directory-walk discovery -- which computes wrong
		// module names for projects that add subdirectories to sys.path
		// (discovery.source_roots), raising e.g. "module 'BackEnd.apps' has
		// no attribute 'users'". With no discovered roots (empty tree) this
		// stays empty, preserving the plain full-suite invocation. The run
		// screen seeds NOTHING here (explicit empty seed) -- the coarse module
		// labels would otherwise leave orphan Pending rows; per-test rows
		// stream in as events arrive instead.
		selection = m.tree.RootLabels()
		seed = []string{}
	}
	m.runGen++
	m.runStartErr = nil
	m.runNote = ""
	m.runStderr = ""
	return m, startRunCmd(m.runner, selection, seed, m.envProfile, m.runGen)
}

// confirmEngineChoice reacts to the engine picker confirming a choice
// (spec: engine-selection, "Coexistence prompt"): it switches to the
// Discovery screen immediately (the error path, if any, then renders
// there via discoveryState -- see the engineSelectedMsg handler) and
// dispatches selectEngineCmd to apply the pick before discovery runs. A
// nil engineSelector (should never happen once WithEngineChoices has been
// called with non-empty choices, but guarded defensively) is a no-op.
func (m Model) confirmEngineChoice(choice string) (tea.Model, tea.Cmd) {
	if m.engineSelector == nil {
		return m, nil
	}
	m.screen = ScreenDiscovery
	return m, selectEngineCmd(m.engineSelector, choice)
}

// confirmProfileChoice reacts to the profile picker confirming a choice
// (spec: profile-picker-ui, "Multiple profiles prompt selection"): it
// switches to the Discovery screen immediately (the error path, if any,
// then renders there via discoveryState -- see the profileSelectedMsg
// handler) and dispatches selectProfileCmd to apply the pick before
// discovery runs, mirroring confirmEngineChoice. A nil envProfileSelector
// (should never happen once WithEnvironmentProfiles has been called with
// 2+ profiles, but guarded defensively) is a no-op.
func (m Model) confirmProfileChoice(choice string) (tea.Model, tea.Cmd) {
	if m.envProfileSelector == nil {
		return m, nil
	}
	m.showProfilePicker = false
	m.screen = ScreenDiscovery
	return m, selectProfileCmd(m.envProfileSelector, choice)
}

// resolveDBInstallPrompt reacts to the DB-install confirm screen resolving
// (spec: guided-db-install/Guided Install Prompt): confirmed=true switches
// to Discovery immediately and dispatches discoverCmd, exactly mirroring
// confirmEngineChoice/confirmProfileChoice -- there is no selector to
// invoke first (this screen mutates no composition-root state, see
// WithDBInstallPrompt's own doc comment). confirmed=false (the user
// declined) is the graceful-abort path (spec: "User declines -- graceful
// abort"): the screen stays on ScreenDBInstallConfirm showing
// installconfirm.Model's own aborted message, and discovery never runs --
// the user can still quit via ctrl+c/q.
func (m Model) resolveDBInstallPrompt(confirmed bool) (tea.Model, tea.Cmd) {
	m.showDBInstallPrompt = false
	if !confirmed {
		return m, nil
	}
	m.screen = ScreenDiscovery
	return m, discoverCmd(m.discoverer)
}

// openDetailFromRunScreen opens the verbose detail pane for the run
// screen's currently-selected row (spec: verbose-output, "open from run
// screen (enter on a test row)"). A no-op if there is no selected row or
// nothing has been captured for it yet.
func (m Model) openDetailFromRunScreen() (tea.Model, tea.Cmd) {
	id := m.runScreen.SelectedID()
	if id == "" {
		return m, nil
	}
	detail, ok := m.runScreen.Detail(id)
	if !ok {
		return m, nil
	}

	vs := verbose.New(detail)
	if m.width > 0 && m.height > 0 {
		// Only resize once a real tea.WindowSizeMsg has arrived --
		// otherwise keep verbose.New's own sane default size (matches how
		// tree.New's initial size is treated before the first
		// WindowSizeMsg).
		_, rightW := splitWidths(m.width)
		vs = vs.SetSize(rightW, treeViewHeight(m.height))
	}
	m.verboseScreen = vs
	m.screen = ScreenVerbose
	return m, nil
}

// rerunFailed builds the failed-set selection from the most recently
// completed run (failed/errored/unexpected_success, see
// runscreen.Model.FailedIDs) and dispatches it as a brand-new run through
// the same TestRunner interface, with a fresh generation (task 1f.2:
// "rerun-failed"). Gated to a terminal run state; the empty-failed-set edge
// ("all green") is a no-op that surfaces a status note instead of starting
// an empty run.
func (m Model) rerunFailed() (tea.Model, tea.Cmd) {
	if m.runner == nil || !m.runScreen.State().IsTerminal() {
		return m, nil
	}

	failed := m.runScreen.FailedIDs()
	if len(failed) == 0 {
		m.runNote = "no failed tests to rerun"
		return m, nil
	}

	m.runNote = ""
	m.runStderr = ""
	m.runGen++
	m.runStartErr = nil
	return m, startRunCmd(m.runner, failed, failed, m.envProfile, m.runGen)
}

// rerunSelected re-runs exactly the test under the run screen's cursor,
// whatever its outcome was -- the any-outcome counterpart to rerunFailed,
// so iterating on a single green test no longer means walking back to the
// discovery tree to re-select it. Gated to a terminal run state (the same
// gate rerunFailed uses: never stack a second run on a live one).
func (m Model) rerunSelected() (tea.Model, tea.Cmd) {
	if m.runner == nil || !m.runScreen.State().IsTerminal() {
		return m, nil
	}

	id := m.runScreen.SelectedID()
	if id == "" {
		m.runNote = "no test under the cursor to rerun"
		return m, nil
	}

	selection := []string{id}
	m.runNote = ""
	m.runStderr = ""
	m.runGen++
	m.runStartErr = nil
	return m, startRunCmd(m.runner, selection, selection, m.envProfile, m.runGen)
}

// cancelActiveRun marks the run screen's cancel-requested flag (so a
// subsequent closed-channel terminal event resolves to StateCancelled
// rather than StateIncomplete) and dispatches the actual process-tree kill
// as a separate tea.Cmd -- the keypress -> context cancel -> killTree flow
// from the design. It is a no-op when no run is currently in flight.
func (m Model) cancelActiveRun() (tea.Model, tea.Cmd) {
	if m.runHandle == nil || m.runScreen.State() != runscreen.StateRunning {
		// Stay silent-free: a cancel key that does nothing AND says nothing
		// is indistinguishable from a broken cancel. Fast suites finish
		// before the user's finger lands on 'c', so this is the common miss,
		// not an exotic one.
		m.runNote = "nothing to cancel: no run in flight"
		return m, nil
	}

	var cmd tea.Cmd
	m.runScreen, cmd = m.runScreen.Update(runscreen.CancelRequestedMsg{Gen: m.runGen})
	return m, tea.Batch(cmd, cancelRunCmd(m.runHandle))
}

// copyableContent returns the plain text the Copy key should yank for the
// current context: the open verbose detail on the Verbose screen, otherwise
// an incomplete run's captured stderr (the traceback). "" means "nothing to
// copy here".
func (m Model) copyableContent() string {
	if m.screen == ScreenVerbose {
		return m.verboseScreen.PlainText()
	}
	if m.runStderr != "" {
		return m.runStderr
	}
	return ""
}

// copiedMsg reports the outcome of a copy: whether the content was also
// written to a fallback file (and where), for terminals that strip OSC52.
type copiedMsg struct {
	path string
	err  error
}

// copyToClipboardCmd copies content two ways: (1) an OSC52 escape written to
// os.Stderr (the same terminal, but NOT the stdout stream bubbletea's
// renderer owns, so it never corrupts the frame) -- this reaches the local
// clipboard even over SSH on OSC52-capable terminals (iTerm2, kitty,
// WezTerm, recent tmux); and (2) a plain text file in the OS temp dir, a
// universal fallback for terminals that strip OSC52 (e.g. some VS Code / web
// proxy terminals) so there is ALWAYS a way to retrieve the text. It never
// writes into the target project (temp dir only), honoring the "never touch
// the user's project" invariant.
func copyToClipboardCmd(content string) tea.Cmd {
	return func() tea.Msg {
		fmt.Fprint(os.Stderr, ansi.SetSystemClipboard(content))
		path := filepath.Join(os.TempDir(), "django-test-tui-output.txt")
		err := os.WriteFile(path, []byte(content), 0o644)
		return copiedMsg{path: path, err: err}
	}
}

// routeSettings forwards msg to the Settings panel and, if an edit mutated
// the config, persists the whole overlay. When a discovery-affecting field
// (source roots / test base classes) changed, it also applies that live and
// re-runs discovery so the tree reflects it immediately; other fields are
// saved to the overlay and take effect on the next launch.
func (m Model) routeSettings(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.settingsScreen, cmd = m.settingsScreen.Update(msg)
	if !m.settingsScreen.Changed() {
		return m, cmd
	}

	values := m.settingsScreen.Values()
	discoveryChanged := m.settingsScreen.DiscoveryChanged()
	m.settingsScreen = m.settingsScreen.ClearChanged()
	cmds := []tea.Cmd{cmd}

	if m.settingsStore != nil {
		cmds = append(cmds, persistSettingsCmd(m.settingsStore, values))

		if discoveryChanged {
			// Apply is synchronous (updates the in-memory engine so the next
			// discovery uses the new roots/base classes); re-run discovery so
			// the tree reflects it live.
			m.settingsStore.ApplyDiscovery(values.SourceRoots, values.TestBaseClasses)
			if m.discoverer != nil {
				m.discoveryState = discoveryLoading
				cmds = append(cmds, discoverCmd(m.discoverer))
			}
		}
	}
	return m, tea.Batch(cmds...)
}

// openHistoryDetail loads the currently-highlighted run's detail from the
// injected persistence.Store. A no-op when no store is wired, or when the
// history screen has nothing selected (empty history, or a detail is
// already open -- see history.Model.SelectedRunID's phase guard).
func (m Model) openHistoryDetail() (tea.Model, tea.Cmd) {
	if m.store == nil {
		return m, nil
	}
	id, ok := m.historyScreen.SelectedRunID()
	if !ok {
		return m, nil
	}
	return m, loadHistoryDetailCmd(m.store, id)
}

// closeHistoryDetail returns the history screen to its run list.
func (m Model) closeHistoryDetail() (tea.Model, tea.Cmd) {
	m.historyScreen = m.historyScreen.CloseDetail()
	return m, nil
}

// treeViewHeight derives the active sub-model's visible window height from
// the terminal height, reserving chromeLines for the tab bar, bordered
// panel, and status bar. It never returns less than 1.
func treeViewHeight(termHeight int) int {
	h := termHeight - chromeLines
	if h < 1 {
		return 1
	}
	return h
}

// contentWidth derives the bordered panel's inner content width from the
// terminal width, reserving 2 columns for the panel's left+right rounded
// border. It never returns less than 1.
func contentWidth(termWidth int) int {
	w := termWidth - 2
	if w < 1 {
		return 1
	}
	return w
}

// splitWidths divides the terminal width into the two-panel dashboard's
// left (Tests) and right (main view) INNER content widths. The left
// sidebar takes ~2/5, the right main panel the rest; each reserves 2
// columns for its own rounded border. Both are floored so a very narrow
// terminal still yields positive widths.
func splitWidths(termWidth int) (leftInner, rightInner int) {
	leftOuter := termWidth * 2 / 5
	if leftOuter < 14 {
		leftOuter = 14
	}
	rightOuter := termWidth - leftOuter
	if rightOuter < 10 {
		rightOuter = 10
	}
	leftInner = leftOuter - 2
	if leftInner < 1 {
		leftInner = 1
	}
	rightInner = rightOuter - 2
	if rightInner < 1 {
		rightInner = 1
	}
	return leftInner, rightInner
}

// isModal reports whether s is one of the full-screen blocking modals
// (fallback confirmation, engine/profile pickers, DB-install confirm) that
// render as a single full-width panel rather than the two-panel dashboard.
func isModal(s Screen) bool {
	switch s {
	case ScreenFallback, ScreenEnginePicker, ScreenProfilePicker, ScreenDBInstallConfirm:
		return true
	default:
		return false
	}
}

// tabScreens is the ordered set of screens shown in the tab bar (the
// blocking modals -- fallback/engine/profile/DB-install -- are deliberately
// excluded, matching the pre-existing tab bar).
var tabScreens = []Screen{ScreenDiscovery, ScreenEnvironment, ScreenRun, ScreenVerbose, ScreenHistory, ScreenSettings, ScreenCoverage}

// View satisfies tea.Model. Once a real tea.WindowSizeMsg has arrived it
// renders the fullscreen, lipgloss-framed layout (colored tab bar + rounded
// bordered content panel + status bar). Before any size is known (e.g. a
// unit test that never sends a WindowSizeMsg), it falls back to the plain,
// unframed stacking so those tests -- and the very first pre-size frame --
// stay simple and stable.
func (m Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		var b strings.Builder
		b.WriteString(m.tabBar())
		b.WriteString("\n\n")
		b.WriteString(m.screenBody())
		b.WriteString("\n")
		b.WriteString(m.help.View(m.keys))
		return b.String()
	}

	tabs := m.tabBar()
	statusText := m.help.View(m.keys)
	if m.copyNote != "" {
		statusText = m.copyNote + "  ·  " + statusText
	}
	status := theme.StatusBar(statusText)

	// bodyH is the sub-model content height; +1 gives the panel its title
	// row, and the Panel helper adds the 2 border rows on top -- so the
	// whole frame (tabs + panel + status) fills exactly m.height.
	bodyH := treeViewHeight(m.height)
	panelH := bodyH + 1

	var body string
	if isModal(m.screen) {
		// Full-screen single panel for the blocking modals.
		body = theme.Panel(m.screen.label(), m.screenBody(), true, contentWidth(m.width), panelH)
	} else {
		// Two-panel dashboard: Tests sidebar (left) + the active main view
		// (right). Focus (accent border) is on the Tests panel while the
		// Discovery screen is active, otherwise on the right main panel --
		// so tab-cycling the screens visibly moves focus from the sidebar
		// into the successive main views and back.
		leftW, rightW := splitWidths(m.width)
		testsFocused := m.screen == ScreenDiscovery
		left := theme.Panel("Tests", m.discoveryView(), testsFocused, leftW, panelH)
		rightTitle, rightBody := m.mainRightView()
		right := theme.Panel(rightTitle, rightBody, !testsFocused, rightW, panelH)
		body = lipgloss.JoinHorizontal(lipgloss.Top, left, right)
	}

	return lipgloss.JoinVertical(lipgloss.Left, tabs, body, status)
}

// mainRightView returns the title and body for the two-panel dashboard's
// right (main) panel, chosen by the active screen. On the Discovery screen
// -- when focus is on the Tests sidebar -- the right panel shows the live/
// last Run results, so the user can browse and select tests on the left
// while watching the run on the right (a lazygit-style dashboard).
func (m Model) mainRightView() (title, body string) {
	switch m.screen {
	case ScreenEnvironment:
		return "Environment", m.pickerScreen.View()
	case ScreenVerbose:
		return "Verbose", m.verboseScreen.View()
	case ScreenHistory:
		return "History", m.historyScreen.View()
	case ScreenSettings:
		return "Settings", m.settingsView()
	case ScreenCoverage:
		return "Coverage", m.coverageScreen.View()
	default: // ScreenDiscovery and ScreenRun both show the run panel.
		return "Run", m.runView()
	}
}

// settingsView renders the Settings panel plus a trailing note if the last
// overlay save failed (best-effort -- a failed save never blocks editing).
func (m Model) settingsView() string {
	view := m.settingsScreen.View()
	if m.settingsErr != nil {
		view += "\n" + theme.Fail("could not save settings: "+m.settingsErr.Error()) + "\n"
	}
	return view
}

func (m Model) tabBar() string {
	if m.width <= 0 || m.height <= 0 {
		// Pre-size fallback: keep the original plain-text tab bar so
		// unframed unit tests see stable, un-styled output.
		labels := make([]string, 0, len(tabScreens))
		for _, s := range tabScreens {
			if s == m.screen {
				labels = append(labels, "["+s.label()+"]")
			} else {
				labels = append(labels, " "+s.label()+" ")
			}
		}
		return strings.Join(labels, " ")
	}

	labels := make([]string, len(tabScreens))
	active := 0
	for i, s := range tabScreens {
		labels[i] = s.label()
		if s == m.screen {
			active = i
		}
	}
	return theme.TabBar(labels, active)
}

func (m Model) screenBody() string {
	switch m.screen {
	case ScreenDiscovery:
		return m.discoveryView()
	case ScreenEnvironment:
		return m.pickerScreen.View()
	case ScreenRun:
		return m.runView()
	case ScreenVerbose:
		return m.verboseScreen.View()
	case ScreenHistory:
		return m.historyScreen.View()
	case ScreenFallback:
		return m.fallbackScreen.View()
	case ScreenEnginePicker:
		return m.enginePickerScreen.View()
	case ScreenProfilePicker:
		return m.envProfilePickerScreen.View()
	case ScreenDBInstallConfirm:
		return m.dbInstallScreen.View()
	case ScreenSettings:
		return m.settingsView()
	case ScreenCoverage:
		return m.coverageScreen.View()
	default:
		return ""
	}
}

func (m Model) runView() string {
	if m.runStartErr != nil {
		return fmt.Sprintf("could not start run: %v\n\npress r on the Discovery screen to try again\n", m.runStartErr)
	}
	view := m.runScreen.View()
	if m.runNote != "" {
		view += m.runNote + "\n"
	}
	// On an incomplete run, show the captured process stderr (the traceback
	// that explains why it died before run_end) so the failure is actionable.
	if m.runStderr != "" {
		view += "\n" + theme.Muted("process output (stderr):") + "\n" + theme.Fail(m.runStderr) + "\n"
	}
	return view
}

func (m Model) discoveryView() string {
	switch m.discoveryState {
	case discoveryLoading:
		return "discovering tests...\n"
	case discoveryError:
		return fmt.Sprintf("could not discover tests: %v\n\npress q to quit\n", m.discoveryErr)
	default:
		return m.tree.View()
	}
}
