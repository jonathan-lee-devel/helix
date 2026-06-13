package dag

import (
	"strings"
	"testing"

	"helix/internal/config"
)

func pipe(id string, needs ...string) config.Pipeline {
	return config.Pipeline{ID: id, Job: id, Needs: needs}
}

func TestLevels(t *testing.T) {
	// build-a, build-b independent; deploy-a needs build-a; smoke needs both deploys.
	g, err := Build([]config.Pipeline{
		pipe("build-a"),
		pipe("build-b"),
		pipe("deploy-a", "build-a"),
		pipe("deploy-b", "build-b"),
		pipe("smoke", "deploy-a", "deploy-b"),
	})
	if err != nil {
		t.Fatal(err)
	}
	levels := g.Levels()
	if len(levels) != 3 {
		t.Fatalf("got %d levels, want 3: %v", len(levels), levels)
	}
	if strings.Join(levels[0], ",") != "build-a,build-b" {
		t.Errorf("level 1 = %v", levels[0])
	}
	if strings.Join(levels[2], ",") != "smoke" {
		t.Errorf("level 3 = %v", levels[2])
	}
}

func TestCycleDetected(t *testing.T) {
	_, err := Build([]config.Pipeline{
		pipe("a", "c"),
		pipe("b", "a"),
		pipe("c", "b"),
	})
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}

func TestUnknownNeed(t *testing.T) {
	_, err := Build([]config.Pipeline{pipe("a", "ghost")})
	if err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("expected unknown-need error, got %v", err)
	}
}

func TestTransitiveDependents(t *testing.T) {
	g, err := Build([]config.Pipeline{
		pipe("a"),
		pipe("b", "a"),
		pipe("c", "b"),
		pipe("d"), // independent
	})
	if err != nil {
		t.Fatal(err)
	}
	deps := g.Dependents("a")
	if strings.Join(deps, ",") != "b,c" {
		t.Fatalf("Dependents(a) = %v, want [b c]", deps)
	}
	if len(g.Dependents("d")) != 0 {
		t.Fatalf("Dependents(d) should be empty, got %v", g.Dependents("d"))
	}
}
