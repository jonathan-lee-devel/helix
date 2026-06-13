package journal

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)

// NodeRecord is the reconstructed state of one pipeline from the journal.
type NodeRecord struct {
	QueueURL string
	BuildURL string
	Result   string // set iff Finished
	State    string // set iff Finished
	Finished bool
}

// Replay is the reconstructed state of a whole run.
type Replay struct {
	RunID      string
	Name       string
	ConfigPath string
	Finished   bool // a run_finished event was seen
	Nodes      map[string]*NodeRecord
}

// node returns the record for id, creating it on first reference.
func (r *Replay) node(id string) *NodeRecord {
	rec, ok := r.Nodes[id]
	if !ok {
		rec = &NodeRecord{}
		r.Nodes[id] = rec
	}
	return rec
}

// ReplayFile reads a journal and folds its events into a Replay. Later events
// for a node overwrite earlier ones (last write wins), so a re-journalled
// building/finished on resume is handled naturally.
func ReplayFile(path string) (*Replay, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open journal %s: %w", path, err)
	}
	defer f.Close()

	rp := &Replay{Nodes: map[string]*NodeRecord{}}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var e Event
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("parse journal line: %w", err)
		}
		switch e.Type {
		case EventRunStarted:
			rp.RunID, rp.Name, rp.ConfigPath = e.RunID, e.Name, e.ConfigPath
		case EventTriggered:
			rp.node(e.Node).QueueURL = e.QueueURL
		case EventBuilding:
			rp.node(e.Node).BuildURL = e.BuildURL
		case EventFinished:
			rec := rp.node(e.Node)
			rec.Finished = true
			rec.Result = e.Result
			rec.State = e.State
		case EventRunFinished:
			rp.Finished = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read journal %s: %w", path, err)
	}
	return rp, nil
}
