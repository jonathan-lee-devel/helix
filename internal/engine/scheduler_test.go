package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	"helix/internal/config"
	"helix/internal/dag"
)

// fakeRunner records the order nodes run, tracks peak concurrency, and can be
// told which nodes fail and how long each takes.
type fakeRunner struct {
	mu      sync.Mutex
	started []string
	cur     int
	max     int

	reconnected []string

	fail  map[string]bool
	delay map[string]time.Duration
}

func (f *fakeRunner) Run(ctx context.Context, p config.Pipeline, r Reporter) Outcome {
	f.mu.Lock()
	f.started = append(f.started, p.ID)
	f.cur++
	if f.cur > f.max {
		f.max = f.cur
	}
	f.mu.Unlock()

	r.Queued("q/" + p.ID)
	r.Building("b/" + p.ID)
	if d := f.delay[p.ID]; d > 0 {
		time.Sleep(d)
	}

	f.mu.Lock()
	f.cur--
	f.mu.Unlock()

	if f.fail[p.ID] {
		return Outcome{State: StateFailed, Result: "FAILURE"}
	}
	return Outcome{State: StateSucceeded, Result: "SUCCESS"}
}

// Reconnect records a resume reconnection instead of a fresh trigger.
func (f *fakeRunner) Reconnect(ctx context.Context, p config.Pipeline, rec Recovery, r Reporter) Outcome {
	f.mu.Lock()
	f.reconnected = append(f.reconnected, p.ID)
	f.mu.Unlock()
	r.Building("b/" + p.ID)
	if f.fail[p.ID] {
		return Outcome{State: StateFailed, Result: "FAILURE"}
	}
	return Outcome{State: StateSucceeded, Result: "SUCCESS"}
}

func (f *fakeRunner) order() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.started...)
}

func (f *fakeRunner) peak() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.max
}

func pipe(id string, needs ...string) config.Pipeline {
	return config.Pipeline{ID: id, Job: id, Needs: needs}
}

