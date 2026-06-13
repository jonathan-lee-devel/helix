package jenkins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// getJSON fetches url+"api/json" and decodes it into v. url is expected to end
// in "/".
func (c *Client) getJSON(ctx context.Context, base string, v any) error {
	resp, err := c.do(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/json", nil, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return httpErr("GET "+base, resp)
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

// WaitForBuild polls a queue item until Jenkins promotes it to a running build,
// returning the build URL. It returns an error if the item is cancelled or the
// context is done.
func (c *Client) WaitForBuild(ctx context.Context, queueURL string, interval time.Duration) (string, error) {
	for {
		var qi queueItem
		if err := c.getJSON(ctx, queueURL, &qi); err != nil {
			return "", fmt.Errorf("poll queue item %s: %w", queueURL, err)
		}
		switch {
		case qi.Cancelled:
			return "", fmt.Errorf("queue item %s was cancelled", queueURL)
		case qi.Executable != nil && qi.Executable.URL != "":
			return strings.TrimRight(qi.Executable.URL, "/") + "/", nil
		}
		if err := sleep(ctx, interval); err != nil {
			return "", err
		}
	}
}

// WaitForResult polls a build until it finishes and returns its final state.
func (c *Client) WaitForResult(ctx context.Context, buildURL string, interval time.Duration) (Build, error) {
	for {
		var b Build
		if err := c.getJSON(ctx, buildURL, &b); err != nil {
			return Build{}, fmt.Errorf("poll build %s: %w", buildURL, err)
		}
		if !b.Building && b.Result != "" {
			return b, nil
		}
		if err := sleep(ctx, interval); err != nil {
			return Build{}, err
		}
	}
}

// GetBuild fetches a build's current state once (used on resume to check whether
// an in-flight build has already finished).
func (c *Client) GetBuild(ctx context.Context, buildURL string) (Build, error) {
	var b Build
	if err := c.getJSON(ctx, buildURL, &b); err != nil {
		return Build{}, fmt.Errorf("get build %s: %w", buildURL, err)
	}
	return b, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		d = time.Second
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
