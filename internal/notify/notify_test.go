package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"helix/internal/config"
)

// fakeSender records what it was asked to send.
type fakeSender struct {
	mu    sync.Mutex
	sends []string // urls sent to
}

func (f *fakeSender) Send(ctx context.Context, url, title, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sends = append(f.sends, url)
	return nil
}

func TestDispatchMatchesEvents(t *testing.T) {
	t.Setenv("HOOK", "http://example.test/hook")
	notifiers := []config.Notify{
		{Type: config.NotifyWebhook, URLEnv: "HOOK", On: []string{config.NotifyOnFailure}},
		{Type: config.NotifyWebhook, URLEnv: "HOOK", On: []string{config.NotifyOnComplete}},
		{Type: config.NotifyWebhook, URLEnv: "HOOK", On: []string{config.NotifyOnSuccess}},
	}

	// On success: the failure-only notifier must NOT fire; complete + success do.
	f := &fakeSender{}
	if errs := Dispatch(context.Background(), notifiers, EventSuccess, "t", "b", f); len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(f.sends) != 2 {
		t.Fatalf("on success, fired %d notifiers, want 2 (complete+success)", len(f.sends))
	}

	// On failure: success-only must NOT fire; complete + failure do.
	f = &fakeSender{}
	Dispatch(context.Background(), notifiers, EventFailure, "t", "b", f)
	if len(f.sends) != 2 {
		t.Fatalf("on failure, fired %d notifiers, want 2 (complete+failure)", len(f.sends))
	}
}

func TestDispatchMissingEnvIsError(t *testing.T) {
	notifiers := []config.Notify{{Type: config.NotifyWebhook, URLEnv: "UNSET_HOOK", On: []string{config.NotifyOnComplete}}}
	errs := Dispatch(context.Background(), notifiers, EventSuccess, "t", "b", &fakeSender{})
	if len(errs) != 1 {
		t.Fatalf("expected 1 error for unset env, got %v", errs)
	}
}

func TestWebhookSenderPostsJSON(t *testing.T) {
	var gotBody string
	var gotCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		buf := make([]byte, r.ContentLength)
		r.Body.Read(buf)
		gotBody = string(buf)
	}))
	defer srv.Close()

	err := WebhookSender{Client: srv.Client()}.Send(context.Background(), srv.URL, "title", "body")
	if err != nil {
		t.Fatal(err)
	}
	if gotCT != "application/json" {
		t.Errorf("content-type = %q", gotCT)
	}
	if !strings.Contains(gotBody, "title") || !strings.Contains(gotBody, "body") {
		t.Errorf("body %q missing title/body", gotBody)
	}
}
