package main

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/gianluca-v/django-test-tui/internal/config"
	"github.com/gianluca-v/django-test-tui/internal/environment"
)

// fakeDetectConn mirrors internal/dbinstall's own fakeConn double.
type fakeDetectConn struct{ net.Conn }

func (fakeDetectConn) Close() error { return nil }

func alwaysReachableDialer(ctx context.Context, network, address string) (net.Conn, error) {
	return fakeDetectConn{}, nil
}

func alwaysUnreachableDialer(ctx context.Context, network, address string) (net.Conn, error) {
	return nil, errors.New("connection refused")
}

// profileWithTCPWait is a resolved environment.Profile that only waits for
// an externally-provided database -- the profile shape the guided-install
// pre-flight is actually for: nothing in the profile will start a DB, so an
// unreachable port genuinely means "no database on this machine".
func profileWithTCPWait(host string, port int) environment.Profile {
	return environment.Profile{
		Name: "dev",
		Providers: []config.ProviderSpec{
			{Name: "wait-db", Type: "tcp_wait", Host: host, Port: port},
		},
	}
}

// profileWithComposeAndTCPWait is the containerized counterpart: the
// profile brings its own database up via Compose before the tcp_wait runs.
func profileWithComposeAndTCPWait(host string, port int) environment.Profile {
	return environment.Profile{
		Name: "docker",
		Providers: []config.ProviderSpec{
			{Name: "db", Type: "compose", ComposeFile: "docker-compose.yml"},
			{Name: "wait-db", Type: "tcp_wait", Host: host, Port: port},
		},
	}
}

// TestTCPWaitTarget_FindsHostPort_FromProfileProviders covers the
// design's reuse decision: the guided-install pre-flight's detection
// target comes from the profile's own tcp_wait provider spec, not a
// duplicated config field.
func TestTCPWaitTarget_FindsHostPort_FromProfileProviders(t *testing.T) {
	profile := profileWithTCPWait("localhost", 5432)

	host, port, ok := tcpWaitTarget(profile)
	if !ok {
		t.Fatal("tcpWaitTarget() ok = false, want true")
	}
	if host != "localhost" || port != 5432 {
		t.Errorf("tcpWaitTarget() = (%q, %d), want (%q, %d)", host, port, "localhost", 5432)
	}
}

// TestTCPWaitTarget_NoTCPWaitProvider_ReturnsNotOK covers a profile with
// no tcp_wait provider at all -- resolveDBInstallCommand must not prompt
// when there is no known detection target.
func TestTCPWaitTarget_NoTCPWaitProvider_ReturnsNotOK(t *testing.T) {
	profile := environment.Profile{
		Name: "dev",
		Providers: []config.ProviderSpec{
			{Name: "migrate", Type: "command", Setup: "python manage.py migrate"},
		},
	}

	if _, _, ok := tcpWaitTarget(profile); ok {
		t.Error("tcpWaitTarget() ok = true, want false when no tcp_wait provider is configured")
	}
}

// TestResolveDBInstallCommand_Disabled_ReturnsEmpty covers the flag-off
// path (spec: guided-db-install/Guided Install Prompt, "Flag off -- no
// prompt"): Install.Enabled=false must never even attempt detection.
func TestResolveDBInstallCommand_Disabled_ReturnsEmpty(t *testing.T) {
	profile := profileWithTCPWait("localhost", 5432)
	install := config.InstallConfig{Enabled: false, Engine: "postgres"}

	got := resolveDBInstallCommand("linux", profile, install, alwaysUnreachableDialer)
	if got != "" {
		t.Errorf("resolveDBInstallCommand() = %q, want empty when Install.Enabled is false", got)
	}
}

// TestResolveDBInstallCommand_Enabled_DBReachable_ReturnsEmpty covers "DB
// present -- no prompt" (spec: guided-db-install/Detect DB Availability).
func TestResolveDBInstallCommand_Enabled_DBReachable_ReturnsEmpty(t *testing.T) {
	profile := profileWithTCPWait("localhost", 5432)
	install := config.InstallConfig{Enabled: true, Engine: "postgres"}

	got := resolveDBInstallCommand("linux", profile, install, alwaysReachableDialer)
	if got != "" {
		t.Errorf("resolveDBInstallCommand() = %q, want empty when the DB is already reachable", got)
	}
}

// TestResolveDBInstallCommand_Enabled_DBAbsent_ReturnsExactCommand covers
// the prompt path (spec: "Absent + flag on -- confirm then correct command
// per OS"): the exact per-OS command for the configured engine.
func TestResolveDBInstallCommand_Enabled_DBAbsent_ReturnsExactCommand(t *testing.T) {
	profile := profileWithTCPWait("localhost", 5432)
	install := config.InstallConfig{Enabled: true, Engine: "postgres"}

	got := resolveDBInstallCommand("linux", profile, install, alwaysUnreachableDialer)
	want := "sudo apt-get install -y postgresql"
	if got != want {
		t.Errorf("resolveDBInstallCommand() = %q, want %q", got, want)
	}
}

// TestResolveDBInstallCommand_ComposeProfile_DBAbsent_ReturnsEmpty covers
// the containerized profile: the DB is unreachable at pre-flight time
// precisely BECAUSE the compose provider has not run yet, so offering to
// install a local server is wrong -- the user already chose Docker, and the
// profile is about to start the database itself.
func TestResolveDBInstallCommand_ComposeProfile_DBAbsent_ReturnsEmpty(t *testing.T) {
	profile := profileWithComposeAndTCPWait("localhost", 5432)
	install := config.InstallConfig{Enabled: true, Engine: "postgres"}

	got := resolveDBInstallCommand("linux", profile, install, alwaysUnreachableDialer)
	if got != "" {
		t.Errorf("resolveDBInstallCommand() = %q, want empty when the profile provisions its own DB via compose", got)
	}
}

// TestProvisionsOwnDatabase_DistinguishesComposeProfiles pins the predicate
// itself: only a compose provider counts as "this profile starts its own
// database" -- a command/script provider might do anything, so it must not
// suppress the prompt.
func TestProvisionsOwnDatabase_DistinguishesComposeProfiles(t *testing.T) {
	if !provisionsOwnDatabase(profileWithComposeAndTCPWait("localhost", 5432)) {
		t.Error("provisionsOwnDatabase() = false for a compose profile, want true")
	}
	if provisionsOwnDatabase(profileWithTCPWait("localhost", 5432)) {
		t.Error("provisionsOwnDatabase() = true for a tcp_wait-only profile, want false")
	}
	migrateOnly := environment.Profile{
		Name:      "dev",
		Providers: []config.ProviderSpec{{Name: "migrate", Type: "command", Setup: "python manage.py migrate"}},
	}
	if provisionsOwnDatabase(migrateOnly) {
		t.Error("provisionsOwnDatabase() = true for a command-only profile, want false")
	}
}

// TestResolveDBInstallCommand_NoTCPWaitTarget_ReturnsEmpty covers the
// defensive miss: Install.Enabled but the profile has no tcp_wait
// provider to detect against -- never guesses, never prompts.
func TestResolveDBInstallCommand_NoTCPWaitTarget_ReturnsEmpty(t *testing.T) {
	profile := environment.Profile{Name: "dev"}
	install := config.InstallConfig{Enabled: true, Engine: "postgres"}

	got := resolveDBInstallCommand("linux", profile, install, alwaysUnreachableDialer)
	if got != "" {
		t.Errorf("resolveDBInstallCommand() = %q, want empty when the profile has no tcp_wait provider", got)
	}
}
