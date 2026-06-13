// Package notify sends completion notifications for a run. v1 supports a generic
// JSON webhook (compatible with Slack incoming webhooks).
package notify

import (
	"context"
	"fmt"
	"os"

	"helix/internal/config"
)

// Event is the outcome of a finished run.
type Event string

const (
	EventSuccess Event = config.NotifyOnSuccess
	EventFailure Event = config.NotifyOnFailure
)

// Sender delivers a single notification. Pluggable for testing.
type Sender interface {
	Send(ctx context.Context, url, title, body string) error
}

// Dispatch fires every configured notifier whose `on` matches ev (or contains
// "complete", which always matches). It returns one error per failed notifier;
// a notifier that does not match is skipped silently. The destination URL is
// read from each notifier's url_env environment variable.
func Dispatch(ctx context.Context, notifiers []config.Notify, ev Event, title, body string, sender Sender) []error {
	if sender == nil {
		sender = WebhookSender{}
	}
	var errs []error
	for _, n := range notifiers {
		if !matches(n.On, ev) {
			continue
		}
		url := os.Getenv(n.URLEnv)
		if url == "" {
			errs = append(errs, fmt.Errorf("notifier %s: %s is not set", n.Type, n.URLEnv))
			continue
		}
		if err := sender.Send(ctx, url, title, body); err != nil {
			errs = append(errs, fmt.Errorf("notifier %s: %w", n.Type, err))
		}
	}
	return errs
}

// matches reports whether a notifier configured with `on` should fire for ev.
func matches(on []string, ev Event) bool {
	for _, o := range on {
		if o == config.NotifyOnComplete || o == string(ev) {
			return true
		}
	}
	return false
}
