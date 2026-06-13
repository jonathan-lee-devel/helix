package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"helix/internal/config"
	"helix/internal/dag"
)

func newValidateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate <file.yaml>",
		Short: "Parse a helix file and check it for errors (no Jenkins calls)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadAndCheck(args[0])
			if err != nil {
				return err
			}
			fmt.Printf("%s is valid: %d pipeline(s).\n", args[0], len(cfg.Pipelines))
			return nil
		},
	}
}

// loadAndCheck loads, statically validates, and builds the DAG (cycle check) of
// a helix file. Shared by validate, plan, and run.
func loadAndCheck(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if _, err := dag.Build(cfg.Pipelines); err != nil {
		return nil, err
	}
	return cfg, nil
}
