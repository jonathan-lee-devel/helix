package config

import (
	"fmt"
	"strings"
)

// Validate performs static checks that do not require talking to Jenkins:
// required fields, unique pipeline ids, resolvable needs, and a known failure
// policy. Cycle detection lives in internal/dag, which operates on the same
// pipelines.
func (c *Config) Validate() error {
	var errs []string

	if c.Jenkins.URL == "" {
		errs = append(errs, "jenkins.url is required")
	}
	if c.Concurrency < 0 {
		errs = append(errs, "concurrency must not be negative")
	}
	switch c.Defaults.OnFailure {
	case "", OnFailureSkipDependents, OnFailureAbort, OnFailureContinue:
	default:
		errs = append(errs, fmt.Sprintf("defaults.on_failure %q is not one of %s, %s, %s",
			c.Defaults.OnFailure, OnFailureSkipDependents, OnFailureAbort, OnFailureContinue))
	}
	if len(c.Pipelines) == 0 {
		errs = append(errs, "at least one pipeline is required")
	}

	for i, n := range c.Notify {
		where := fmt.Sprintf("notify[%d]", i)
		if n.Type != NotifyWebhook {
			errs = append(errs, fmt.Sprintf("%s: type %q is not supported (only %q)", where, n.Type, NotifyWebhook))
		}
		if n.URLEnv == "" {
			errs = append(errs, where+": url_env is required")
		}
		for _, ev := range n.On {
			switch ev {
			case NotifyOnComplete, NotifyOnSuccess, NotifyOnFailure:
			default:
				errs = append(errs, fmt.Sprintf("%s: on value %q is not one of %s, %s, %s",
					where, ev, NotifyOnComplete, NotifyOnSuccess, NotifyOnFailure))
			}
		}
	}

	ids := make(map[string]bool, len(c.Pipelines))
	for i, p := range c.Pipelines {
		where := fmt.Sprintf("pipelines[%d]", i)
		if p.ID == "" {
			errs = append(errs, where+": id is required")
		} else {
			if ids[p.ID] {
				errs = append(errs, fmt.Sprintf("duplicate pipeline id %q", p.ID))
			}
			ids[p.ID] = true
		}
		if p.Job == "" {
			errs = append(errs, fmt.Sprintf("%s (%s): job is required", where, p.ID))
		}
	}
	// needs must reference known ids; check after collecting all ids.
	for _, p := range c.Pipelines {
		for _, n := range p.Needs {
			if !ids[n] {
				errs = append(errs, fmt.Sprintf("pipeline %q needs unknown pipeline %q", p.ID, n))
			}
			if n == p.ID {
				errs = append(errs, fmt.Sprintf("pipeline %q needs itself", p.ID))
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("invalid config:\n  - %s", strings.Join(errs, "\n  - "))
	}
	return nil
}

// FailurePolicy returns the effective on_failure value, applying the default.
func (c *Config) FailurePolicy() string {
	if c.Defaults.OnFailure == "" {
		return OnFailureSkipDependents
	}
	return c.Defaults.OnFailure
}