func buildGraph(t *testing.T, pipelines ...config.Pipeline) *dag.Graph {
	t.Helper()
	g, err := dag.Build(pipelines)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func run(t *testing.T, g *dag.Graph, f *fakeRunner, concurrency int, policy string) *RunState {
	t.Helper()
	s := NewScheduler(g, f, ScheduleOptions{Concurrency: concurrency, Policy: policy})
	return s.Run(context.Background())
}

func runOpts(t *testing.T, g *dag.Graph, f *fakeRunner, opts ScheduleOptions) *RunState {
	t.Helper()
	return NewScheduler(g, f, opts).Run(context.Background())
}

func TestRespectsDependencyOrder(t *testing.T) {
	g := buildGraph(t, pipe("a"), pipe("b", "a"), pipe("c", "b"))
	f := &fakeRunner{}
	state := run(t, g, f, 4, config.OnFailureSkipDependents)

	order := f.order()
	if len(order) != 3 || order[0] != "a" || order[1] != "b" || order[2] != "c" {
		t.Fatalf("expected a,b,c order, got %v", order)
	}
	for _, id := range []string{"a", "b", "c"} {
		if st := state.Get(id).State; st != StateSucceeded {
			t.Errorf("%s = %s, want succeeded", id, st)
		}
	}
}

func TestBoundedConcurrency(t *testing.T) {
	// Four independent nodes, concurrency 2: peak must be exactly 2.
	g := buildGraph(t, pipe("a"), pipe("b"), pipe("c"), pipe("d"))
	f := &fakeRunner{delay: map[string]time.Duration{
		"a": 30 * time.Millisecond, "b": 30 * time.Millisecond,
		"c": 30 * time.Millisecond, "d": 30 * time.Millisecond,
	}}
	run(t, g, f, 2, config.OnFailureSkipDependents)

	if p := f.peak(); p != 2 {
		t.Fatalf("peak concurrency = %d, want 2", p)
	}
}

func TestSkipDependents(t *testing.T) {
	// a fails; b needs a (skipped); c is independent (still runs).
	g := buildGraph(t, pipe("a"), pipe("b", "a"), pipe("c"))
	f := &fakeRunner{fail: map[string]bool{"a": true}}
	state := run(t, g, f, 4, config.OnFailureSkipDependents)

	if st := state.Get("a").State; st != StateFailed {
		t.Errorf("a = %s, want failed", st)
	}
	if st := state.Get("b").State; st != StateSkipped {
		t.Errorf("b = %s, want skipped", st)
	}
	if st := state.Get("c").State; st != StateSucceeded {
		t.Errorf("c = %s, want succeeded", st)
	}
}

func TestSkipCascades(t *testing.T) {
	// a fails; b needs a; c needs b. Both b and c must be skipped.
	g := buildGraph(t, pipe("a"), pipe("b", "a"), pipe("c", "b"))
	f := &fakeRunner{fail: map[string]bool{"a": true}}
	state := run(t, g, f, 4, config.OnFailureSkipDependents)

	if st := state.Get("c").State; st != StateSkipped {
		t.Fatalf("c = %s, want skipped (cascade)", st)
	}
}

func TestAbortRun(t *testing.T) {
	// a fast-fails; x is slow; d needs x. Under abort, once a fails we stop
	// dispatching, so d (whose need x finishes later) is never started.
	g := buildGraph(t, pipe("a"), pipe("x"), pipe("d", "x"))
	f := &fakeRunner{
		fail:  map[string]bool{"a": true},
		delay: map[string]time.Duration{"x": 40 * time.Millisecond},
	}
	state := run(t, g, f, 4, config.OnFailureAbort)

	if st := state.Get("d").State; st != StateSkipped {
		t.Fatalf("d = %s, want skipped under abort-run", st)
	}
	for _, id := range f.order() {
		if id == "d" {
			t.Fatalf("d should never have started under abort-run; order=%v", f.order())
		}
	}
}

func TestSeededNodeNotRerun(t *testing.T) {
	// a was already finished (seeded succeeded); only b should run, and a must
	// gate b normally.
	g := buildGraph(t, pipe("a"), pipe("b", "a"))
	f := &fakeRunner{}
	state := runOpts(t, g, f, ScheduleOptions{
		Seed: map[string]NodeResult{"a": {State: StateSucceeded, Result: "SUCCESS"}},
	})

	for _, id := range f.order() {
		if id == "a" {
			t.Fatalf("seeded node a should not have run; order=%v", f.order())
		}
	}
	if st := state.Get("b").State; st != StateSucceeded {
		t.Fatalf("b = %s, want succeeded", st)
	}
}

func TestResumeReconnectsInFlight(t *testing.T) {
	// a was in flight (has a build URL); b not yet started. a must be
	// reconnected (never re-triggered) and b triggered fresh afterwards.
	g := buildGraph(t, pipe("a"), pipe("b", "a"))
	f := &fakeRunner{}
	state := runOpts(t, g, f, ScheduleOptions{
		Resume: map[string]Recovery{"a": {BuildURL: "b/a"}},
	})

	if len(f.reconnected) != 1 || f.reconnected[0] != "a" {
		t.Fatalf("expected a to be reconnected, got %v", f.reconnected)
	}
	// a must NOT appear in the fresh-trigger order; b must.
	for _, id := range f.order() {
		if id == "a" {
			t.Fatalf("a was re-triggered instead of reconnected; order=%v", f.order())
		}
	}
	if f.order() == nil || f.order()[0] != "b" {
		t.Fatalf("expected b to be triggered fresh, order=%v", f.order())
	}
	if st := state.Get("a").State; st != StateSucceeded {
		t.Fatalf("a = %s, want succeeded after reconnect", st)
	}
	if st := state.Get("b").State; st != StateSucceeded {
		t.Fatalf("b = %s, want succeeded", st)
	}
}

func TestContinueRunsDependentsAnyway(t *testing.T) {
	// a fails; b needs a. Under continue, needs are ordering only, so b still runs.
	g := buildGraph(t, pipe("a"), pipe("b", "a"))
	f := &fakeRunner{fail: map[string]bool{"a": true}}
	state := run(t, g, f, 4, config.OnFailureContinue)

	if st := state.Get("a").State; st != StateFailed {
		t.Errorf("a = %s, want failed", st)
	}
	if st := state.Get("b").State; st != StateSucceeded {
		t.Fatalf("b = %s, want succeeded under continue", st)
	}
}
