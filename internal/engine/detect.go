package engine

import (
	"fmt"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
)

// Detect selects the Engine to use for the project rooted at dir, based on
// filesystem markers alone. PR1 implements this as a trivial single-engine
// wire: Django (manage.py) is the only registered Engine, so Detect just
// confirms dir looks like a Django project and returns Django{}.
//
// The full engine-selection capability -- pytest marker detection,
// runner.yaml's project.engine override, and the manage.py+pytest-config
// coexistence prompt -- lands in a later change (PR4); this function is
// the building block that later wiring extends, not the final selection
// logic.
func Detect(dir string) (Engine, error) {
	if _, err := discovery.FindProjectRoot(dir); err != nil {
		return nil, fmt.Errorf("engine: detect: %w", err)
	}
	return Django{}, nil
}
