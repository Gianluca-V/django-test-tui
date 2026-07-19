package engine

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/pyshim"
	"github.com/gianluca-v/django-test-tui/internal/runner"
)

// pytestDiscoverTimeout bounds a single collect-only discovery pass --
// generous enough for a large real project's collection phase (mirrors
// the real-pytest e2e tier's own drain timeouts in pytest_e2e_test.go),
// while still failing loudly instead of hanging forever on a stuck
// subprocess.
const pytestDiscoverTimeout = 60 * time.Second

// Pytest implements Engine for pytest (see design: "Technical Approach").
// Unlike Django (PR1's zero-behavior wrapper around pre-existing calls),
// every Pytest method is new: FindRoot uses pytest's own marker set (see
// pytest_root.go), Discover spawns a real `--collect-only` invocation
// through the SAME runner.Spawn seam a normal run uses (see
// PytestInvocation, PytestInvocation{CollectOnly: true}) and decodes its
// structured collect_item/collect_error/collect_finish events (see
// discovery.ParsePytestCollectEvents) -- no text scraping of pytest's own
// CLI output.
//
// Selection (auto-detect/coexistence-prompt/runner.yaml override) is NOT
// wired here -- that is PR4's job (see this change's PR3 scope note:
// "here the pytest engine is constructible and discovers, but selection
// remains the PR1 single-engine wire (Django default) until PR4");
// Pytest{} is directly constructible and usable today by any caller that
// already knows it wants the pytest engine (the real-pytest e2e tier in
// pytest_e2e_test.go is exactly such a caller).
type Pytest struct{}

// Name returns "pytest".
func (Pytest) Name() string { return "pytest" }

// FindRoot delegates to FindPytestRoot (pytest.ini / pyproject.toml /
// setup.cfg / tox.ini / a bare tests/ layout) -- distinct from Django's
// manage.py-only FindProjectRoot.
func (Pytest) FindRoot(dir string) (string, error) {
	return FindPytestRoot(dir)
}

// Discover spawns a real `pytest --collect-only` invocation against root
// (via runner.Spawn, the same production seam a normal run uses) and
// decodes its structured NDJSON collection events into a pytest Tree.
//
// It pins the SAME root/cwd a subsequent run pass would use (both are
// invoked with the identical root argument and no ambient-state
// dependency), satisfying half of the design's "Node-id reconciliation
// invariant"; the other half -- reconciling any residual gap against a
// run pass's actual runtime ids -- is discovery.Tree.ReconcileRuntimeIDs,
// a caller-side concern applied AFTER a run completes (see
// pytest_collect.go).
func (Pytest) Discover(interp discovery.Interpreter, root string) (discovery.Tree, error) {
	extracted, err := pyshim.ExtractPytest()
	if err != nil {
		return discovery.Tree{}, fmt.Errorf("engine: pytest: extract shim: %w", err)
	}
	defer extracted.Cleanup()

	cfg := runner.Config{
		Extracted:       extracted,
		BaseEnv:         os.Environ(),
		InterpreterArgs: interp.Args,
		Invocation:      PytestInvocation{CollectOnly: true},
	}

	ctx, cancel := context.WithTimeout(context.Background(), pytestDiscoverTimeout)
	defer cancel()

	r, err := runner.Spawn(ctx, interp.Path, root, cfg)
	if err != nil {
		return discovery.Tree{}, fmt.Errorf("engine: pytest: spawn collect-only invocation: %w", err)
	}

	events, err := drainCollectOnlyEvents(ctx, r)
	if err != nil {
		return discovery.Tree{}, err
	}
	return discovery.ParsePytestCollectEvents(events)
}

// ExtractShim delegates to pyshim.ExtractPytest, unchanged.
func (Pytest) ExtractShim() (*pyshim.Extracted, error) {
	return pyshim.ExtractPytest()
}

// Invocation returns a run-pass PytestInvocation (CollectOnly: false) --
// pytest always needs a non-nil Invocation strategy (see
// PytestInvocation's own doc comment: unlike Django there is no
// "verbatim body" nil default to fall back to).
func (Pytest) Invocation() runner.Invocation { return PytestInvocation{} }

// drainCollectOnlyEvents reads every NDJSON event off r until its Events
// channel closes (collect-only pass complete), surfacing a fallback
// trigger or a context timeout as an error instead of silently returning
// a partial/empty Tree -- a degraded discovery pass must never look
// identical to "this project genuinely has zero tests".
func drainCollectOnlyEvents(ctx context.Context, r *runner.Run) ([]pyshim.Event, error) {
	var out []pyshim.Event
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				select {
				case <-r.Done():
				case <-ctx.Done():
					return nil, fmt.Errorf("engine: pytest: discovery timed out waiting for process exit: %w", ctx.Err())
				}
				return out, nil
			}
			out = append(out, ev)
		case sig := <-r.Fallback():
			return nil, fmt.Errorf("engine: pytest: discovery degraded to fallback (reason=%s signature=%q)", sig.Reason, sig.Signature)
		case <-ctx.Done():
			return nil, fmt.Errorf("engine: pytest: discovery timed out: %w", ctx.Err())
		}
	}
}
