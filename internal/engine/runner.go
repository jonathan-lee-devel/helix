package engine

import (
	"context"
	"time"

	"helix/internal/config"
	"helix/internal/jenkins"
)

// Reporter lets a running pipeline publish progress as it advances through the
// Jenkins lifecycle. The scheduler supplies one per node; the journal (M3) will
// also observe these to persist idempotency keys.
type Reporter interface {
	// Queued reports that the build was triggered and is in the Jenkins queue.
	Queued(queueURL string)
	// Building reports that the queue item became a running build.
	Building(buildURL string)
}

// Outcome is a pipeline's terminal result.
type Outcome struct {
	State  NodeState // one of StateSucceeded / StateFailed / StateAborted
	Result string    // raw Jenkins result string, if any
	Err    error
}

// Runner executes a single pipeline to a terminal Outcome, reporting progress
// via r. It is the seam that lets the scheduler be tested without Jenkins.
type Runner interface {
	Run(ctx context.Context, p config.Pipeline, r Reporter) Outcome
}

// Recovery holds the idempotency keys for a pipeline that was already in flight
// when a previous run was interrupted. At least one URL is set.
type Recovery struct {
	QueueURL string // build was triggered but had not started yet
	BuildURL string // build had started
}

// ResumableRunner can reconnect to an in-flight build instead of triggering a
// new one, so a resumed run never re-POSTs a job that is already running.
type ResumableRunner interface {
	Runner
	Reconnect(ctx context.Context, p config.Pipeline, rec Recovery, r Reporter) Outcome
}

// JenkinsRunner is the production Runner: trigger -> wait for build -> wait for
// result against a Jenkins instance.
type JenkinsRunner struct {
	Client       *jenkins.Client
	PollInterval time.Duration
}

// Run drives one pipeline through the Jenkins trigger/track lifecycle.
func (jr *JenkinsRunner) Run(ctx context.Context, p config.Pipeline, r Reporter) Outcome {
	queueURL, err := jr.Client.Trigger(ctx, p.Job, p.Params)
	if err != nil {
		return failOrAbort(ctx, err)
	}
	r.Queued(queueURL)

	buildURL, err := jr.Client.WaitForBuild(ctx, queueURL, jr.PollInterval)
	if err != nil {
		return failOrAbort(ctx, err)
	}
	r.Building(buildURL)

	build, err := jr.Client.WaitForResult(ctx, buildURL, jr.PollInterval)
	if err != nil {
		return failOrAbort(ctx, err)
	}
	return Outcome{State: stateFromResult(build.Result), Result: build.Result}
}

// Reconnect resumes tracking an in-flight build from its persisted URLs without
// re-triggering it. If only a queue URL is known, it first recovers the build
// URL from the queue item.
func (jr *JenkinsRunner) Reconnect(ctx context.Context, p config.Pipeline, rec Recovery, r Reporter) Outcome {
	buildURL := rec.BuildURL
	if buildURL == "" {
		var err error
		buildURL, err = jr.Client.WaitForBuild(ctx, rec.QueueURL, jr.PollInterval)
		if err != nil {
			return failOrAbort(ctx, err)
		}
	}
	r.Building(buildURL)

	build, err := jr.Client.WaitForResult(ctx, buildURL, jr.PollInterval)
	if err != nil {
		return failOrAbort(ctx, err)
	}
	return Outcome{State: stateFromResult(build.Result), Result: build.Result}
}

// failOrAbort maps an error to Aborted if the run context was cancelled,
// otherwise Failed.
func failOrAbort(ctx context.Context, err error) Outcome {
	if ctx.Err() != nil {
		return Outcome{State: StateAborted, Err: err}
	}
	return Outcome{State: StateFailed, Err: err}
}

// stateFromResult maps a Jenkins result string to a terminal NodeState. Only
// SUCCESS gates dependents; UNSTABLE is treated as a failure for gating.
func stateFromResult(result string) NodeState {
	switch result {
	case jenkins.ResultSuccess:
		return StateSucceeded
	case jenkins.ResultAborted:
		return StateAborted
	default:
		return StateFailed
	}
}
