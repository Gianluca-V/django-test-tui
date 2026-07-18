package environment

// Profile pairs a chosen Interpreter with the DJANGO_SETTINGS_MODULE to
// use for the next run (spec: environment-manager, "let the user select
// DJANGO_SETTINGS_MODULE/profile"). The zero value means "no explicit
// selection" -- callers (cmd/runner) fall back to auto-detection.
type Profile struct {
	Interpreter    Interpreter
	SettingsModule string
}

// Label renders a short, human-readable identity for the profile -- used
// both by the picker screen's confirmation view and as the persisted
// run_history env_profile column value (see internal/persistence).
func (p Profile) Label() string {
	switch {
	case p.Interpreter.Source == "" && p.SettingsModule == "":
		return ""
	case p.SettingsModule == "":
		return p.Interpreter.Source
	case p.Interpreter.Source == "":
		return p.SettingsModule
	default:
		return p.Interpreter.Source + " | " + p.SettingsModule
	}
}
