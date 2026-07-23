package config

import (
	"testing"
	"time"

	"github.com/gianluca-v/django-test-tui/internal/orchestration"
)

// TestBuildProviders_OrdersAndTypesMatchProfile proves the spec-to-
// Provider factory mapping (tasks: PR3, "config->providers builder
// produces correctly-typed orchestration providers with fields
// threaded"): a profile's ordered provider-name list resolves to
// concretely-typed orchestration.Provider values, in profile order, with
// every field threaded through from the ProviderSpec.
func TestBuildProviders_OrdersAndTypesMatchProfile(t *testing.T) {
	specs := []ProviderSpec{
		{
			Name:     "migrate",
			Type:     "command",
			Setup:    "python manage.py migrate",
			Teardown: "python manage.py flush --noinput",
			Dir:      "/proj",
			Timeout:  "30s",
			Env:      []string{"DJANGO_ENV=test"},
		},
		{
			Name:  "seed",
			Type:  "script",
			Kind:  "bash",
			Setup: "scripts/seed.sh",
			Dir:   "/proj",
		},
		{
			Name: "noop-step",
			Type: "noop",
		},
	}
	profile := ProfileSpec{
		Name:      "dev",
		Providers: []string{"migrate", "seed", "noop-step"},
	}

	got, err := BuildProviders(profile, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3", len(got))
	}

	cmdProv, ok := got[0].(*orchestration.CommandProvider)
	if !ok {
		t.Fatalf("got[0] type = %T, want *orchestration.CommandProvider", got[0])
	}
	if cmdProv.Name() != "migrate" {
		t.Errorf("got[0].Name() = %q, want %q", cmdProv.Name(), "migrate")
	}
	if cmdProv.SetupCmd != "python manage.py migrate" {
		t.Errorf("SetupCmd = %q", cmdProv.SetupCmd)
	}
	if cmdProv.TeardownCmd != "python manage.py flush --noinput" {
		t.Errorf("TeardownCmd = %q", cmdProv.TeardownCmd)
	}
	if cmdProv.Dir != "/proj" {
		t.Errorf("Dir = %q, want %q", cmdProv.Dir, "/proj")
	}
	if cmdProv.Timeout != 30*time.Second {
		t.Errorf("Timeout = %v, want 30s", cmdProv.Timeout)
	}
	if len(cmdProv.Env) != 1 || cmdProv.Env[0] != "DJANGO_ENV=test" {
		t.Errorf("Env = %v, want [DJANGO_ENV=test]", cmdProv.Env)
	}

	scriptProv, ok := got[1].(*orchestration.ScriptProvider)
	if !ok {
		t.Fatalf("got[1] type = %T, want *orchestration.ScriptProvider", got[1])
	}
	if scriptProv.Name() != "seed" {
		t.Errorf("got[1].Name() = %q, want %q", scriptProv.Name(), "seed")
	}
	if scriptProv.SetupScript != "scripts/seed.sh" {
		t.Errorf("SetupScript = %q", scriptProv.SetupScript)
	}
	if scriptProv.Kind != orchestration.ScriptKindBash {
		t.Errorf("Kind = %q, want %q", scriptProv.Kind, orchestration.ScriptKindBash)
	}

	noopProv, ok := got[2].(*orchestration.NoopProvider)
	if !ok {
		t.Fatalf("got[2] type = %T, want *orchestration.NoopProvider", got[2])
	}
	if noopProv.Name() != "noop-step" {
		t.Errorf("got[2].Name() = %q, want %q", noopProv.Name(), "noop-step")
	}
}

// TestBuildProviders_EmptyProfileReturnsNoProviders triangulates the
// zero-provider case (design: "when a profile has zero providers,
// cmd/runner returns runner.Spawn directly").
func TestBuildProviders_EmptyProfileReturnsNoProviders(t *testing.T) {
	got, err := BuildProviders(ProfileSpec{Name: "dev"}, nil)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	if len(got) != 0 {
		t.Errorf("len(got) = %d, want 0", len(got))
	}
}

