package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"helix/internal/config"
	"helix/internal/engine"
	"helix/internal/inputs"
	"helix/internal/journal"
)

func newResumeCmd() *cobra.Command {
	var nonInteractive bool
	cmd := &cobra.Command{
		Use:   "resume [journal.jsonl]",
		Short: "Reconnect to an interrupted run and finish it without re-triggering",
		Long: "Reconnect to an interrupted run and finish it without re-triggering.\n\n" +
			"With no argument, resumes the most recently modified journal in ~/.helix/runs.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			journalPath := ""
			if len(args) == 1 {
				journalPath = args[0]
			} else {
				p, err := latestJournalPath()
				if err != nil {
					return err
				}
				journalPath = p
				fmt.Printf("Resuming most recent journal: %s\n", journalPath)
			}
			return resumeJournal(journalPath, nonInteractive)
		},
	}
	cmd.Flags().BoolVar(&nonInteractive, "non-interactive", false, "fail instead of prompting for missing inputs")
	return cmd
}

func resumeJournal(journalPath string, nonInteractive bool) error {
	rp, err := journal.ReplayFile(journalPath)
	if err != nil {
		return err
	}
	if rp.ConfigPath == "" {
		return fmt.Errorf("journal %s has no run_started record; cannot resume", journalPath)
	}

	cfg, err := config.Load(rp.ConfigPath)
	if err != nil {
		return fmt.Errorf("reload config %s: %w", rp.ConfigPath, err)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	seed, resume := resumeStateFrom(rp)
	fmt.Printf("Resuming %q from %s: %d finished, %d in-flight to reconnect\n",
		cfg.Name, journalPath, len(seed), len(resume))

	// Only fresh pipelines (not already finished, not reconnecting) will be
	// triggered, so only those need their inputs resolved.
	pr := inputs.NewPrompter(os.Stdin, os.Stderr, nonInteractive)
	fresh := func(id string) bool { _, s := seed[id]; _, r := resume[id]; return !s && !r }
	if err := inputs.ResolveInto(cfg.Pipelines, fresh, pr); err != nil {
		return err
	}

	// Append to the existing journal so the continued run extends the same log.
	w, err := journal.Create(journalPath)
	if err != nil {
		return err
	}
	defer w.Close()

	return execute(cfg, w, journalPath, engine.RunOptions{
		Observer: journalObserver(w),
		Seed:     seed,
		Resume:   resume,
	})
}
