package main

import (
	"fmt"

	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// envProfileHolder is the composition root's single mutable named-
// environment-profile slot, shared by pointer between projectRunner and
// the ui.EnvironmentProfileSelector adapter (SelectProfile below) --
// mirrors engineHolder exactly: a profile-picker pick made from inside the
// running tea.Program must become visible to projectRunner without
// mutating a copy already embedded in an interface value (design: "UI
// depends on interfaces, not concretes"; ui.Model never sees
// environment.Profile's provider-building machinery, only the plain name
// string threaded back through SelectProfile).
type envProfileHolder struct {
	// profiles is the full ordered list the picker was shown (see
	// environment.LoadProfiles) -- used to resolve a confirmed name back
	// into its full Profile value.
	profiles []environment.Profile
	// selected is the currently resolved profile: seeded non-interactively
	// by resolveDefaultEnvProfile before the tea.Program ever starts, and
	// overwritten once SelectProfile lands a user pick (2+ profiles case).
	selected environment.Profile
}

// get returns the currently resolved profile -- either the non-interactive
// default (resolveDefaultEnvProfile's seed) or, once the profile-picker
// screen has confirmed a pick (2+ profiles configured), the user's chosen
// profile.
func (h *envProfileHolder) get() environment.Profile {
	if h == nil {
		return environment.Profile{}
	}
	return h.selected
}

// SelectProfile implements ui.EnvironmentProfileSelector: it maps the
// user's confirmed profile-picker choice (a plain name string --
// internal/ui never imports internal/environment's provider-building
// machinery) onto the matching full environment.Profile from h.profiles.
func (h *envProfileHolder) SelectProfile(name string) error {
	for _, p := range h.profiles {
		if p.Name == name {
			h.selected = p
			return nil
		}
	}
	return fmt.Errorf("django-test-tui: unknown environment profile %q", name)
}
