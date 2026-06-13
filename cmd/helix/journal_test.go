package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLatestJournalIn(t *testing.T) {
	dir := t.TempDir()

	write := func(name string, mod time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		return p
	}

	base := time.Unix(1_700_000_000, 0)
	write("old.jsonl", base)
	want := write("new.jsonl", base.Add(time.Hour))
	// A non-journal file with a newer mtime must be ignored.
	write("ignore.txt", base.Add(2*time.Hour))
	// A subdirectory must be ignored even if newer.
	if err := os.Mkdir(filepath.Join(dir, "sub.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := latestJournalIn(dir)
	if err != nil {
		t.Fatalf("latestJournalIn: %v", err)
	}
	if got != want {
		t.Fatalf("latestJournalIn = %q, want %q", got, want)
	}
}

func TestLatestJournalInEmpty(t *testing.T) {
	if _, err := latestJournalIn(t.TempDir()); err == nil {
		t.Fatal("expected error for empty dir, got nil")
	}
}

func TestLatestJournalInMissingDir(t *testing.T) {
	if _, err := latestJournalIn(filepath.Join(t.TempDir(), "does-not-exist")); err == nil {
		t.Fatal("expected error for missing dir, got nil")
	}
}
