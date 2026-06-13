package journal

import (
	"path/filepath"
	"testing"
)

func TestWriteReplayRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.jsonl")
	w, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	events := []Event{
		{Type: EventRunStarted, RunID: "r1", Name: "demo", ConfigPath: "/tmp/x.yaml"},
		{Type: EventTriggered, Node: "a", QueueURL: "q/a"},
		{Type: EventBuilding, Node: "a", BuildURL: "b/a"},
		{Type: EventFinished, Node: "a", Result: "SUCCESS", State: "succeeded"},
		{Type: EventTriggered, Node: "b", QueueURL: "q/b"},
		{Type: EventBuilding, Node: "b", BuildURL: "b/b"}, // in flight, no finish
	}
	for _, e := range events {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()

	rp, err := ReplayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if rp.RunID != "r1" || rp.ConfigPath != "/tmp/x.yaml" {
		t.Fatalf("run metadata not recovered: %+v", rp)
	}
	if rp.Finished {
		t.Error("run should not be marked finished (no run_finished event)")
	}

	a := rp.Nodes["a"]
	if !a.Finished || a.Result != "SUCCESS" || a.State != "succeeded" {
		t.Errorf("node a not reconstructed as finished: %+v", a)
	}
	b := rp.Nodes["b"]
	if b.Finished {
		t.Errorf("node b should be in-flight, not finished: %+v", b)
	}
	if b.BuildURL != "b/b" {
		t.Errorf("node b build URL = %q, want b/b (needed to reconnect)", b.BuildURL)
	}
}

func TestReplayLastWriteWins(t *testing.T) {
	// A re-journalled building event on resume should overwrite the earlier one.
	path := filepath.Join(t.TempDir(), "run.jsonl")
	w, _ := Create(path)
	w.Append(Event{Type: EventBuilding, Node: "a", BuildURL: "b/a-old"})
	w.Append(Event{Type: EventBuilding, Node: "a", BuildURL: "b/a-new"})
	w.Append(Event{Type: EventRunFinished})
	w.Close()

	rp, err := ReplayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !rp.Finished {
		t.Error("expected run marked finished")
	}
	if got := rp.Nodes["a"].BuildURL; got != "b/a-new" {
		t.Fatalf("build URL = %q, want b/a-new", got)
	}
}
