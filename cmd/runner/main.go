// Command runner is the django-test-tui entrypoint. It wires the root
// Bubble Tea model from internal/ui and starts the program.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/discovery"
	"github.com/gianluca-v/django-test-tui/internal/environment"
	"github.com/gianluca-v/django-test-tui/internal/orchestration"
	"github.com/gianluca-v/django-test-tui/internal/persistence"
	"github.com/gianluca-v/django-test-tui/internal/runner"
	"github.com/gianluca-v/django-test-tui/internal/ui"
)

// projectDiscoverer implements ui.Discoverer against the real discovery
// pipeline (project detection, interpreter resolution, AST scan), routed
// through the selected engine.Engine (via holder, see engine.go's
// engineHolder) rather than calling discovery.FindProjectRoot/
// discovery.Scan directly -- this is the composition root's engine seam
// (see design: "Technical Approach"). internal/ui depends only on the
// Discoverer interface, never on internal/discovery's or internal/engine's
// concrete API.
type projectDiscoverer struct {
	dir    string
	holder *engineHolder
}

func (p projectDiscoverer) Discover() (discovery.Tree, error) {
	eng, err := p.holder.get()
	if err != nil {
		return discovery.Tree{}, err
	}

	root, err := eng.FindRoot(p.dir)
	if err != nil {
		return discovery.Tree{}, err
	}

	// Discovery runs once at startup, before the user has had any chance
	// to make an explicit environment-picker selection -- it always uses
	// the auto-detected default (Detect()'s first, highest-priority
	// entry), the same interpreter the retired discovery.InterpreterResolver.
	// Resolve would have returned.
	interp, err := resolveRunInterpreter(newEnvironmentResolver(root), environment.Profile{})
	if err != nil {
		return discovery.Tree{}, err
	}

	return eng.Discover(discovery.Interpreter{Path: interp.Path, Args: interp.Args}, root)
}

// projectRunner implements ui.TestRunner against the real spawn pipeline
// (project detection, interpreter resolution, shim extraction,
// internal/runner.Spawn), routed through the selected engine.Engine.
// internal/ui depends only on the TestRunner/RunHandle interfaces, never
// on internal/runner's or internal/engine's concrete API.
//
// Root/interpreter resolution is re-run fresh on every Start() call rather
// than cached from the initial discovery pass -- discovery only returns a
// Tree, not the resolved root/interpreter, and re-resolving is cheap
// (filesystem checks, no subprocess beyond the one being started) compared
// to threading extra state through the tea.Msg cycle.
type projectRunner struct {
	dir    string
	holder *engineHolder

	// envProfile is the non-interactive default among runner.yaml's named
	// environment profiles (see resolveDefaultEnvProfile), resolved once at
	// startup in main(). Its Providers (if any) drive Start's
	// orchestration.Pipeline wiring, and (as of 3c) its Env is what both
	// Start and StartFallback inject into BaseEnv (see buildBaseEnv) --
	// DATABASE_URL and friends logically pair with the container/service
	// THIS profile's providers start, not with whatever profile the
	// interpreter/settings-module picker happens to have selected. Its
	// Interpreter/SettingsModule fields are NOT used here -- those still
	// come exclusively from the ui-passed profile argument (the existing
	// interpreter/settings-module picker), keeping that resolution path
	// byte-identical to before this change. Selecting AMONG multiple named
	// profiles interactively was PR4's deferred scope -- envProfileHolder
	// (below) now carries that interactive resolution (PR5's profile
	// picker).
	envProfile environment.Profile

	// envProfileHolder, when non-nil, is the mutable slot the profile-
	// picker screen's confirmed pick lands in (see envProfileHolder and
	// ui.WithEnvironmentProfiles) -- resolvedEnvProfile prefers it over the
	// static envProfile field above, since a struct value copied into the
	// ui.TestRunner interface at NewModel-time cannot itself be mutated
	// after the tea.Program starts (design: "Profile threading & picker
	// UI"). A nil holder (every PR4 test, and any direct construction that
	// never wires one) falls back to the static field unchanged --
	// non-regression.
	envProfileHolder *envProfileHolder
}

