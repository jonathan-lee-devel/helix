package jenkins

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// jobPathToURL turns a job path like "services/auth/build" into a Jenkins URL
// fragment ".../job/services/job/auth/job/build". Segments that already look
// like a "/job/" encoded path are passed through unchanged.
func (c *Client) jobURL(jobPath string) string {
	jobPath = strings.Trim(jobPath, "/")
	if strings.HasPrefix(jobPath, "job/") {
		return c.baseURL + "/" + jobPath
	}
	var b strings.Builder
	b.WriteString(c.baseURL)
	for _, seg := range strings.Split(jobPath, "/") {
		if seg == "" {
			continue
		}
		b.WriteString("/job/")
		b.WriteString(url.PathEscape(seg))
	}
	return b.String()
}

// Trigger starts a parameterized build of jobPath and returns the URL of the
// resulting queue item (from the Location response header), which is the stable
// handle helix persists for idempotent tracking across restarts.
func (c *Client) Trigger(ctx context.Context, jobPath string, params map[string]string) (string, error) {
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	// Jenkins rejects /buildWithParameters with 400 "is not parameterized" when a
	// job declares no parameters, so fall back to /build for unparameterized triggers.
	action := "/build"
	if len(form) > 0 {
		action = "/buildWithParameters"
	}
	endpoint := c.jobURL(jobPath) + action

	header := http.Header{}
	header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.do(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()), header)
	if err != nil {
		return "", fmt.Errorf("trigger %s: %w", jobPath, err)
	}
	// Jenkins returns 201 Created with a Location header pointing at the queue item.
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", httpErr(fmt.Sprintf("trigger %s", jobPath), resp)
	}
	loc := resp.Header.Get("Location")
	drain(resp)
	if loc == "" {
		return "", fmt.Errorf("trigger %s: no Location header in response", jobPath)
	}
	return strings.TrimRight(loc, "/") + "/", nil
}
