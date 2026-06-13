package jenkins

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Client talks to a single Jenkins instance.
type Client struct {
	baseURL string // normalized, no trailing slash
	user    string
	token   string
	http    *http.Client

	mu    sync.Mutex
	crumb *crumbResponse // cached CSRF crumb, lazily fetched, refreshed on 403
}

// Option configures a Client.
type Option func(*Client)

// WithHTTPClient overrides the default *http.Client (useful in tests).
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.http = h }
}

// New constructs a Client. user/token are the Jenkins username and API token;
// either may be empty for an unauthenticated instance.
func New(baseURL, user, token string, opts ...Option) *Client {
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		user:    user,
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// BaseURL returns the normalized instance URL.
func (c *Client) BaseURL() string { return c.baseURL }

// do issues an HTTP request with auth and (for mutating methods) a CSRF crumb.
// On a 403 it refreshes the crumb once and retries, since Jenkins returns 403
// when the cached crumb is stale.
func (c *Client) do(ctx context.Context, method, url string, body io.Reader, header http.Header) (*http.Response, error) {
	resp, err := c.attempt(ctx, method, url, body, header)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusForbidden && method != http.MethodGet {
		resp.Body.Close()
		c.mu.Lock()
		c.crumb = nil // force refresh
		c.mu.Unlock()
		return c.attempt(ctx, method, url, body, header)
	}
	return resp, nil
}

func (c *Client) attempt(ctx context.Context, method, url string, body io.Reader, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if c.user != "" || c.token != "" {
		req.SetBasicAuth(c.user, c.token)
	}
	if method != http.MethodGet {
		cr, err := c.getCrumb(ctx)
		if err != nil {
			return nil, err
		}
		if cr != nil && cr.CrumbRequestField != "" {
			req.Header.Set(cr.CrumbRequestField, cr.Crumb)
		}
	}
	return c.http.Do(req)
}

// drain reads and closes a response body so the connection can be reused, and
// returns the bytes for error messages.
func drain(resp *http.Response) []byte {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return b
}

func httpErr(action string, resp *http.Response) error {
	return fmt.Errorf("%s: unexpected status %s: %s", action, resp.Status, strings.TrimSpace(string(drain(resp))))
}
