package config

import (
	"strings"
	"testing"
)

// TestParseProjectConfig_ValidEnvironmentFull covers the additive
// environment{profiles,providers} schema v2 (spec: config-schema, "Profile
// parses with ordered providers"): a full profile referencing every
// provider type (command, script, noop) in order.
func TestParseProjectConfig_ValidEnvironmentFull(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-environment-full.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}

	if len(cfg.Environment.Providers) != 3 {
		t.Fatalf("len(Environment.Providers) = %d, want 3", len(cfg.Environment.Providers))
	}
	if len(cfg.Environment.Profiles) != 1 {
		t.Fatalf("len(Environment.Profiles) = %d, want 1", len(cfg.Environment.Profiles))
	}

	profile := cfg.Environment.Profiles[0]
	if profile.Name != "dev" {
		t.Errorf("profile.Name = %q, want %q", profile.Name, "dev")
	}
	wantOrder := []string{"migrate", "seed", "noop-step"}
	if len(profile.Providers) != len(wantOrder) {
		t.Fatalf("len(profile.Providers) = %d, want %d", len(profile.Providers), len(wantOrder))
	}
	for i, name := range wantOrder {
		if profile.Providers[i] != name {
			t.Errorf("profile.Providers[%d] = %q, want %q", i, profile.Providers[i], name)
		}
	}

	migrate := cfg.Environment.Providers[0]
	if migrate.Name != "migrate" || migrate.Type != "command" {
		t.Errorf("providers[0] = %+v, want name=migrate type=command", migrate)
	}
	if migrate.Setup != "python manage.py migrate" {
		t.Errorf("migrate.Setup = %q", migrate.Setup)
	}
	if migrate.Timeout != "30s" {
		t.Errorf("migrate.Timeout = %q, want %q", migrate.Timeout, "30s")
	}

	seed := cfg.Environment.Providers[1]
	if seed.Type != "script" || seed.Kind != "bash" {
		t.Errorf("providers[1] = %+v, want type=script kind=bash", seed)
	}

	noop := cfg.Environment.Providers[2]
	if noop.Type != "noop" {
		t.Errorf("providers[2] = %+v, want type=noop", noop)
	}
}

// TestParseProjectConfig_AbsentEnvironmentBlockIsZeroValue proves the
// additive contract: no `environment` key parses to a zero-value
// EnvironmentConfig, matching current (Phase-1/2) behavior exactly (spec:
// Non-Regression, "Legacy project unaffected").
func TestParseProjectConfig_AbsentEnvironmentBlockIsZeroValue(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-environment-absent.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if len(cfg.Environment.Profiles) != 0 || len(cfg.Environment.Providers) != 0 {
		t.Errorf("Environment = %+v, want zero-value", cfg.Environment)
	}
}

// TestParseProjectConfig_EmptyContentEnvironmentIsZeroValue triangulates
// the absent-block case against a fully empty runner.yaml.
func TestParseProjectConfig_EmptyContentEnvironmentIsZeroValue(t *testing.T) {
	cfg, err := ParseProjectConfig([]byte(""))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if len(cfg.Environment.Profiles) != 0 || len(cfg.Environment.Providers) != 0 {
		t.Errorf("Environment = %+v, want zero-value", cfg.Environment)
	}
}

func TestParseProjectConfig_RejectsUnknownProviderType(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-unknown-provider-type.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for unknown provider type \"docker\"")
	}
	if !strings.Contains(err.Error(), "type") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}

func TestParseProjectConfig_RejectsMissingSetupForCommandProvider(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-missing-setup.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for missing setup")
	}
	if !strings.Contains(err.Error(), "setup") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}

func TestParseProjectConfig_RejectsUnreferencedProviderInProfile(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-unreferenced-provider.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want referential-integrity error for profile referencing unknown provider \"seed\"")
	}
	if !strings.Contains(err.Error(), "seed") {
		t.Errorf("error = %v, want it to name the offending provider", err)
	}
}

// TestParseProjectConfig_RejectsUnknownFieldInEnvironmentBlock proves
// KnownFields(true) strict mode extends into the nested environment block,
// not just the top-level struct (spec: config-schema, "Strict validation").
func TestParseProjectConfig_RejectsUnknownFieldInEnvironmentBlock(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-unknown-field.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for unknown field \"foo\" in provider spec")
	}
}

func TestParseProjectConfig_RejectsDuplicateProviderName(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-duplicate-provider-name.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for duplicate provider name \"migrate\"")
	}
	if !strings.Contains(err.Error(), "migrate") {
		t.Errorf("error = %v, want it to name the offending provider", err)
	}
}

func TestParseProjectConfig_RejectsBadTimeoutFormat(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-bad-timeout.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for unparseable timeout")
	}
	if !strings.Contains(err.Error(), "timeout") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}

func TestParseProjectConfig_RejectsBadScriptKind(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-bad-script-kind.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for unknown script kind \"ruby\"")
	}
	if !strings.Contains(err.Error(), "kind") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}
