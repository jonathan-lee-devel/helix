package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"helix/internal/dag"
)

func newPlanCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "plan <file.yaml>",
		Short: "Show the execution order without triggering anything",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadAndCheck(args[0])
			if err != nil {
				return err
			}
			g, err := dag.Build(cfg.Pipelines)
			if err != nil {
				return err
			}
			fmt.Printf("Execution plan for %q (concurrency %d, on_failure=%s):\n",
				cfg.Name, effectiveConcurrency(cfg), cfg.FailurePolicy())
			for i, level := range g.Levels() {
				fmt.Printf("  level %d: %s\n", i+1, strings.Join(level, ", "))
			}
			return nil
		},
	}
}
