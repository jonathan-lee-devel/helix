package jenkins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeJenkins emulates the slice of the Jenkins REST API helix uses: crumb
// issuance, buildWithParameters (returning a queue Location), a queue item that
// transitions to a build after N polls, and a build that finishes after N polls.
type fakeJenkins struct {
	mu sync.Mutex

	requireCrumb bool
	crumbField   string

	queuePolls  int
	buildAfter  int // promote queue->build after this many queue polls
	buildPolls  int
	finishAfter int // finish build after this many build polls
	finalResult string
	triggered   bool
}

// isTrigger reports whether path is one of the two build-start endpoints:
// /build (no parameters) or /buildWithParameters (with parameters).
func isTrigger(path string) bool {
	return strings.HasSuffix(path, "/build") || strings.HasSuffix(path, "/buildWithParameters")
}

func newFake() *fakeJenkins {
	return &fakeJenkins{
		requireCrumb: true,
		crumbField:   "Jenkins-Crumb",
		buildAfter:   2,
		finishAfter:  2,
		finalResult:  ResultSuccess,
	}
}

func (f *fakeJenkins) handler(t *testing.T, base *string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/crumbIssuer/api/json":
			if !f.requireCrumb {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(crumbResponse{CrumbRequestField: f.crumbField, Crumb: "abc123"})

		case isTrigger(r.URL.Path):
			if f.requireCrumb && r.Header.Get(f.crumbField) == "" {
				http.Error(w, "no crumb", http.StatusForbidden)
				return
			}
			f.triggered = true
			r.ParseForm()
			w.Header().Set("Location", *base+"/queue/item/42/")
			w.WriteHeader(http.StatusCreated)

		case r.URL.Path == "/queue/item/42/api/json":
			f.queuePolls++
			if f.queuePolls >= f.buildAfter {
				json.NewEncoder(w).Encode(queueItem{Executable: &executable{Number: 7, URL: *base + "/job/x/7/"}})
			} else {
				json.NewEncoder(w).Encode(queueItem{Why: "waiting for executor"})
			}

		case r.URL.Path == "/job/x/7/api/json":
			f.buildPolls++
			if f.buildPolls >= f.finishAfter {
				json.NewEncoder(w).Encode(Build{Building: false, Result: f.finalResult, Number: 7, URL: *base + "/job/x/7/"})
			} else {
				json.NewEncoder(w).Encode(Build{Building: true, Number: 7, URL: *base + "/job/x/7/"})
			}

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func TestTriggerAndTrackSuccess(t *testing.T) {
	f := newFake()
	var base string
	srv := httptest.NewServer(f.handler(t, &base))
	defer srv.Close()
	base = srv.URL

	c := New(srv.URL, "user", "token", WithHTTPClient(srv.Client()))
	ctx := context.Background()

	queueURL, err := c.Trigger(ctx, "x", map[string]string{"BRANCH": "main"})
	if err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	if !strings.HasSuffix(queueURL, "/queue/item/42/") {
		t.Fatalf("unexpected queue URL %q", queueURL)
	}

	buildURL, err := c.WaitForBuild(ctx, queueURL, time.Millisecond)
	if err != nil {
		t.Fatalf("WaitForBuild: %v", err)
	}
	if !strings.HasSuffix(buildURL, "/job/x/7/") {
		t.Fatalf("unexpected build URL %q", buildURL)
	}

	build, err := c.WaitForResult(ctx, buildURL, time.Millisecond)
	if err != nil {
		t.Fatalf("WaitForResult: %v", err)
	}
	if build.Result != ResultSuccess {
		t.Fatalf("got result %q, want SUCCESS", build.Result)
	}
}

func TestTriggerEndpointSelection(t *testing.T) {
	// An unparameterized job must use /build; Jenkins 400s if /buildWithParameters
	// is used against a job with no parameters.
	for _, tc := range []struct {
		name   string
		params map[string]string
		want   string
	}{
		{"no params", nil, "/build"},
		{"empty params", map[string]string{}, "/build"},
		{"with params", map[string]string{"BRANCH": "main"}, "/buildWithParameters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var base, gotPath string
			h := func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/crumbIssuer/api/json":
					json.NewEncoder(w).Encode(crumbResponse{CrumbRequestField: "Jenkins-Crumb", Crumb: "abc"})
				case isTrigger(r.URL.Path):
					gotPath = r.URL.Path
					w.Header().Set("Location", base+"/queue/item/42/")
					w.WriteHeader(http.StatusCreated)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}
			srv := httptest.NewServer(http.HandlerFunc(h))
			defer srv.Close()
			base = srv.URL

			c := New(srv.URL, "u", "t", WithHTTPClient(srv.Client()))
			if _, err := c.Trigger(context.Background(), "x", tc.params); err != nil {
				t.Fatalf("Trigger: %v", err)
			}
			if !strings.HasSuffix(gotPath, tc.want) {
				t.Fatalf("triggered %q, want suffix %q", gotPath, tc.want)
			}
		})
	}
}