// TestBuildProviders_UnresolvedTimeoutIsZero triangulates a provider with
// no Timeout field set -- CommandProvider.Timeout must be the zero value
// (no timeout), not an error, since ProviderSpec.Timeout is optional.
func TestBuildProviders_UnresolvedTimeoutIsZero(t *testing.T) {
	specs := []ProviderSpec{
		{Name: "migrate", Type: "command", Setup: "python manage.py migrate"},
	}
	got, err := BuildProviders(ProfileSpec{Providers: []string{"migrate"}}, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	cmdProv := got[0].(*orchestration.CommandProvider)
	if cmdProv.Timeout != 0 {
		t.Errorf("Timeout = %v, want 0", cmdProv.Timeout)
	}
}

// TestBuildProviders_ComposeProviderFieldsThreaded proves the compose case
// in buildOneProvider (spec: "BuildProviders constructs a ComposeProvider"):
// a valid type: compose ProviderSpec produces an
// *orchestration.ComposeProvider with every field threaded through,
// including the wait/down timeout durations parsed from their string form.
func TestBuildProviders_ComposeProviderFieldsThreaded(t *testing.T) {
	specs := []ProviderSpec{
		{
			Name:        "db",
			Type:        "compose",
			ComposeFile: "docker-compose.yml",
			Project:     "myproj",
			Services:    []string{"web", "redis"},
			WaitTimeout: "60s",
			DownTimeout: "20s",
		},
	}
	profile := ProfileSpec{Name: "dev", Providers: []string{"db"}}

	got, err := BuildProviders(profile, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1", len(got))
	}

	composeProv, ok := got[0].(*orchestration.ComposeProvider)
	if !ok {
		t.Fatalf("got[0] type = %T, want *orchestration.ComposeProvider", got[0])
	}
	if composeProv.Name() != "db" {
		t.Errorf("Name() = %q, want %q", composeProv.Name(), "db")
	}
	if composeProv.ComposeFile != "docker-compose.yml" {
		t.Errorf("ComposeFile = %q, want %q", composeProv.ComposeFile, "docker-compose.yml")
	}
	if composeProv.Project != "myproj" {
		t.Errorf("Project = %q, want %q", composeProv.Project, "myproj")
	}
	if len(composeProv.Services) != 2 || composeProv.Services[0] != "web" || composeProv.Services[1] != "redis" {
		t.Errorf("Services = %v, want [web redis]", composeProv.Services)
	}
	if composeProv.WaitTimeout != 60*time.Second {
		t.Errorf("WaitTimeout = %v, want 60s", composeProv.WaitTimeout)
	}
	if composeProv.DownTimeout != 20*time.Second {
		t.Errorf("DownTimeout = %v, want 20s", composeProv.DownTimeout)
	}
}

// TestBuildProviders_ComposeProviderUnresolvedTimeoutsAreZero triangulates
// a minimal compose spec (no wait/down timeout set) -- the resulting
// ComposeProvider must have zero-value durations, letting ComposeProvider's
// own defaultWaitTimeout/defaultDownTimeout apply, not an error.
func TestBuildProviders_ComposeProviderUnresolvedTimeoutsAreZero(t *testing.T) {
	specs := []ProviderSpec{
		{Name: "db", Type: "compose", ComposeFile: "docker-compose.yml"},
	}
	got, err := BuildProviders(ProfileSpec{Providers: []string{"db"}}, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	composeProv := got[0].(*orchestration.ComposeProvider)
	if composeProv.WaitTimeout != 0 {
		t.Errorf("WaitTimeout = %v, want 0", composeProv.WaitTimeout)
	}
	if composeProv.DownTimeout != 0 {
		t.Errorf("DownTimeout = %v, want 0", composeProv.DownTimeout)
	}
}

// TestBuildProviders_NonComposeProfileUnaffected is the PR2 non-regression
// triangulation (spec: "No compose provider configured leaves 3a behavior
// unchanged"): a profile using only command/script/noop providers builds
// identically whether or not the compose case exists in buildOneProvider.
func TestBuildProviders_NonComposeProfileUnaffected(t *testing.T) {
	specs := []ProviderSpec{
		{Name: "migrate", Type: "command", Setup: "python manage.py migrate"},
		{Name: "seed", Type: "script", Kind: "bash", Setup: "scripts/seed.sh"},
		{Name: "noop-step", Type: "noop"},
	}
	profile := ProfileSpec{Name: "dev", Providers: []string{"migrate", "seed", "noop-step"}}

	got, err := BuildProviders(profile, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3", len(got))
	}
	if _, ok := got[0].(*orchestration.CommandProvider); !ok {
		t.Errorf("got[0] type = %T, want *orchestration.CommandProvider", got[0])
	}
	if _, ok := got[1].(*orchestration.ScriptProvider); !ok {
		t.Errorf("got[1] type = %T, want *orchestration.ScriptProvider", got[1])
	}
	if _, ok := got[2].(*orchestration.NoopProvider); !ok {
		t.Errorf("got[2] type = %T, want *orchestration.NoopProvider", got[2])
	}
}

// TestBuildProviders_TCPWaitProviderFieldsThreaded proves the tcp_wait case
// in buildOneProvider (spec: "Valid tcp_wait spec builds a provider"): a
// valid type: tcp_wait ProviderSpec produces an
// *orchestration.TCPWaitProvider with every field threaded through,
// including the wait-timeout/interval durations parsed from their string
// form.
func TestBuildProviders_TCPWaitProviderFieldsThreaded(t *testing.T) {
	specs := []ProviderSpec{
		{
			Name:        "wait-db",
			Type:        "tcp_wait",
			Host:        "localhost",
			Port:        5432,
			WaitTimeout: "30s",
			Interval:    "500ms",
		},
	}
	profile := ProfileSpec{Name: "dev", Providers: []string{"wait-db"}}

	got, err := BuildProviders(profile, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1", len(got))
	}

	waitProv, ok := got[0].(*orchestration.TCPWaitProvider)
	if !ok {
		t.Fatalf("got[0] type = %T, want *orchestration.TCPWaitProvider", got[0])
	}
	if waitProv.Name() != "wait-db" {
		t.Errorf("Name() = %q, want %q", waitProv.Name(), "wait-db")
	}
	if waitProv.Host != "localhost" {
		t.Errorf("Host = %q, want %q", waitProv.Host, "localhost")
	}
	if waitProv.Port != 5432 {
		t.Errorf("Port = %d, want 5432", waitProv.Port)
	}
	if waitProv.WaitTimeout != 30*time.Second {
		t.Errorf("WaitTimeout = %v, want 30s", waitProv.WaitTimeout)
	}
	if waitProv.Interval != 500*time.Millisecond {
		t.Errorf("Interval = %v, want 500ms", waitProv.Interval)
	}
}

// TestBuildProviders_TCPWaitUnresolvedDurationsAreZero triangulates a
// minimal tcp_wait spec (no wait_timeout/interval set) -- the resulting
// TCPWaitProvider must have zero-value durations, letting its own defaults
// apply, not an error.
func TestBuildProviders_TCPWaitUnresolvedDurationsAreZero(t *testing.T) {
	specs := []ProviderSpec{
		{Name: "wait-db", Type: "tcp_wait", Host: "localhost", Port: 5432},
	}
	got, err := BuildProviders(ProfileSpec{Providers: []string{"wait-db"}}, specs)
	if err != nil {
		t.Fatalf("BuildProviders() error = %v", err)
	}
	waitProv := got[0].(*orchestration.TCPWaitProvider)
	if waitProv.WaitTimeout != 0 {
		t.Errorf("WaitTimeout = %v, want 0", waitProv.WaitTimeout)
	}
	if waitProv.Interval != 0 {
		t.Errorf("Interval = %v, want 0", waitProv.Interval)
	}
}

// TestBuildProviders_UnknownProviderReferenceErrors proves BuildProviders
// itself fails fast on an unresolved reference, independent of
// EnvironmentConfig.Validate (defense in depth: callers that construct
// ProfileSpec/ProviderSpec values directly, bypassing YAML parsing, still
// get a safe error instead of a nil-pointer/panicking Provider).
func TestBuildProviders_UnknownProviderReferenceErrors(t *testing.T) {
	_, err := BuildProviders(ProfileSpec{Providers: []string{"missing"}}, nil)
	if err == nil {
		t.Fatal("BuildProviders() error = nil, want error for unresolved provider reference")
	}
}
