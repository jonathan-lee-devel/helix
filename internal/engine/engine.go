package engine

import (
	"context"
	"time"

	"helix/internal/config"
	"helix/internal/dag"
	"helix/internal/jenkins"
)

// DefaultPollInterval is used when the config does not set one.
const DefaultPollInterval = 10 * time.Second

// RunOptions carries the optional journaling and resume state for a run.
type RunOptions struct {
	Observer Observer              // notified on every transition; may be nil
	Seed     map[string]NodeResult // already-finished nodes from a prior journal
	Resume   map[string]Recovery   // in-flight nodes to reconnect, not re-trigger
}

// Run builds the DAG from cfg, executes it against the Jenkins client, and
// returns the final per-node state. The caller owns ctx (timeout, Ctrl-C).
func Run(ctx context.Context, cfg *config.Config, client *jenkins.Client, opts RunOptions) (*RunState, error) {
	g, err := dag.Build(cfg.Pipelines)
	if err != nil {
		return nil, err
	}
	runner := &JenkinsRunner{
		Client:       client,
		PollInterval: cfg.Defaults.PollInterval.OrDefault(DefaultPollInterval),
	}
	sched := NewScheduler(g, runner, ScheduleOptions{
		Concurrency: cfg.Concurrency,
		Policy:      cfg.FailurePolicy(),
		Observer:    opts.Observer,
		Seed:        opts.Seed,
		Resume:      opts.Resume,
	})
	return sched.Run(ctx), nil
}

// Succeeded reports whether every node in the run reached StateSucceeded.
func Succeeded(rs *RunState) bool {
	for _, nr := range rs.Snapshot() {
		if nr.State != StateSucceeded {
			return false
		}
	}
	return true
}
