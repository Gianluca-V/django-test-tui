// Package ui implements the root Bubble Tea model for the django-test-tui
// runner. It composes the discovery, run, verbose, and history screens
// behind a single Elm-architecture Model/Update/View.
package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/ui/fallback"
	"github.com/gianluca-v/django-test-tui/internal/ui/runscreen"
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
	ScreenRun
	ScreenVerbose
	// ScreenFallback is reached only via a fallbackSignalMsg (one of the
	// three fallback triggers firing, see internal/ui/fallback) -- it is
	// deliberately NOT part of the tab-cycle order below or the tab bar,
	// the same way a modal confirmation would not be a regular navigable
	// screen.
	ScreenFallback
)

// next cycles forward: discovery -> run -> verbose -> discovery.
func (s Screen) next() Screen {
	switch s {
	case ScreenDiscovery:
		return ScreenRun
	case ScreenRun:
		return ScreenVerbose
	default:
		return ScreenDiscovery
	}
}

// prev cycles backward: discovery -> verbose -> run -> discovery.
func (s Screen) prev() Screen {
	switch s {
	case ScreenDiscovery:
		return ScreenVerbose
	case ScreenVerbose:
		return ScreenRun
	default:
		return ScreenDiscovery
	}
}

func (s Screen) label() string {
	switch s {
	case ScreenDiscovery:
		return "Discovery"
	case ScreenRun:
		return "Run"
	case ScreenVerbose:
		return "Verbose"
	case ScreenFallback:
		return "Fallback"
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

// chromeLines is the number of non-tree lines the root View renders around
// the active screen's body (tab bar + blank line + blank line + help
// footer). It is subtracted from the terminal height when sizing the tree
// component's visible window, so the tree's own window truly matches what
// fits on screen.
const chromeLines = 4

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
	// a one-off status message on the run screen (currently only the
	// rerun-failed "nothing to rerun" edge case). runSelection is the
	// selection the current run was started with -- captured so a
	// confirmed fallback re-run (see fallbackScreen below) can re-issue the
	// exact same selection through TestRunner.StartFallback.
	runner       TestRunner
	runHandle    RunHandle
	runGen       int
	runScreen    runscreen.Model
	runStartErr  error
	runNote      string
	runSelection []string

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

	width, height int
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
	}
}

const defaultTreeHeight = 20

// Init satisfies tea.Model: it kicks off the initial discovery run as a
// tea.Cmd (never inline -- discovery does real filesystem/subprocess
// work).
func (m Model) Init() tea.Cmd {
	if m.discoverer == nil {
		return nil
	}
	return discoverCmd(m.discoverer)
}

// Update satisfies tea.Model. Global quit/help/screen-cycling keys are
// handled here, before any routing to sub-models, per the bubbletea-tui
// skill's root-Model contract.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.help.Width = msg.Width
		m.tree = m.tree.SetHeight(treeViewHeight(msg.Height))
		m.verboseScreen = m.verboseScreen.SetSize(msg.Width, treeViewHeight(msg.Height))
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
		m.runScreen = runscreen.New(msg.selection, msg.gen, msg.handle.Events())
		m.screen = ScreenRun
		return m, tea.Batch(
			runscreen.WaitForEvents(msg.handle.Events(), msg.gen),
			m.runScreen.SpinnerTick(),
			waitForFallback(msg.handle, msg.gen),
		)

	// runscreen.EventBatchMsg and spinner.TickMsg are routed to the run
	// screen unconditionally -- unlike tree key events, which are
	// screen-scoped, run-event delivery must keep updating run state even
	// while the user has navigated to a different screen (see design:
	// "Run-event routing when the Run screen is NOT active"), so the user
	// can switch away and back without losing progress.
	case runscreen.EventBatchMsg:
		var cmd tea.Cmd
		m.runScreen, cmd = m.runScreen.Update(msg)
		return m, cmd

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
		return m, startFallbackRunCmd(m.runner, m.runSelection, m.runGen)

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
		case m.screen != ScreenFallback && key.Matches(msg, m.keys.NextScreen):
			m.screen = m.screen.next()
			return m, nil
		case m.screen != ScreenFallback && key.Matches(msg, m.keys.PrevScreen):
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
		}

		switch m.screen {
		case ScreenDiscovery:
			if m.discoveryState == discoveryReady {
				var cmd tea.Cmd
				m.tree, cmd = m.tree.Update(msg)
				return m, cmd
			}
		case ScreenRun:
			var cmd tea.Cmd
			m.runScreen, cmd = m.runScreen.Update(msg)
			return m, cmd
		case ScreenVerbose:
			var cmd tea.Cmd
			m.verboseScreen, cmd = m.verboseScreen.Update(msg)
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
	m.runGen++
	m.runStartErr = nil
	m.runNote = ""
	return m, startRunCmd(m.runner, selection, m.runGen)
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
		vs = vs.SetSize(m.width, treeViewHeight(m.height))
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
	m.runGen++
	m.runStartErr = nil
	return m, startRunCmd(m.runner, failed, m.runGen)
}

// cancelActiveRun marks the run screen's cancel-requested flag (so a
// subsequent closed-channel terminal event resolves to StateCancelled
// rather than StateIncomplete) and dispatches the actual process-tree kill
// as a separate tea.Cmd -- the keypress -> context cancel -> killTree flow
// from the design. It is a no-op when no run is currently in flight.
func (m Model) cancelActiveRun() (tea.Model, tea.Cmd) {
	if m.runHandle == nil || m.runScreen.State() != runscreen.StateRunning {
		return m, nil
	}

	var cmd tea.Cmd
	m.runScreen, cmd = m.runScreen.Update(runscreen.CancelRequestedMsg{Gen: m.runGen})
	return m, tea.Batch(cmd, cancelRunCmd(m.runHandle))
}

// treeViewHeight derives the tree component's visible window height from
// the terminal height, reserving chromeLines for the tab bar/help footer.
// It never returns less than 1.
func treeViewHeight(termHeight int) int {
	h := termHeight - chromeLines
	if h < 1 {
		return 1
	}
	return h
}

// View satisfies tea.Model.
func (m Model) View() string {
	var b strings.Builder

	b.WriteString(m.tabBar())
	b.WriteString("\n\n")
	b.WriteString(m.screenBody())
	b.WriteString("\n")
	b.WriteString(m.help.View(m.keys))

	return b.String()
}

func (m Model) tabBar() string {
	screens := []Screen{ScreenDiscovery, ScreenRun, ScreenVerbose}
	labels := make([]string, 0, len(screens))
	for _, s := range screens {
		if s == m.screen {
			labels = append(labels, "["+s.label()+"]")
		} else {
			labels = append(labels, " "+s.label()+" ")
		}
	}
	return strings.Join(labels, " ")
}

func (m Model) screenBody() string {
	switch m.screen {
	case ScreenDiscovery:
		return m.discoveryView()
	case ScreenRun:
		return m.runView()
	case ScreenVerbose:
		return m.verboseScreen.View()
	case ScreenFallback:
		return m.fallbackScreen.View()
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
