// Package journal persists a run as an append-only JSONL event log and replays
// it to reconstruct state. It records only Jenkins-confirmed facts (a build was
// triggered, started, or finished with a result); it deliberately does not
// record skips or context-cancellation aborts, so that replay can tell the
// difference between "this build finished" and "we stopped watching a build that
// was still running" — the latter is what makes resume safe.
package journal

// EventType identifies the kind of journal record.
type EventType string

const (
	// EventRunStarted is the first record; it captures what is needed to resume.
	EventRunStarted EventType = "run_started"
	// EventTriggered records a successful build trigger and its queue URL.
	EventTriggered EventType = "triggered"
	// EventBuilding records that a queue item became a running build.
	EventBuilding EventType = "building"
	// EventFinished records a Jenkins-confirmed terminal result.
	EventFinished EventType = "finished"
	// EventRunFinished records that the run completed (not interrupted).
	EventRunFinished EventType = "run_finished"
)

// Event is one line in the journal. Only the fields relevant to Type are set.
type Event struct {
	Type EventType `json:"type"`
	Time string    `json:"time,omitempty"`

	// run_started
	RunID      string `json:"run_id,omitempty"`
	Name       string `json:"name,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`

	// node events (triggered / building / finished)
	Node     string `json:"node,omitempty"`
	QueueURL string `json:"queue_url,omitempty"`
	BuildURL string `json:"build_url,omitempty"`
	Result   string `json:"result,omitempty"`
	State    string `json:"state,omitempty"`
}
