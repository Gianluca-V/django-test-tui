package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// envDetectedMsg is the terminal message produced by detectEnvironmentCmd:
// the detected interpreter list plus DJANGO_SETTINGS_MODULE candidates, or
// an error describing why detection failed.
type envDetectedMsg struct {
	interpreters       []environment.Interpreter
	settingsCandidates []string
	err                error
}

// detectEnvironmentCmd runs the injected environment.Resolver as a
// tea.Cmd -- interpreter/settings-module detection does real
// filesystem/subprocess work (venv/Pipfile checks, `poetry env info
// --path`, `pipenv --venv`, PATH lookups), so it must never run inline
// inside Update, per the bubbletea-tui skill's hard rule on long-running
// work.
func detectEnvironmentCmd(r environment.Resolver) tea.Cmd {
	return func() tea.Msg {
		interps, err := r.Detect()
		if err != nil {
			return envDetectedMsg{err: err}
		}
		settings, err := r.SettingsModules()
		if err != nil {
			return envDetectedMsg{err: err}
		}
		return envDetectedMsg{interpreters: interps, settingsCandidates: settings}
	}
}
