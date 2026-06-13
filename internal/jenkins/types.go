// Package jenkins is a minimal Jenkins REST client: it triggers parameterized
// builds and tracks them from queue item to final result, using a CSRF crumb
// and API-token auth. It intentionally depends only on net/http.
package jenkins

// crumbResponse is the payload of GET /crumbIssuer/api/json.
type crumbResponse struct {
	CrumbRequestField string `json:"crumbRequestField"`
	Crumb             string `json:"crumb"`
}

// queueItem is the (partial) payload of a /queue/item/<id>/api/json poll.
//
// While the item is waiting, Executable is nil and Why explains the wait. Once
// Jenkins starts the build, Executable points at the build. If the item is
// cancelled before it runs, Cancelled is true.
type queueItem struct {
	Executable *executable `json:"executable"`
	Cancelled  bool        `json:"cancelled"`
	Why        string      `json:"why"`
}

type executable struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// Build is the (partial) payload of a build's api/json, and the result helix
// reports for a pipeline.
type Build struct {
	Building bool   `json:"building"`
	Result   string `json:"result"` // SUCCESS | FAILURE | UNSTABLE | ABORTED (empty while building)
	Number   int    `json:"number"`
	URL      string `json:"url"`
}

// Build result constants as returned by Jenkins.
const (
	ResultSuccess  = "SUCCESS"
	ResultFailure  = "FAILURE"
	ResultUnstable = "UNSTABLE"
	ResultAborted  = "ABORTED"
)