func TestTrackFailureResult(t *testing.T) {
	f := newFake()
	f.finalResult = ResultFailure
	var base string
	srv := httptest.NewServer(f.handler(t, &base))
	defer srv.Close()
	base = srv.URL

	c := New(srv.URL, "user", "token", WithHTTPClient(srv.Client()))
	ctx := context.Background()

	queueURL, err := c.Trigger(ctx, "x", nil)
	if err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	buildURL, err := c.WaitForBuild(ctx, queueURL, time.Millisecond)
	if err != nil {
		t.Fatalf("WaitForBuild: %v", err)
	}
	build, err := c.WaitForResult(ctx, buildURL, time.Millisecond)
	if err != nil {
		t.Fatalf("WaitForResult: %v", err)
	}
	if build.Result != ResultFailure {
		t.Fatalf("got result %q, want FAILURE", build.Result)
	}
}

func TestCrumbRefreshedOn403(t *testing.T) {
	// First trigger attempt with a stale crumb 403s; client should refresh and retry.
	var base string
	var mu sync.Mutex
	servedStale := false
	h := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/crumbIssuer/api/json":
			json.NewEncoder(w).Encode(crumbResponse{CrumbRequestField: "Jenkins-Crumb", Crumb: "fresh"})
		case isTrigger(r.URL.Path):
			if !servedStale {
				servedStale = true
				http.Error(w, "stale crumb", http.StatusForbidden)
				return
			}
			w.Header().Set("Location", base+"/queue/item/42/")
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(h))
	defer srv.Close()
	base = srv.URL

	c := New(srv.URL, "u", "t", WithHTTPClient(srv.Client()))
	queueURL, err := c.Trigger(context.Background(), "x", nil)
	if err != nil {
		t.Fatalf("Trigger after refresh: %v", err)
	}
	if !strings.HasSuffix(queueURL, "/queue/item/42/") {
		t.Fatalf("unexpected queue URL %q", queueURL)
	}
}

func TestCrumbDisabled404(t *testing.T) {
	// CSRF disabled: crumbIssuer 404s, triggers must still work without a crumb header.
	var base string
	h := func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/crumbIssuer/api/json":
			http.NotFound(w, r)
		case isTrigger(r.URL.Path):
			if r.Header.Get("Jenkins-Crumb") != "" {
				t.Errorf("crumb header set when CSRF disabled")
			}
			w.Header().Set("Location", base+"/queue/item/42/")
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(h))
	defer srv.Close()
	base = srv.URL

	c := New(srv.URL, "u", "t", WithHTTPClient(srv.Client()))
	if _, err := c.Trigger(context.Background(), "x", nil); err != nil {
		t.Fatalf("Trigger with CSRF disabled: %v", err)
	}
}

func TestJobURLFolderPath(t *testing.T) {
	c := New("https://j.example.com/", "", "")
	got := c.jobURL("services/auth/build")
	want := "https://j.example.com/job/services/job/auth/job/build"
	if got != want {
		t.Fatalf("jobURL = %q, want %q", got, want)
	}
}
