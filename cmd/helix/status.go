package main

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"helix/internal/journal"
)

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status <journal.jsonl>",
		Short: "Show the last recorded state of a run from its journal",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return showStatus(args[0])
		},
	}
}

func showStatus(journalPath string) error {
	rp, err := journal.ReplayFile(journalPath)
	if err != nil {
		return err
	}
	state := "interrupted"
	if rp.Finished {
		state = "finished"
	}
	fmt.Printf("Run %q (%s) — %s\n", rp.Name, rp.RunID, state)

	ids := make([]string, 0, len(rp.Nodes))
	for id := range rp.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rec := rp.Nodes[id]
		fmt.Printf("  %-24s %s%s\n", id, recordState(rec), buildSuffix(rec))
	}
	return nil
}

// recordState summarizes a node from its last recorded Jenkins lifecycle event.
// Skips are not journalled, so they do not appear here.
func recordState(rec *journal.NodeRecord) string {
	switch {
	case rec.Finished:
		return rec.State
	case rec.BuildURL != "":
		return "building (reconnectable)"
	case rec.QueueURL != "":
		return "queued (reconnectable)"
	default:
		return "pending"
	}
}

func buildSuffix(rec *journal.NodeRecord) string {
	if rec.BuildURL != "" {
		return "  " + rec.BuildURL
	}
	if rec.QueueURL != "" {
		return "  " + rec.QueueURL
	}
	return ""
}
