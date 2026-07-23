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

// TestParseProjectConfig_RejectsUnknownProviderType proves a genuinely
// unknown provider type is rejected. The fixture uses "bogus" (design:
// "Negative fixture flipped from type: docker to type: bogus... decouples
// the negative test from any future type: docker"), not "docker" -- this
// slice does not implement a single-container "docker" provider type.
func TestParseProjectConfig_RejectsUnknownProviderType(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-unknown-provider-type.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for unknown provider type \"bogus\"")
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

// TestParseProjectConfig_ValidComposeProfile covers the additive
// type: compose provider (spec: config-schema, "compose type is
// accepted"): a full compose ProviderSpec with a service subset, project
// name, and wait/down timeouts parses and validates successfully.
func TestParseProjectConfig_ValidComposeProfile(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-environment-compose.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if len(cfg.Environment.Providers) != 1 {
		t.Fatalf("len(Environment.Providers) = %d, want 1", len(cfg.Environment.Providers))
	}

	db := cfg.Environment.Providers[0]
	if db.Name != "db" || db.Type != "compose" {
		t.Errorf("providers[0] = %+v, want name=db type=compose", db)
	}
	if db.ComposeFile != "docker-compose.yml" {
		t.Errorf("ComposeFile = %q, want %q", db.ComposeFile, "docker-compose.yml")
	}
	if db.Project != "myproj" {
		t.Errorf("Project = %q, want %q", db.Project, "myproj")
	}
	wantServices := []string{"web", "redis"}
	if len(db.Services) != len(wantServices) {
		t.Fatalf("len(Services) = %d, want %d", len(db.Services), len(wantServices))
	}
	for i, s := range wantServices {
		if db.Services[i] != s {
			t.Errorf("Services[%d] = %q, want %q", i, db.Services[i], s)
		}
	}
	if db.WaitTimeout != "60s" {
		t.Errorf("WaitTimeout = %q, want %q", db.WaitTimeout, "60s")
	}
	if db.DownTimeout != "20s" {
		t.Errorf("DownTimeout = %q, want %q", db.DownTimeout, "20s")
	}
}

// TestParseProjectConfig_ValidTCPWaitAndEnvProfile covers the additive
// tcp_wait provider type and ProfileSpec.Env field (spec: config-schema,
// "tcp_wait Provider Type", "Profile Env Field"): a profile combining a
// compose provider, a tcp_wait provider, and a static Env entry parses and
// validates successfully.
func TestParseProjectConfig_ValidTCPWaitAndEnvProfile(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-environment-tcpwait-env.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if len(cfg.Environment.Providers) != 2 {
		t.Fatalf("len(Environment.Providers) = %d, want 2", len(cfg.Environment.Providers))
	}

	wait := cfg.Environment.Providers[1]
	if wait.Name != "wait-db" || wait.Type != "tcp_wait" {
		t.Errorf("providers[1] = %+v, want name=wait-db type=tcp_wait", wait)
	}
	if wait.Host != "localhost" {
		t.Errorf("Host = %q, want %q", wait.Host, "localhost")
	}
	if wait.Port != 5432 {
		t.Errorf("Port = %d, want 5432", wait.Port)
	}
	if wait.WaitTimeout != "30s" {
		t.Errorf("WaitTimeout = %q, want %q", wait.WaitTimeout, "30s")
	}
	if wait.Interval != "500ms" {
		t.Errorf("Interval = %q, want %q", wait.Interval, "500ms")
	}

	if len(cfg.Environment.Profiles) != 1 {
		t.Fatalf("len(Environment.Profiles) = %d, want 1", len(cfg.Environment.Profiles))
	}
	profile := cfg.Environment.Profiles[0]
	if len(profile.Env) != 1 || profile.Env[0] != "DATABASE_URL=postgres://postgres:postgres@localhost:5432/testdb" {
		t.Errorf("profile.Env = %v, want [DATABASE_URL=postgres://postgres:postgres@localhost:5432/testdb]", profile.Env)
	}
}

// TestParseProjectConfig_ValidEnvironmentFull_ProfileEnvAbsentIsNil
// triangulates the additive non-regression contract for ProfileSpec.Env:
// a profile with no `env` key parses to a nil slice, not an empty one that
// would flow through as a spurious (but harmless) merge.
func TestParseProjectConfig_ValidEnvironmentFull_ProfileEnvAbsentIsNil(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-environment-full.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}
	if cfg.Environment.Profiles[0].Env != nil {
		t.Errorf("profile.Env = %v, want nil (absent env key)", cfg.Environment.Profiles[0].Env)
	}
}

// TestParseProjectConfig_RejectsTCPWaitMissingPort proves tcp_wait requires
// a positive port (spec: config-schema, "Missing port rejected").
func TestParseProjectConfig_RejectsTCPWaitMissingPort(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-tcpwait-missing-port.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for missing tcp_wait port")
	}
	if !strings.Contains(err.Error(), "port") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}

