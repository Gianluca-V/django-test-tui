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

// TestParseProjectConfig_ValidEnvironmentInstall covers the additive
// environment.install schema (spec: config-schema/Guided-Install Config):
// enabled + engine parse into EnvironmentConfig.Install.
func TestParseProjectConfig_ValidEnvironmentInstall(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-environment-install.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}

	if !cfg.Environment.Install.Enabled {
		t.Error("Environment.Install.Enabled = false, want true")
	}
	if cfg.Environment.Install.Engine != "postgres" {
		t.Errorf("Environment.Install.Engine = %q, want %q", cfg.Environment.Install.Engine, "postgres")
	}
}

// TestParseProjectConfig_AbsentInstallBlock_DefaultsDisabled is the
// backward-compatibility guard (spec: config-schema/Guided-Install Config,
// "Backward compatibility"): a runner.yaml with no environment.install
// block at all must parse to the zero value -- Enabled=false, no prompts,
// identical to pre-3c-2 behavior.
func TestParseProjectConfig_AbsentInstallBlock_DefaultsDisabled(t *testing.T) {
	cfg, err := ParseProjectConfig(readTestdata(t, "valid-environment-full.yaml"))
	if err != nil {
		t.Fatalf("ParseProjectConfig() error = %v", err)
	}

	if cfg.Environment.Install.Enabled {
		t.Error("Environment.Install.Enabled = true with no install block present, want false (default disabled)")
	}
	if cfg.Environment.Install.Engine != "" {
		t.Errorf("Environment.Install.Engine = %q with no install block present, want empty", cfg.Environment.Install.Engine)
	}
}

// TestEnvironmentConfig_Validate_Install covers InstallConfig's own
// validation invariants, invoked through EnvironmentConfig.Validate: a
// disabled (or absent) block is always valid regardless of Engine content;
// an enabled block requires a known Engine value.
func TestEnvironmentConfig_Validate_Install(t *testing.T) {
	tests := []struct {
		name    string
		install InstallConfig
		wantErr bool
		errSub  string
	}{
		{name: "disabled zero value is valid", install: InstallConfig{}, wantErr: false},
		{name: "enabled postgres is valid", install: InstallConfig{Enabled: true, Engine: "postgres"}, wantErr: false},
		{name: "enabled mysql is valid", install: InstallConfig{Enabled: true, Engine: "mysql"}, wantErr: false},
		{name: "enabled with blank engine rejected", install: InstallConfig{Enabled: true, Engine: ""}, wantErr: true, errSub: "engine"},
		{name: "enabled with unknown engine rejected", install: InstallConfig{Enabled: true, Engine: "sqlite"}, wantErr: true, errSub: "engine"},
		{name: "disabled with unknown engine is still valid (ignored)", install: InstallConfig{Enabled: false, Engine: "sqlite"}, wantErr: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := EnvironmentConfig{Install: tt.install}
			err := cfg.Validate()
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

// TestParseProjectConfig_InvalidEnvironmentInstall_BadOrMissingEngine
// covers ParseProjectConfig's strict-validation-on-load path (spec:
// config-schema, "Strict validation") for the install block specifically.
func TestParseProjectConfig_InvalidEnvironmentInstall_BadOrMissingEngine(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
	}{
		{name: "unknown engine", fixture: "invalid-environment-install-bad-engine.yaml"},
		{name: "missing engine while enabled", fixture: "invalid-environment-install-missing-engine.yaml"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseProjectConfig(readTestdata(t, tt.fixture))
			if err == nil {
				t.Fatal("ParseProjectConfig() error = nil, want error")
			}
			if !strings.Contains(err.Error(), "engine") {
				t.Errorf("error = %v, want it to mention %q", err, "engine")
			}
		})
	}
}
