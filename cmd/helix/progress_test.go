package main

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"helix/internal/config"
	"helix/internal/engine"
)

// newTestProgress builds a progress over the given ids without touching a real
// terminal, so render logic can be exercised deterministically.
func newTestProgress(name string, ids ...string) *progress {
	pipes := make([]config.Pipeline, len(ids))
	for i, id := range ids {
		pipes[i] = config.Pipeline{ID: id}
	}
	p := newProgress(&config.Config{Name: name, Pipelines: pipes}, nil)
	// newProgress(nil) leaves tty/colors false (no real terminal); render still works.
	return p
}

var ansi = regexp.MustCompile("\033\\[[0-9;]*[A-Za-z]")

func visibleLen(s string) int { return len([]rune(ansi.ReplaceAllString(s, ""))) }

func TestLinesRenderEveryPipeline(t *testing.T) {
	p := newTestProgress("demo", "build", "test", "deploy")
	p.results["build"] = engine.NodeResult{State: engine.StateSucceeded, Started: time.Now().Add(-3 * time.Second), Ended: time.Now()}
	p.results["test"] = engine.NodeResult{State: engine.StateBuilding, Started: time.Now().Add(-2 * time.Second)}
	// deploy stays pending

	lines := p.lines()
	// header(blank, header, blank, colHeader) = 4 + one row per pipeline.
	if want := 4 + 3; len(lines) != want {
		t.Fatalf("got %d lines, want %d", len(lines), want)
	}
	joined := strings.Join(lines, "\n")
	for _, id := range []string{"build", "test", "deploy"} {
		if !strings.Contains(joined, id) {
			t.Errorf("table missing pipeline %q", id)
		}
	}
	for _, label := range []string{"done", "building", "pending"} {
		if !strings.Contains(joined, label) {
			t.Errorf("table missing status label %q", label)
		}
	}
	if !strings.Contains(joined, "1/3 done") {
		t.Errorf("header missing running counter; got: %s", lines[1])
	}
}

// A wrapped line would corrupt the in-place cursor math, so every rendered line
// must stay within a standard 80-column terminal.
func TestLinesDoNotWrapAt80(t *testing.T) {
	p := newTestProgress("a-rather-long-run-name-that-keeps-going", "a-very-long-pipeline-identifier-exceeding-width", "b")
	p.colors = true // ensure ANSI codes are not counted toward width
	p.results["a-very-long-pipeline-identifier-exceeding-width"] = engine.NodeResult{
		State:   engine.StateFailed,
		Started: time.Now().Add(-90 * time.Second),
		Ended:   time.Now(),
		Err:     errors.New("connection refused after several retries to the upstream host"),
	}
	for _, ln := range p.lines() {
		if w := visibleLen(ln); w > 80 {
			t.Errorf("line exceeds 80 cols (%d): %q", w, ansi.ReplaceAllString(ln, ""))
		}
	}
}

func TestSummaryLineBuckets(t *testing.T) {
	p := newTestProgress("demo", "a", "b", "c", "d", "e")
	p.results["a"] = engine.NodeResult{State: engine.StateSucceeded}
	p.results["b"] = engine.NodeResult{State: engine.StateFailed}
	p.results["c"] = engine.NodeResult{State: engine.StateBuilding}
	p.results["d"] = engine.NodeResult{State: engine.StateSkipped}
	p.results["e"] = engine.NodeResult{State: engine.StateBlocked}

	got := p.summaryLine()
	for _, want := range []string{"3/5 done", "1 running", "1 waiting", "1 failed", "1 skipped"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary %q missing %q", got, want)
		}
	}
}

func TestFmtDuration(t *testing.T) {
	cases := map[time.Duration]string{
		0:                "0:00",
		5 * time.Second:  "0:05",
		90 * time.Second: "1:30",
		time.Hour + 2*time.Minute + 3*time.Second: "1:02:03",
	}
	for d, want := range cases {
		if got := fmtDuration(d); got != want {
			t.Errorf("fmtDuration(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("short", 10); got != "short" {
		t.Errorf("no-op truncate = %q", got)
	}
	if got := truncate("abcdefgh", 4); got != "abc…" {
		t.Errorf("truncate = %q, want %q", got, "abc…")
	}
}

func TestChainObservers(t *testing.T) {
	if chainObservers(nil, nil) != nil {
		t.Error("all-nil chain should be nil")
	}
	var a, b int
	obs := chainObservers(
		func(string, engine.NodeResult) { a++ },
		nil,
		func(string, engine.NodeResult) { b++ },
	)
	obs("x", engine.NodeResult{})
	if a != 1 || b != 1 {
		t.Errorf("both observers should fire once; a=%d b=%d", a, b)
	}
}

func TestObserveIgnoresUnknownID(t *testing.T) {
	p := newTestProgress("demo", "known")
	p.observe("stranger", engine.NodeResult{State: engine.StateBuilding}) // must not panic or add
	if _, ok := p.results["stranger"]; ok {
		t.Error("unknown id should not be tracked")
	}
}