// TestParseProjectConfig_RejectsTCPWaitMissingHost proves tcp_wait requires
// a non-blank host.
func TestParseProjectConfig_RejectsTCPWaitMissingHost(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-tcpwait-missing-host.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for missing tcp_wait host")
	}
	if !strings.Contains(err.Error(), "host") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}

// TestParseProjectConfig_RejectsTCPWaitBadInterval proves a malformed
// interval duration is rejected.
func TestParseProjectConfig_RejectsTCPWaitBadInterval(t *testing.T) {
	_, err := ParseProjectConfig(readTestdata(t, "invalid-environment-tcpwait-bad-interval.yaml"))
	if err == nil {
		t.Fatal("ParseProjectConfig() error = nil, want error for unparseable tcp_wait interval")
	}
	if !strings.Contains(err.Error(), "interval") {
		t.Errorf("error = %v, want it to name the offending field", err)
	}
}

// TestProviderSpec_Validate_TCPWait table-drives ProviderSpec.Validate's
// tcp_wait-specific rules (spec: config-schema, "tcp_wait Provider Type"):
// host and a positive port are required, and interval must be a
// well-formed duration when set.
func TestProviderSpec_Validate_TCPWait(t *testing.T) {
	tests := []struct {
		name    string
		spec    ProviderSpec
		wantErr bool
		errSub  string
	}{
		{
			name: "valid minimal tcp_wait",
			spec: ProviderSpec{Name: "wait-db", Type: "tcp_wait", Host: "localhost", Port: 5432},
		},
		{
			name: "valid full tcp_wait",
			spec: ProviderSpec{Name: "wait-db", Type: "tcp_wait", Host: "localhost", Port: 5432, WaitTimeout: "30s", Interval: "500ms"},
		},
		{
			name:    "missing host",
			spec:    ProviderSpec{Name: "wait-db", Type: "tcp_wait", Port: 5432},
			wantErr: true,
			errSub:  "host",
		},
		{
			name:    "missing port",
			spec:    ProviderSpec{Name: "wait-db", Type: "tcp_wait", Host: "localhost"},
			wantErr: true,
			errSub:  "port",
		},
		{
			name:    "zero port",
			spec:    ProviderSpec{Name: "wait-db", Type: "tcp_wait", Host: "localhost", Port: 0},
			wantErr: true,
			errSub:  "port",
		},
		{
			name:    "negative port",
			spec:    ProviderSpec{Name: "wait-db", Type: "tcp_wait", Host: "localhost", Port: -1},
			wantErr: true,
			errSub:  "port",
		},
		{
			name:    "bad interval",
			spec:    ProviderSpec{Name: "wait-db", Type: "tcp_wait", Host: "localhost", Port: 5432, Interval: "not-a-duration"},
			wantErr: true,
			errSub:  "interval",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.spec.Validate()
			if tt.wantErr {
				if err == nil {
					t.Fatal("Validate() error = nil, want error")
				}
				if !strings.Contains(err.Error(), tt.errSub) {
					t.Errorf("error = %v, want it to mention %q", err, tt.errSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() error = %v, want nil", err)
			}
		})
	}
}

// TestProviderSpec_Validate_Compose table-drives ProviderSpec.Validate's
// compose-specific rules (spec: config-schema): compose_file is required,
// and wait_timeout/down_timeout must be well-formed durations when set.
func TestProviderSpec_Validate_Compose(t *testing.T) {
	tests := []struct {
		name    string
		spec    ProviderSpec
		wantErr bool
		errSub  string
	}{
		{
			name: "valid minimal compose",
			spec: ProviderSpec{Name: "db", Type: "compose", ComposeFile: "docker-compose.yml"},
		},
		{
			name: "valid full compose",
			spec: ProviderSpec{
				Name:        "db",
				Type:        "compose",
				ComposeFile: "docker-compose.yml",
				Services:    []string{"web", "redis"},
				Project:     "myproj",
				WaitTimeout: "60s",
				DownTimeout: "20s",
			},
		},
		{
			name:    "missing compose_file",
			spec:    ProviderSpec{Name: "db", Type: "compose"},
			wantErr: true,
			errSub:  "compose_file",
		},
		{
			name:    "bad wait_timeout",
			spec:    ProviderSpec{Name: "db", Type: "compose", ComposeFile: "docker-compose.yml", WaitTimeout: "not-a-duration"},
			wantErr: true,
			errSub:  "wait_timeout",
		},
		{
			name:    "bad down_timeout",
			spec:    ProviderSpec{Name: "db", Type: "compose", ComposeFile: "docker-compose.yml", DownTimeout: "not-a-duration"},
			wantErr: true,
			errSub:  "down_timeout",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.spec.Validate()
			if tt.wantErr {
				if err == nil {
					t.Fatal("Validate() error = nil, want error")
				}
				if !strings.Contains(err.Error(), tt.errSub) {
					t.Errorf("error = %v, want it to mention %q", err, tt.errSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() error = %v, want nil", err)
			}
		})
	}
}