// resolvedEnvProfile returns the named environment profile that should
// drive this Start call's provider building: the profile-picker's
// confirmed pick if an envProfileHolder is wired in, otherwise the static
// envProfile field (set once at construction, e.g. by every PR4 test that
// predates the picker).
func (p projectRunner) resolvedEnvProfile() environment.Profile {
	if p.envProfileHolder != nil {
		return p.envProfileHolder.get()
	}
	return p.envProfile
}

// StartFallback starts a degraded (no live progress) fallback re-run for
// selection -- see design: "Fallback triggers". Unlike Start, it never
// injects the NDJSON shim (runner.Config.Extracted stays nil, see
// runner.Config.Env's nil-Extracted guard): the fallback path deliberately
// runs Django's default TextTestRunner and parses its plain text report
// post-hoc via internal/runner/textparse.
func (p projectRunner) StartFallback(selection []string, profile environment.Profile) (ui.FallbackHandle, error) {
	eng, err := p.holder.get()
	if err != nil {
		return nil, err
	}

	root, err := eng.FindRoot(p.dir)
	if err != nil {
		return nil, err
	}

	interp, err := resolveRunInterpreter(newEnvironmentResolver(root), profile)
	if err != nil {
		return nil, err
	}

	cfg := runner.Config{
		Selection:       selection,
		InterpreterArgs: interp.Args,
		BaseEnv:         buildBaseEnv(os.Environ(), p.resolvedEnvProfile().Env, profile.SettingsModule),
		Invocation:      eng.Invocation(),
	}
	return runner.SpawnFallback(context.Background(), interp.Path, root, cfg), nil
}

