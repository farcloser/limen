// Tests for what the connection asks of its transport: the rate limit
// waited for once, bounded; a server fault reported, not asked again; the
// headers every call carries.

package github_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.farcloser.world/fragglerock"

	"github.com/farcloser/limen/internal/github/githubtest"
)

// rateLimitedServer answers the organization's repository listing with the
// given status and headers once, then with the listing.
func rateLimitedServer(t *testing.T, status int, headers map[string]string) *atomic.Int32 {
	t.Helper()

	var calls atomic.Int32

	githubtest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			for name, value := range headers {
				w.Header().Set(name, value)
			}

			http.Error(w, `{"message":"slow down"}`, status)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"alpha","archived":false}]`))
	}))

	return &calls
}

// TestRateLimitRetriedOnce: a 429, and the 403 GitHub's secondary limit
// answers with, are retried once after the wait GitHub names. Serial: each
// case points the process at its own server.
func TestRateLimitRetriedOnce(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	for name, tc := range map[string]struct {
		status  int
		headers map[string]string
	}{
		"429 with Retry-After":         {http.StatusTooManyRequests, map[string]string{"Retry-After": "1"}},
		"403 with Retry-After":         {http.StatusForbidden, map[string]string{"Retry-After": "1"}},
		"403 with the limit exhausted": {http.StatusForbidden, map[string]string{"X-Ratelimit-Remaining": "0", "X-Ratelimit-Reset": "1"}},
	} {
		calls := rateLimitedServer(t, tc.status, tc.headers)

		repos, err := connect(t).OrgRepos(t.Context(), testOrg)
		if err != nil {
			t.Fatalf("%s: OrgRepos: %v", name, err)
		}

		if len(repos) != 1 || calls.Load() != 2 {
			t.Errorf("%s: repos %v after %d calls, want the listing after one retry", name, repos, calls.Load())
		}
	}
}

// TestServerFaultIsReported: a 500 is the finding's error, not a retry, and
// a 403 without a rate-limit header is a refusal, carrying GitHub's message.
func TestServerFaultIsReported(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	for name, status := range map[string]int{"500": http.StatusInternalServerError, "403": http.StatusForbidden} {
		calls := rateLimitedServer(t, status, nil)

		_, err := connect(t).OrgRepos(t.Context(), testOrg)
		if err == nil || !strings.Contains(err.Error(), "slow down") || calls.Load() != 1 {
			t.Errorf("%s: err %v after %d calls, want GitHub's message after one call", name, err, calls.Load())
		}
	}
}

// TestRateLimitRetriedOnceOnly: a limit that does not lift is reported after
// the one retry, as GitHub's refusal, not waited on again.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestRateLimitRetriedOnceOnly(t *testing.T) {
	var calls atomic.Int32

	githubtest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "1")
		http.Error(w, `{"message":"slow down"}`, http.StatusTooManyRequests)
	}))

	_, err := connect(t).OrgRepos(t.Context(), testOrg)
	if !errors.Is(err, fragglerock.ErrRateLimited) || calls.Load() != 2 {
		t.Errorf("err %v after %d calls, want the rate limit after exactly two", err, calls.Load())
	}
}

// TestRateLimitWaitIsBounded: a wait longer than the connection makes, and
// one the run has no time left for, are not begun: the refusal is the
// answer, at once.
func TestRateLimitWaitIsBounded(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	for name, tc := range map[string]struct {
		retryAfter string
		deadline   time.Duration
	}{
		"an hour asked":           {"3600", time.Minute},
		"more than the run has":   {"30", 200 * time.Millisecond},
		"the bound, and a second": {"61", time.Minute},
	} {
		var calls atomic.Int32

		githubtest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", tc.retryAfter)
			http.Error(w, `{"message":"slow down"}`, http.StatusTooManyRequests)
		}))

		ctx, cancel := context.WithTimeout(t.Context(), tc.deadline)
		started := time.Now()

		_, err := connect(t).OrgRepos(ctx, testOrg)

		cancel()

		if !errors.Is(err, fragglerock.ErrRateLimited) || calls.Load() != 1 || time.Since(started) > 5*time.Second {
			t.Errorf("%s: err %v after %d calls and %s, want the rate limit at once, asked one time",
				name, err, calls.Load(), time.Since(started))
		}
	}
}

// TestRequestHeaders: every call carries the token as a bearer, the versioned
// JSON media type and limen's user agent; GH_TOKEN wins over GITHUB_TOKEN, as
// for gh.
func TestRequestHeaders(t *testing.T) {
	var seen http.Header

	githubtest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Setenv("GH_TOKEN", "from-gh")
	t.Setenv("GITHUB_TOKEN", "from-actions")

	if _, err := connect(t).OrgRepos(t.Context(), testOrg); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"Authorization":        "Bearer from-gh",
		"Accept":               "application/vnd.github+json",
		"X-Github-Api-Version": "2022-11-28",
		"User-Agent":           "limen",
	} {
		if got := seen.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}
