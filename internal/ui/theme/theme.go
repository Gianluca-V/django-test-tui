// Package theme centralizes the TUI's lipgloss styling -- the color
// palette, rounded-border panels, focused/blurred states, status glyphs,
// and the top tab bar / bottom status bar chrome. Every screen renders
// through these helpers so the look stays consistent (design goal: a
// modern, colorful, lazygit-inspired layout) and a palette change is a
// one-file edit rather than a sweep across every sub-model.
//
// Styling only: this package never handles input or holds Bubble Tea
// state. It takes plain strings + dimensions and returns styled strings.
package theme

import "github.com/charmbracelet/lipgloss"

// Palette. Colors are ANSI-256 so they degrade gracefully on limited
// terminals while still looking modern on truecolor ones.
var (
	// ColorPrimary is the accent used for the focused panel border, the
	// active tab, and other "you are here" emphasis.
	ColorPrimary = lipgloss.Color("39") // bright cyan-blue

	// ColorMuted is the low-emphasis color for blurred borders, inactive
	// tabs, and help text.
	ColorMuted = lipgloss.Color("240") // gray

	// ColorPass/Fail/Skip/Running color test-status glyphs and counts.
	ColorPass    = lipgloss.Color("42")  // green
	ColorFail    = lipgloss.Color("196") // red
	ColorSkip    = lipgloss.Color("214") // amber
	ColorRunning = lipgloss.Color("39")  // cyan-blue

	// ColorText is the default foreground for emphasized-but-neutral text.
	ColorText = lipgloss.Color("252") // near-white
)

// Shared style values, built once at package init.
var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(ColorPrimary)

	blurredTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(ColorMuted)

	focusedBorderStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(ColorPrimary)

	blurredBorderStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(ColorMuted)

	activeTabStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("231")).
			Background(ColorPrimary).
			Padding(0, 1)

	inactiveTabStyle = lipgloss.NewStyle().
				Foreground(ColorMuted).
				Padding(0, 1)

	statusBarStyle = lipgloss.NewStyle().Foreground(ColorMuted)

	cursorStyle = lipgloss.NewStyle().Bold(true).Foreground(ColorPrimary)
)

// Panel renders content inside a rounded-border box of the given inner
// width/height, with title shown in the top-left of the box. A focused
// panel gets the primary accent border+title; a blurred one gets the muted
// gray. width/height are the INNER content dimensions (excluding the
// border); the returned string is width+2 x height+borders.
func Panel(title, content string, focused bool, width, height int) string {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}

	border := blurredBorderStyle
	titleSty := blurredTitleStyle
	if focused {
		border = focusedBorderStyle
		titleSty = titleStyle
	}

	// Reserve the first content row for the title, so it sits inside the
	// box (a clean, portable stand-in for lipgloss's not-yet-native border
	// titles).
	body := lipgloss.NewStyle().
		Width(width).
		Height(height).
		MaxHeight(height).
		Render(titleSty.Render(title) + "\n" + content)

	return border.Width(width).Height(height).Render(body)
}

// TabBar renders the horizontal tab strip: the active tab highlighted with
// the primary accent, the rest muted. It joins tabs on one line.
func TabBar(labels []string, active int) string {
	rendered := make([]string, len(labels))
	for i, label := range labels {
		if i == active {
			rendered[i] = activeTabStyle.Render(label)
		} else {
			rendered[i] = inactiveTabStyle.Render(label)
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, rendered...)
}

// StatusBar renders the bottom help/status line in muted text.
func StatusBar(text string) string {
	return statusBarStyle.Render(text)
}

// Cursor renders the selection cursor prefix (e.g. a caret) with accent
// emphasis, for the highlighted row in a list.
func Cursor(s string) string { return cursorStyle.Render(s) }

// Pass/Fail/Skip/Running/Muted color a short string with the matching
// status color -- used for glyphs and counts.
func Pass(s string) string    { return lipgloss.NewStyle().Foreground(ColorPass).Render(s) }
func Fail(s string) string    { return lipgloss.NewStyle().Foreground(ColorFail).Render(s) }
func Skip(s string) string    { return lipgloss.NewStyle().Foreground(ColorSkip).Render(s) }
func Running(s string) string { return lipgloss.NewStyle().Foreground(ColorRunning).Render(s) }
func Muted(s string) string   { return lipgloss.NewStyle().Foreground(ColorMuted).Render(s) }
func Text(s string) string    { return lipgloss.NewStyle().Foreground(ColorText).Render(s) }