func (p projectRunner) Start(selection []string, profile environment.Profile) (ui.RunHandle, error) {
	eng, err := p.holder.get()
	if err != nil {
		return nil, err
	}

	root, err := eng.FindRoot(p.dir)
	if err != nil {
		return nil, err
	}

	interp, err := resolveRunInterpreter(newEnvironmentResolver(root), profile)
	if err != nil {
		return nil, err
	}

	extracted, err := eng.ExtractShim()
	if err != nil {
		return nil, err
	}

	cfg := runner.Config{
		Extracted:       extracted,
		Selection:       selection,
		InterpreterArgs: interp.Args,
		BaseEnv:         buildBaseEnv(os.Environ(), p.resolvedEnvProfile().Env, profile.SettingsModule),
		Invocation:      eng.Invocation(),
	}

	providers, err := buildProviders(p.resolvedEnvProfile())
	if err != nil {
		extracted.Cleanup()
		return nil, err
	}

	if len(providers) == 0 {
		// Non-regression path (spec: "Unmodified behavior without
		// providers/profiles"): no environment providers configured --
		// spawn the test process directly, with zero pipeline overhead,
		// exactly as before this change.
		r, err := runner.Spawn(context.Background(), interp.Path, root, cfg)
		if err != nil {
			extracted.Cleanup()
			return nil, err
		}

		// The extracted shim must stay on disk for the whole subprocess
		// lifetime; schedule cleanup once the run reaches its confirmed
		// done-signal (see internal/runner.Run.Done -- both reader
		// goroutines have exited by then, so nothing can still be
		// importing the shim).
		go func() {
			<-r.Done()
			extracted.Cleanup()
		}()

		return r, nil
	}

	// One or more environment providers are configured: wrap runner.Spawn
	// in an orchestration.Pipeline so setup runs before, and LIFO teardown
	// after, the test process (design: "Async pipeline handle, not
	// synchronous setup" -- the Pipeline's async Run satisfies
	// ui.RunHandle from t=0, so cancel-during-setup works end to end).
	pipeline := orchestration.Pipeline{
		Providers: providers,
		Spawn: func(ctx context.Context) (orchestration.InnerRunHandle, error) {
			return runner.Spawn(ctx, interp.Path, root, cfg)
		},
	}
	run := pipeline.Start(context.Background())

	// Mirrors the direct-spawn path above: the extracted shim must outlive
	// the whole pipeline (setup + run + teardown), so cleanup waits for the
	// pipeline's own Done signal, not just the inner run's.
	go func() {
		<-run.Done()
		extracted.Cleanup()
	}()

	return run, nil
}

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui:", err)
		os.Exit(1)
	}

	// Run history is best-effort: a store that fails to open (e.g. no
	// resolvable user config directory, or it's unwritable) degrades to
	// a nil persistence.Store rather than blocking the TUI from starting
	// -- see ui.Model.WithStore's nil-is-a-no-op contract. store is
	// declared as the interface type (not *persistence.SQLiteStore) so a
	// failed Open leaves it as a true nil interface, not a non-nil
	// interface wrapping a nil pointer.
	var store persistence.Store
	if configDir, err := os.UserConfigDir(); err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui: warning: run history unavailable:", err)
	} else if s, err := openHistoryStore(cwd, configDir); err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui: warning: run history unavailable:", err)
	} else {
		store = s
		defer s.Close()
	}

	// runner.yaml's project.engine (if any) is loaded eagerly, before any
	// engine detection -- an explicit override always wins and skips both
	// auto-detect and the coexistence prompt (spec: engine-selection,
	// "runner.yaml override skips prompt"). A parse/validation failure
	// here blocks launch with an actionable error (spec: config-schema,
	// "Invalid config blocks launch") -- LoadProjectConfig's own
	// zero-value-on-missing-file contract keeps "No config present"
	// working exactly as before.
	projectCfg, err := config.LoadProjectConfig(filepath.Join(cwd, "runner.yaml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui:", err)
		os.Exit(1)
	}

	holder, engineChoices := resolveEngineSelection(cwd, projectCfg.Project.Engine)

	// Named environment profiles (runner.yaml's environment.profiles, PR3
	// schema) are resolved here: 0 or 1 profile auto-selects non-
	// interactively (spec: profile-picker-ui, "Single/no-profile fast
	// path" -- zero profiles resolves to the zero-value Profile, no
	// providers, no pipeline overhead). 2+ profiles seeds envProfileHolder
	// with the first profile as an interim default, but
	// ui.WithEnvironmentProfiles (below) shows the profile-picker screen
	// before Discovery ever runs, and the user's confirmed pick overwrites
	// this seed via envProfileHolder.SelectProfile (design: "profile
	// threading & picker UI"). A LoadProfiles failure (e.g. an unresolved
	// provider reference) blocks launch, matching the existing "Invalid
	// config blocks launch" contract for runner.yaml.
	envProfiles, err := environment.LoadProfiles(projectCfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui:", err)
		os.Exit(1)
	}
	envHolder := &envProfileHolder{profiles: envProfiles, selected: resolveDefaultEnvProfile(envProfiles)}

	// The guided-DB-install pre-flight (spec: guided-db-install/Guided
	// Install Prompt) is computed against the non-interactive default
	// profile (envHolder's own interim seed, same one buildProviders would
	// use before any profile-picker pick lands) -- a nil dial defaults
	// dbinstall.Detect to a real net.Dialer. An empty result is the
	// overwhelming common case (environment.install absent/disabled, or no
	// tcp_wait provider configured) and leaves WithDBInstallPrompt a
	// complete no-op, matching every pre-3c-2 project exactly.
	dbInstallCommand := resolveDBInstallCommand(runtime.GOOS, envHolder.get(), projectCfg.Environment.Install, nil)

	model := ui.NewModel(projectDiscoverer{dir: cwd, holder: holder}, projectRunner{dir: cwd, holder: holder, envProfileHolder: envHolder}).
		WithStore(store).
		WithEnvironment(projectEnvironmentResolver{dir: cwd}).
		WithEngineChoices(engineChoices, holder).
		WithEnvironmentProfiles(envProfiles, envHolder).
		WithDBInstallPrompt(dbInstallCommand)
	if _, err := tea.NewProgram(model).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "django-test-tui:", err)
		os.Exit(1)
	}
}
