package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/spf13/cobra"

	"helix/internal/config"
	"helix/internal/engine"
	"helix/internal/inputs"
	"helix/internal/jenkins"
	"helix/internal/journal"
	"helix/internal/notify"
	"helix/internal/report"
)

const (
	envJenkinsUser  = "HELIX_JENKINS_USER"
	envJenkinsToken = "HELIX_JENKINS_TOKEN"
)

func newRunCmd() *cobra.Command {
	var journalPath string
	var nonInteractive bool
	cmd := &cobra.Command{
		Use:   "run <file.yaml>",
		Short: "Trigger the pipelines in a helix file and track them to completion",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runFile(args[0], journalPath, nonInteractive)
		},
	}
	cmd.Flags().StringVar(&journalPath, "journal", "", "path to write the run journal (default ~/.helix/runs/<run-id>.jsonl)")
	cmd.Flags().BoolVar(&nonInteractive, "non-interactive", false, "fail instead of prompting for missing inputs")
	return cmd
}

func runFile(path, journalPath string, nonInteractive bool) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	absConfig, err := filepath.Abs(path)
	if err != nil {
		return err
	}

	// Resolve all prompted inputs up front, before the concurrent run begins.
	pr := inputs.NewPrompter(os.Stdin, os.Stderr, nonInteractive)
	if err := inputs.ResolveInto(cfg.Pipelines, nil, pr); err != nil {
		return err
	}

	if journalPath == "" {
		journalPath = defaultJournalPath(cfg.Name)
	}
	w, err := journal.Create(journalPath)
	if err != nil {
		return err
	}
	defer w.Close()
	if err := w.Append(journal.Event{
		Type:       journal.EventRunStarted,
		RunID:      newRunID(cfg.Name),
		Name:       cfg.Name,
		ConfigPath: absConfig,
	}); err != nil {
		return err
	}
	fmt.Printf("Journal: %s\n", journalPath)

	return execute(cfg, w, journalPath, engine.RunOptions{Observer: journalObserver(w)})
}

// execute runs cfg against Jenkins under a Ctrl-C-cancellable context, writing
// progress to w. It is shared by `run` and `resume`; opts carries any seed/
// resume state. It records run_finished only on an uninterrupted completion.
func execute(cfg *config.Config, w *journal.Writer, journalPath string, opts engine.RunOptions) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	client := jenkins.New(cfg.Jenkins.URL, os.Getenv(envJenkinsUser), os.Getenv(envJenkinsToken))

	fmt.Printf("Running %q: %d pipeline(s), concurrency %d, on_failure=%s\n",
		cfg.Name, len(cfg.Pipelines), effectiveConcurrency(cfg), cfg.FailurePolicy())

	// Render a live, in-place table of every pipeline's state alongside whatever
	// observer the caller supplied (the journal writer).
	prog := newProgress(cfg, os.Stdout)
	opts.Observer = chainObservers(opts.Observer, prog.observe)
	prog.start()

	state, err := engine.Run(ctx, cfg, client, opts)
	prog.stop()
	if err != nil {
		return err
	}
	summary := report.Summarize(cfg, state)
	fmt.Print("\n" + summary.String())

	if ctx.Err() != nil {
		fmt.Printf("\nInterrupted. Resume with:\n  helix resume %s\n", journalPath)
		return fmt.Errorf("run interrupted")
	}
	_ = w.Append(journal.Event{Type: journal.EventRunFinished})

	notifyOutcome(ctx, cfg, summary)
	if !summary.Succeeded {
		return fmt.Errorf("run did not complete successfully")
	}
	return nil
}

// notifyOutcome dispatches completion notifications, warning (not failing) on
// delivery errors.
func notifyOutcome(ctx context.Context, cfg *config.Config, summary report.Summary) {
	if len(cfg.Notify) == 0 {
		return
	}
	ev := notify.EventSuccess
	if !summary.Succeeded {
		ev = notify.EventFailure
	}
	title := fmt.Sprintf("helix: run %q %s", cfg.Name, ev)
	for _, err := range notify.Dispatch(ctx, cfg.Notify, ev, title, summary.String(), nil) {
		fmt.Fprintf(os.Stderr, "helix: notification failed: %v\n", err)
	}
}

func effectiveConcurrency(cfg *config.Config) int {
	if cfg.Concurrency <= 0 {
		return 4
	}
	return cfg.Concurrency
}
