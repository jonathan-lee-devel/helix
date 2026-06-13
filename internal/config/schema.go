// Package config defines the helix YAML schema and loads it into typed structs.
package config

import (
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is a parsed helix orchestration file.
type Config struct {
	Version     int        `yaml:"version"`
	Name        string     `yaml:"name"`
	Jenkins     Jenkins    `yaml:"jenkins"`
	Concurrency int        `yaml:"concurrency"`
	Defaults    Defaults   `yaml:"defaults"`
	Notify      []Notify   `yaml:"notify"`
	Pipelines   []Pipeline `yaml:"pipelines"`
}

// Notify configures a completion notification. Secrets (the destination URL)
// come from the environment, not the file.
type Notify struct {
	// Type is the notifier kind. Only "webhook" is supported in v1.
	Type string `yaml:"type"`
	// URLEnv names the environment variable holding the destination URL.
	URLEnv string `yaml:"url_env"`
	// On lists when to fire: "complete" (always), "success", and/or "failure".
	On []string `yaml:"on"`
}

// Notifier types and trigger events.
const (
	NotifyWebhook = "webhook"

	NotifyOnComplete = "complete"
	NotifyOnSuccess  = "success"
	NotifyOnFailure  = "failure"
)

// Defaults are run-wide settings applied to every pipeline.
type Defaults struct {
	PollInterval Duration `yaml:"poll_interval"`
	Timeout      Duration `yaml:"timeout"`
	OnFailure    string   `yaml:"on_failure"`
}

// Failure-policy values for Defaults.OnFailure.
const (
	// OnFailureSkipDependents skips the transitive dependents of a failed
	// pipeline but lets independent branches continue. This is the default.
	OnFailureSkipDependents = "skip-dependents"
	// OnFailureAbort stops dispatching new pipelines after the first failure.
	OnFailureAbort = "abort-run"
	// OnFailureContinue treats needs as ordering only: a dependent runs once all
	// its needs are finished, regardless of whether they succeeded.
	OnFailureContinue = "continue"
)

// Duration is a time.Duration that unmarshals from a YAML string like "10s".
type Duration time.Duration

// UnmarshalYAML parses a Go duration string.
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return fmt.Errorf("duration must be a string like \"10s\": %w", err)
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

// OrDefault returns d as a time.Duration, or def if d is unset (zero).
func (d Duration) OrDefault(def time.Duration) time.Duration {
	if d == 0 {
		return def
	}
	return time.Duration(d)
}

// Jenkins holds the connection target. Credentials are never read from the
// file; they come from the environment (HELIX_JENKINS_USER / _TOKEN).
type Jenkins struct {
	URL string `yaml:"url"`
}

// Pipeline is a single Jenkins job to trigger as part of a run.
type Pipeline struct {
	// ID is the unique handle for this pipeline within the run, referenced by
	// other pipelines' Needs.
	ID string `yaml:"id"`
	// Job is the Jenkins job path, e.g. "services/auth/build". Folder segments
	// are split into Jenkins "/job/<seg>" path components at trigger time.
	Job string `yaml:"job"`
	// Params are trigger-time build parameters passed to Jenkins as-is.
	Params map[string]string `yaml:"params"`
	// Prompt lists parameter names to resolve at run start: the value from
	// Params is used if present, otherwise the operator is prompted (see
	// internal/inputs). This is the YAML-or-prompt fallback.
	Prompt []string `yaml:"prompt"`
	// Needs lists pipeline IDs that must succeed before this one is triggered.
	Needs []string `yaml:"needs"`
}
