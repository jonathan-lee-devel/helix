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

// defaultJournalPath builds ~/.helix/runs/<runID>.jsonl (falling back to a
// relative dir if the home directory is unknown).
func defaultJournalPath(name string) string {
	dir := ".helix/runs"
	if home, err := os.UserHomeDir(); err == nil {
		dir = filepath.Join(home, ".helix", "runs")
	}
	return filepath.Join(dir, newRunID(name)+".jsonl")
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
