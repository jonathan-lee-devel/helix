// Package engine runs a helix DAG: it schedules pipelines with bounded
// concurrency, drives each through the Jenkins trigger/track lifecycle, and
// applies the configured failure policy.
package engine

import (
	"sync"
	"time"
)

// NodeState is where a pipeline is in its lifecycle.
type NodeState int

const (
	StatePending   NodeState = iota // not yet considered
	StateBlocked                    // waiting on needs
	StateReady                      // dispatched, awaiting an executor slot
	StateQueued                     // triggered; sitting in the Jenkins queue
	StateBuilding                   // Jenkins build is running
	StateSucceeded                  // build finished SUCCESS
	StateFailed                     // build finished FAILURE/UNSTABLE, or errored
	StateAborted                    // build ABORTED or run cancelled
	StateSkipped                    // a need failed (under skip-dependents/abort)
)

var stateNames = map[NodeState]string{
	StatePending: "pending", StateBlocked: "blocked", StateReady: "ready",
	StateQueued: "queued", StateBuilding: "building", StateSucceeded: "succeeded",
	StateFailed: "failed", StateAborted: "aborted", StateSkipped: "skipped",
}

func (s NodeState) String() string {
	if n, ok := stateNames[s]; ok {
		return n
	}
	return "unknown"
}

// ParseState is the inverse of String, used to rehydrate seeded nodes on resume.
func ParseState(name string) NodeState {
	for st, n := range stateNames {
		if n == name {
			return st
		}
	}
	return StatePending
}

// Terminal reports whether s is a final state.
func (s NodeState) Terminal() bool {
	switch s {
	case StateSucceeded, StateFailed, StateAborted, StateSkipped:
		return true
	}
	return false
}

// NodeResult is the live, mutable record for one pipeline.
type NodeResult struct {
	State    NodeState
	QueueURL string // set once triggered (idempotency key, persisted in M3)
	BuildURL string // set once building (idempotency key, persisted in M3)
	Result   string // raw Jenkins result string
	Err      error
	Started  time.Time
	Ended    time.Time
}

// RunState holds the per-node results for a run, guarded for concurrent access
// by the scheduler's worker goroutines.
type RunState struct {
	mu    sync.Mutex
	nodes map[string]*NodeResult
}

// NewRunState returns a RunState with every id initialized to StatePending.
func NewRunState(ids []string) *RunState {
	rs := &RunState{nodes: make(map[string]*NodeResult, len(ids))}
	for _, id := range ids {
		rs.nodes[id] = &NodeResult{State: StatePending}
	}
	return rs
}

// Get returns a copy of the result for id.
func (rs *RunState) Get(id string) NodeResult {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return *rs.nodes[id]
}

// stateOf returns just the state for id (caller need not copy the struct).
func (rs *RunState) stateOf(id string) NodeState {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.nodes[id].State
}

// update applies fn to the result for id under lock.
func (rs *RunState) update(id string, fn func(*NodeResult)) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	fn(rs.nodes[id])
}

// Snapshot returns a copy of all results keyed by id.
func (rs *RunState) Snapshot() map[string]NodeResult {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := make(map[string]NodeResult, len(rs.nodes))
	for id, nr := range rs.nodes {
		out[id] = *nr
	}
	return out
}
