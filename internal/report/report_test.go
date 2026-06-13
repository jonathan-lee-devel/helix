package report

import (
	"context"
	"strings"
	"testing"

	"helix/internal/config"
	"helix/internal/dag"
	"helix/internal/engine"
)

// stub is a minimal engine.Runner for producing real RunState in tests.
type stub struct{ fail map[string]bool }

func (s stub) Run(ctx context.Context, p config.Pipeline, r engine.Reporter) engine.Outcome {
	r.Queued("q/" + p.ID)
	r.Building("b/" + p.ID)
	if s.fail[p.ID] {
		return engine.Outcome{State: engine.StateFailed, Result: "FAILURE"}
	}
	return engine.Outcome{State: engine.StateSucceeded, Result: "SUCCESS"}
}

func summarize(t *testing.T, fail map[string]bool) Summary {
	t.Helper()
	pipes := []config.Pipeline{
		{ID: "a", Job: "a"},
		{ID: "b", Job: "b", Needs: []string{"a"}},
	}
	g, err := dag.Build(pipes)
	if err != nil {
		t.Fatal(err)
	}
	state := engine.NewScheduler(g, stub{fail: fail}, engine.ScheduleOptions{}).Run(context.Background())
	return Summarize(&config.Config{Name: "demo", Pipelines: pipes}, state)
}

func TestSummarizeAllSucceeded(t *testing.T) {
	s := summarize(t, nil)
	if !s.Succeeded {
		t.Fatal("expected Succeeded")
	}
	if s.Counts["succeeded"] != 2 {
		t.Fatalf("counts = %v, want 2 succeeded", s.Counts)
	}
	out := s.String()
	if !strings.Contains(out, "a") || !strings.Contains(out, "succeeded") {
		t.Errorf("rendered summary missing content:\n%s", out)
	}
}

func TestSummarizeWithFailureAndSkip(t *testing.T) {
	s := summarize(t, map[string]bool{"a": true})
	if s.Succeeded {
		t.Fatal("expected not Succeeded")
	}
	if s.Counts["failed"] != 1 || s.Counts["skipped"] != 1 {
		t.Fatalf("counts = %v, want 1 failed + 1 skipped", s.Counts)
	}
}
