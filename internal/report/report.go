// Package report renders a run's final state as a human-readable summary, used
// both for terminal output and as the body of completion notifications.
package report

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"helix/internal/config"
	"helix/internal/engine"
)

// Row is one pipeline's line in the summary.
type Row struct {
	ID       string
	State    string
	BuildURL string
	Duration time.Duration
	Err      string
}

// Summary is the rendered result of a run.
type Summary struct {
	Name      string
	Rows      []Row
	Counts    map[string]int // state name -> count
	Succeeded bool
}

// Summarize folds the run state into a Summary, ordered by the config's pipeline
// order.
func Summarize(cfg *config.Config, state *engine.RunState) Summary {
	snap := state.Snapshot()
	s := Summary{Name: cfg.Name, Counts: map[string]int{}, Succeeded: true}
	for _, p := range cfg.Pipelines {
		nr := snap[p.ID]
		row := Row{ID: p.ID, State: nr.State.String(), BuildURL: nr.BuildURL}
		if !nr.Started.IsZero() && !nr.Ended.IsZero() {
			row.Duration = nr.Ended.Sub(nr.Started).Round(time.Second)
		}
		if nr.Err != nil {
			row.Err = nr.Err.Error()
		}
		s.Rows = append(s.Rows, row)
		s.Counts[row.State]++
		if nr.State != engine.StateSucceeded {
			s.Succeeded = false
		}
	}
	return s
}

// String renders the summary as a table followed by a counts line.
func (s Summary) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Results for %q:\n", s.Name)
	for _, r := range s.Rows {
		fmt.Fprintf(&b, "  %-24s %-10s", r.ID, r.State)
		if r.Duration > 0 {
			fmt.Fprintf(&b, " %6s", r.Duration)
		} else {
			fmt.Fprintf(&b, " %6s", "-")
		}
		if r.BuildURL != "" {
			fmt.Fprintf(&b, "  %s", r.BuildURL)
		}
		if r.Err != "" {
			fmt.Fprintf(&b, "  (%s)", r.Err)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "Totals: %s\n", s.countsLine())
	return b.String()
}

func (s Summary) countsLine() string {
	keys := make([]string, 0, len(s.Counts))
	for k := range s.Counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%d %s", s.Counts[k], k))
	}
	return strings.Join(parts, ", ")
}
