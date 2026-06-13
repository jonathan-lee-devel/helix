package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"helix/internal/engine"
	"helix/internal/journal"
)

// journalObserver adapts engine state transitions into journal events. It
// records only Jenkins-confirmed facts: a terminal state with no Jenkins result
// (e.g. a Ctrl-C abort) is intentionally not journalled, so replay can tell an
// in-flight build apart from a finished one.
func journalObserver(w *journal.Writer) engine.Observer {
	return func(id string, nr engine.NodeResult) {
		var e journal.Event
		switch nr.State {
		case engine.StateQueued:
			e = journal.Event{Type: journal.EventTriggered, Node: id, QueueURL: nr.QueueURL}
		case engine.StateBuilding:
			e = journal.Event{Type: journal.EventBuilding, Node: id, BuildURL: nr.BuildURL}
		case engine.StateSucceeded, engine.StateFailed, engine.StateAborted:
			if nr.Result == "" {
				return // not a Jenkins verdict; leave it reconnectable on resume
			}
			e = journal.Event{Type: journal.EventFinished, Node: id, Result: nr.Result, State: nr.State.String()}
		default:
			return
		}
		if err := w.Append(e); err != nil {
			fmt.Fprintf(os.Stderr, "helix: journal write failed: %v\n", err)
		}
	}
}

// resumeStateFrom splits a replayed journal into the seed (already-finished
// nodes) and resume (in-flight nodes to reconnect) maps the engine consumes.
func resumeStateFrom(rp *journal.Replay) (seed map[string]engine.NodeResult, resume map[string]engine.Recovery) {
	seed = map[string]engine.NodeResult{}
	resume = map[string]engine.Recovery{}
	for id, rec := range rp.Nodes {
		switch {
		case rec.Finished:
			seed[id] = engine.NodeResult{
				State:    engine.ParseState(rec.State),
				Result:   rec.Result,
				QueueURL: rec.QueueURL,
				BuildURL: rec.BuildURL,
			}
		case rec.BuildURL != "" || rec.QueueURL != "":
			resume[id] = engine.Recovery{QueueURL: rec.QueueURL, BuildURL: rec.BuildURL}
		}
	}
	return seed, resume
}

// runsDir is where journals live: ~/.helix/runs (falling back to a relative dir
// if the home directory is unknown).
func runsDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".helix", "runs")
	}
	return ".helix/runs"
}

// defaultJournalPath builds ~/.helix/runs/<runID>.jsonl.
func defaultJournalPath(name string) string {
	return filepath.Join(runsDir(), newRunID(name)+".jsonl")
}

// latestJournalPath returns the most recently modified journal in the runs dir.
// Run IDs are time-ordered, but modification time is what resume cares about:
// it's the session you most recently touched. Returns an error if none exist.
func latestJournalPath() (string, error) {
	return latestJournalIn(runsDir())
}

func latestJournalIn(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("no journals found in %s", dir)
		}
		return "", err
	}
	var newest string
	var newestMod time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if newest == "" || info.ModTime().After(newestMod) {
			newest, newestMod = filepath.Join(dir, e.Name()), info.ModTime()
		}
	}
	if newest == "" {
		return "", fmt.Errorf("no journals found in %s", dir)
	}
	return newest, nil
}

func newRunID(name string) string {
	slug := slugify(name)
	if slug == "" {
		slug = "run"
	}
	now := time.Now().UTC()
	return fmt.Sprintf("%s-%s-%09d", slug, now.Format("20060102-150405"), now.Nanosecond())
}

func slugify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}
