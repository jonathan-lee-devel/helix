package jenkins

import (
	"context"
	"encoding/json"
	"net/http"
)

// getCrumb returns the cached CSRF crumb, fetching it on first use. Jenkins
// instances with CSRF protection disabled return 404 here; that is treated as
// "no crumb needed" (a nil crumb), not an error.
func (c *Client) getCrumb(ctx context.Context) (*crumbResponse, error) {
	c.mu.Lock()
	cached := c.crumb
	c.mu.Unlock()
	if cached != nil {
		return cached, nil
	}

	resp, err := c.attempt(ctx, http.MethodGet, c.baseURL+"/crumbIssuer/api/json", nil, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		drain(resp)
		empty := &crumbResponse{} // CSRF disabled; cache the negative result
		c.mu.Lock()
		c.crumb = empty
		c.mu.Unlock()
		return empty, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, httpErr("fetch crumb", resp)
	}
	var cr crumbResponse
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		resp.Body.Close()
		return nil, err
	}
	resp.Body.Close()

	c.mu.Lock()
	c.crumb = &cr
	c.mu.Unlock()
	return &cr, nil
}
