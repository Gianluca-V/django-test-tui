// Package config holds YAML load and schema validation for runner.yaml
// plus the optional untracked personal config file (ProjectConfig,
// ParseProjectConfig, LoadProjectConfig, MergePersonal,
// LoadWithPersonal). This is the Phase-1 minimal slice: only project
// path, Django settings module, and interpreter overrides -- not the
// full Phase-3 profile/provider schema. Parsing uses yaml.v3 in strict
// (KnownFields) mode so a misspelled field fails fast with an actionable
// error rather than being silently ignored, matching the config-schema
// spec's "Invalid config blocks launch" requirement.
package config
