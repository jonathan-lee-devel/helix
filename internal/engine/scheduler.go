package engine

import (
	"context"
	"time"

	"helix/internal/config"
	"helix/internal/dag"
)

// Observer is notified on every node state transition. The journal (M3) uses it
// to persist progress; it may be nil.
type Observer func(id string, nr NodeResult)

// ScheduleOptions configures a Scheduler beyond the graph and runner.
type ScheduleOptions struct {
	Concurrency int
	Policy      string
	Observer    Observer // notified on every transition; may be nil

	// Seed pre-sets terminal nodes from a prior run's journal (resume). Seeded
	// nodes are not re-run and are not re-journalled.
	Seed map[string]NodeResult
	// Resume maps ids of in-flight nodes to their idempotency keys, so the
	// runner reconnects instead of triggering a fresh build.
	Resume map[string]Recovery
}

// Scheduler walks a DAG with bounded concurrency, applying a failure policy.
type Scheduler struct {
	graph       *dag.Graph
	runner      Runner
	concurrency int
	policy      string
	state       *RunState
	observer    Observer
	seed        map[string]NodeResult
	resume      map[string]Recovery
}

// NewScheduler builds a Scheduler. Concurrency <= 0 means a default of 4.
func NewScheduler(g *dag.Graph, runner Runner, opts ScheduleOptions) *Scheduler {
	if opts.Concurrency <= 0 {
		opts.Concurrency = 4
	}
	if opts.Policy == "" {
		opts.Policy = config.OnFailureSkipDependents
	}
	return &Scheduler{
		graph:       g,
		runner:      runner,
		concurrency: opts.Concurrency,
		policy:      opts.Policy,
		state:       NewRunState(g.IDs()),
		observer:    opts.Observer,
		seed:        opts.Seed,
		resume:      opts.Resume,
	}
}

// State exposes the live run state (also returned from Run).
func (s *Scheduler) State() *RunState { return s.state }

// transition sets a node's state, records timing for entry/exit, and notifies
// the observer.
func (s *Scheduler) transition(id string, st NodeState) {
	var snap NodeResult
	s.state.update(id, func(nr *NodeResult) {
		nr.State = st
		switch {
		case (st == StateQueued || st == StateBuilding) && nr.Started.IsZero():
			nr.Started = time.Now()
		case st.Terminal():
			nr.Ended = time.Now()
		}
		snap = *nr
	})
	if s.observer != nil {
		s.observer(id, snap)
	}
}

// nodeReporter adapts the scheduler's state to the Reporter a Runner uses.
type nodeReporter struct {
	s  *Scheduler
	id string
}

func (r nodeReporter) Queued(queueURL string) {
	r.s.state.update(r.id, func(nr *NodeResult) { nr.QueueURL = queueURL })
	r.s.transition(r.id, StateQueued)
}

func (r nodeReporter) Building(buildURL string) {
	r.s.state.update(r.id, func(nr *NodeResult) { nr.BuildURL = buildURL })
	r.s.transition(r.id, StateBuilding)
}

// Run executes the DAG and returns the final RunState. It blocks until every
// node reaches a terminal state (or the run aborts). ctx cancellation stops
// dispatching new work and propagates to in-flight polls.
func (s *Scheduler) Run(ctx context.Context) *RunState {
	for _, id := range s.graph.IDs() {
		// Seeded (already-finished) nodes are restored verbatim and not
		// re-journalled; everything else starts blocked and may run.
		if seeded, ok := s.seed[id]; ok {
			s.state.update(id, func(nr *NodeResult) { *nr = seeded })
			continue
		}
		s.transition(id, StateBlocked)
	}

	sem := make(chan struct{}, s.concurrency)
	done := make(chan string)
	inFlight := 0
	aborting := false

	launch := func(ids []string) {
		for _, id := range ids {
			inFlight++
			go s.worker(ctx, sem, id, done)
		}
	}

	launch(s.advance())
	for inFlight > 0 {
		id := <-done
		inFlight--

		if s.policy == config.OnFailureAbort && s.state.stateOf(id) != StateSucceeded {
			aborting = true
		}
		if !aborting && ctx.Err() == nil {
			launch(s.advance())
		}
	}

	// Anything still non-terminal (because we stopped dispatching) is skipped.
	for _, id := range s.graph.IDs() {
		if !s.state.stateOf(id).Terminal() {
			s.transition(id, StateSkipped)
		}
	}
	return s.state
}

// worker runs a single node, respecting the concurrency semaphore.
func (s *Scheduler) worker(ctx context.Context, sem chan struct{}, id string, done chan<- string) {
	sem <- struct{}{}
	defer func() { <-sem; done <- id }()

	if ctx.Err() != nil {
		s.transition(id, StateAborted)
		return
	}
	oc := s.dispatch(ctx, id)
	s.state.update(id, func(nr *NodeResult) {
		nr.Result = oc.Result
		nr.Err = oc.Err
	})
	s.transition(id, oc.State)
}

// dispatch runs a node, reconnecting to an in-flight build (resume) when this
// node has recovery info and the runner supports it, otherwise triggering fresh.
func (s *Scheduler) dispatch(ctx context.Context, id string) Outcome {
	node := s.graph.Node(id)
	rep := nodeReporter{s: s, id: id}
	if rec, ok := s.resume[id]; ok && (rec.QueueURL != "" || rec.BuildURL != "") {
		if rr, ok := s.runner.(ResumableRunner); ok {
			return rr.Reconnect(ctx, node, rec, rep)
		}
	}
	return s.runner.Run(ctx, node, rep)
}

// advance transitions every blocked node it can — to Ready (returned for
// dispatch) or Skipped — looping to a fixpoint so skips cascade to dependents.
func (s *Scheduler) advance() []string {
	var toDispatch []string
	for {
		progressed := false
		for _, id := range s.graph.IDs() {
			if s.state.stateOf(id) != StateBlocked {
				continue
			}
			run, skip := s.classify(id)
			switch {
			case skip:
				s.transition(id, StateSkipped)
				progressed = true
			case run:
				s.transition(id, StateReady)
				toDispatch = append(toDispatch, id)
				progressed = true
			}
		}
		if !progressed {
			return toDispatch
		}
	}
}

// classify decides what to do with a blocked node given its needs' states.
//
//   - skip-dependents / abort-run: a node runs only when ALL needs succeeded;
//     if any need failed/aborted/skipped, the node is skipped.
//   - continue: needs are ordering only; a node runs once all needs are terminal,
//     regardless of their result, and is never skipped for upstream failure.
func (s *Scheduler) classify(id string) (run, skip bool) {
	allTerminal, allSucceeded := true, true
	for _, n := range s.graph.Needs(id) {
		st := s.state.stateOf(n)
		if !st.Terminal() {
			allTerminal = false
		}
		if st != StateSucceeded {
			allSucceeded = false
		}
	}
	if s.policy == config.OnFailureContinue {
		return allTerminal, false
	}
	if !allTerminal {
		return false, false
	}
	return allSucceeded, !allSucceeded
}
