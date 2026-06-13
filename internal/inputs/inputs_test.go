package inputs

import (
	"io"
	"strings"
	"testing"

	"helix/internal/config"
)

func TestYAMLValueWinsOverPrompt(t *testing.T) {
	// ENV is declared in prompt but also has a value: no prompt should occur.
	pr := NewPrompter(strings.NewReader(""), io.Discard, false)
	pl := config.Pipeline{ID: "deploy", Params: map[string]string{"ENV": "staging"}, Prompt: []string{"ENV"}}
	got, err := Resolve(pl, pr)
	if err != nil {
		t.Fatal(err)
	}
	if got["ENV"] != "staging" {
		t.Fatalf("ENV = %q, want staging (YAML value)", got["ENV"])
	}
}

func TestPromptsForMissing(t *testing.T) {
	pr := NewPrompter(strings.NewReader("abc123\n"), io.Discard, false)
	pl := config.Pipeline{ID: "deploy", Prompt: []string{"TOKEN"}}
	got, err := Resolve(pl, pr)
	if err != nil {
		t.Fatal(err)
	}
	if got["TOKEN"] != "abc123" {
		t.Fatalf("TOKEN = %q, want abc123 (prompted)", got["TOKEN"])
	}
}

func TestNonInteractiveFailsOnMissing(t *testing.T) {
	pr := NewPrompter(strings.NewReader(""), io.Discard, true)
	pl := config.Pipeline{ID: "deploy", Prompt: []string{"TOKEN"}}
	if _, err := Resolve(pl, pr); err == nil {
		t.Fatal("expected error in non-interactive mode for missing input")
	}
}

func TestResolveIntoRespectsSelection(t *testing.T) {
	// Only "b" is selected; "a" must be left untouched (and so must not prompt).
	pr := NewPrompter(strings.NewReader("val-b\n"), io.Discard, false)
	pipelines := []config.Pipeline{
		{ID: "a", Prompt: []string{"X"}}, // not selected -> not resolved
		{ID: "b", Prompt: []string{"Y"}},
	}
	err := ResolveInto(pipelines, func(id string) bool { return id == "b" }, pr)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pipelines[0].Params["X"]; ok {
		t.Error("pipeline a should not have been resolved")
	}
	if pipelines[1].Params["Y"] != "val-b" {
		t.Fatalf("b.Y = %q, want val-b", pipelines[1].Params["Y"])
	}
}
