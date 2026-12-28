// Black-box tests of the repository audit, through the package's exported
// API and a fake gh: this test binary, copied under the name gh into a
// directory TestMain puts first on PATH, answering each test's canned
// responses. The package under test resolves "gh" on PATH exactly as it does
// for a user.

package github_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen/internal/github"
	"github.com/farcloser/limen/internal/github/githubtest"
)

const testRepo = "test/repo"

// compliantRepoJSON is a repository object that satisfies every baseline
// check answered by GET /repos/{owner}/{repo}.
const compliantRepoJSON = `{
  "private": false,
  "default_branch": "main",
  "description": "a description",
  "topics": ["tooling"],
  "has_issues": true,
  "has_wiki": false,
  "has_projects": false,
  "has_discussions": false,
  "allow_merge_commit": true,
  "allow_squash_merge": true,
  "allow_rebase_merge": true,
  "allow_auto_merge": true,
  "allow_update_branch": true,
  "allow_forking": true,
  "delete_branch_on_merge": true,
  "web_commit_signoff_required": true,
  "squash_merge_commit_title": "PR_TITLE",
  "squash_merge_commit_message": "PR_BODY",
  "security_and_analysis": {
    "secret_scanning": {"status": "enabled"},
    "secret_scanning_push_protection": {"status": "enabled"}
  }
}`

// repoWithoutSecurityBlock is the repository object as a token WITHOUT
// administration read receives it: no security_and_analysis at all.
const repoWithoutSecurityBlock = `{
  "private": false,
  "default_branch": "main",
  "description": "a description",
  "topics": [
    "tooling"
  ],
  "has_issues": true,
  "has_wiki": false,
  "has_projects": false,
  "has_discussions": false,
  "allow_merge_commit": true,
  "allow_squash_merge": true,
  "allow_rebase_merge": true,
  "allow_auto_merge": true,
  "allow_update_branch": true,
  "allow_forking": true,
  "delete_branch_on_merge": true,
  "web_commit_signoff_required": true,
  "squash_merge_commit_title": "PR_TITLE",
  "squash_merge_commit_message": "PR_BODY"
}`

// stubResponse is one canned answer of the test API server: a body, or the
// pages of a listing; a verbatim refusal line, for the 422 limen classifies
// by GitHub's prose; a 404; a 500. A listing (a GET with per_page=) served
// from one body gets a Link to an empty second page, so the log shows whether
// the code under test followed it: a test that puts what it looks for on a
// later page thereby proves the code asked for every page.
type stubResponse struct {
	Body  string
	Pages []string
	// Stderr is a verbatim gh-style failure line, served as the status it
	// names with the line as GitHub's message.
	Stderr   string
	NotFound bool
	Fail     bool
	// Times is how often a listed write is performed, when it is not once:
	// two checks whose fixes share one PUT run it twice.
	Times int
}

// connect is the run's connection, to the server the test started.
func connect(t *testing.T) *github.Connection {
	t.Helper()

	conn, err := github.Connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return conn
}

// stubGH starts an API server answering "METHOD path" keys from responses
// and points the code under test at it (GITHUB_API_URL, with a GH_TOKEN so
// no gh is asked): anything unlisted errors generically (the unverifiable
// path). Every request is logged to the returned file, "METHOD path" with a
// write's payload on the lines after it. The writes a test lists are the
// plan it expects: when the test ends, each must have been performed exactly
// its count (once unless Times says otherwise), and the server refused every
// other, so a fix grows no write a test did not assert. Setenv forbids
// t.Parallel: these tests are serial.
func stubGH(t *testing.T, responses map[string]stubResponse) string {
	t.Helper()

	dir := t.TempDir()
	logPath := filepath.Join(dir, "calls.log")

	var mu sync.Mutex

	githubtest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		serve(w, r, responses, logPath)
	}))

	// Counted now: a test that calls stubGH again edits the same map.
	want := map[string]int{}

	for key, response := range responses {
		if isWriteKey(key) {
			want[key] += max(response.Times, 1)
		}
	}

	t.Cleanup(func() {
		if t.Failed() {
			return
		}

		log, _ := xos.ReadFile(logPath)
		for line := range strings.SplitSeq(string(log), "\n") {
			if isWriteKey(line) {
				want[line]--
			}
		}

		for key, delta := range want {
			switch {
			case delta > 0:
				t.Errorf("listed write never performed: %s", key)
			case delta < 0:
				t.Errorf("write performed %d times beyond its listing: %s", -delta, key)
			}
		}
	})

	return logPath
}

// pageParamRE is the page parameter the server adds to a Link, stripped to
// find the request's key.
var pageParamRE = regexp.MustCompile(`([?&])page=(\d+)(&?)`)

// serve answers one request from the canned responses.
func serve(w http.ResponseWriter, r *http.Request, responses map[string]stubResponse, logPath string) {
	requested := strings.TrimPrefix(r.URL.RequestURI(), "/")
	page := 1
	key := requested

	if match := pageParamRE.FindStringSubmatch(requested); match != nil {
		page, _ = strconv.Atoi(match[2])
		key = pageParamRE.ReplaceAllStringFunc(requested, func(found string) string {
			sub := pageParamRE.FindStringSubmatch(found)
			if sub[3] == "&" {
				return sub[1]
			}

			return ""
		})
	}

	key = r.Method + " " + key
	payload, _ := io.ReadAll(r.Body)
	appendLog(logPath, r.Method+" "+requested, payload)

	answer, listed := responses[key]

	switch {
	case !listed:
		http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)

		return
	case answer.NotFound:
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)

		return
	case answer.Stderr != "":
		status := http.StatusInternalServerError
		if strings.Contains(answer.Stderr, "(HTTP 422)") {
			status = http.StatusUnprocessableEntity
		}

		message, _ := json.Marshal(map[string]string{"message": answer.Stderr})
		http.Error(w, string(message), status)

		return
	case answer.Fail:
		http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)

		return
	}

	pages := answer.Pages
	if len(pages) == 0 {
		pages = []string{answer.Body}
	}

	if r.Method == http.MethodGet && strings.Contains(key, "per_page=") && len(pages) == 1 {
		pages = append(pages, emptyPage(pages[0]))
	}

	if page > len(pages) {
		http.Error(w, `{"message":"no such page"}`, http.StatusNotFound)

		return
	}

	if page < len(pages) {
		separator := "&"
		if !strings.Contains(requested, "?") {
			separator = "?"
		}

		next := pageParamRE.ReplaceAllString(requested, "$1") + separator + "page=" + strconv.Itoa(page+1)
		next = strings.ReplaceAll(strings.ReplaceAll(next, "?&", "?"), "&&", "&")
		w.Header().Set("Link", "<https://"+r.Host+"/"+next+`>; rel="next"`)
	}

	body := pages[page-1]
	if body == "" && r.Method != http.MethodGet {
		// A write answers with the object it wrote; the client decodes it.
		body = "{}"
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

// secondPage is the call that reads a listing's second page: the client
// sends a query with its parameters sorted by name.
func secondPage(call string) string {
	path, query, _ := strings.Cut(call, "?")

	values, err := url.ParseQuery(query)
	if err != nil {
		panic(err)
	}

	values.Set("page", "2")

	return path + "?" + values.Encode()
}

// emptyPage is a listing's page with nothing on it, in the shape of its
// first page: an empty array, or the object with its arrays emptied.
func emptyPage(first string) string {
	trimmed := strings.TrimSpace(first)
	if strings.HasPrefix(trimmed, "[") {
		return "[]"
	}

	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &object); err != nil {
		return "[]"
	}

	for name, value := range object {
		switch {
		case strings.HasPrefix(strings.TrimSpace(string(value)), "["):
			object[name] = json.RawMessage("[]")
		case name == "total_count":
			object[name] = json.RawMessage("0")
		}
	}

	out, _ := json.Marshal(object)

	return string(out)
}

// appendLog records one request and, for a write, its payload.
func appendLog(logPath, line string, payload []byte) {
	logFile, err := xos.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}

	defer func() { _ = logFile.Close() }()

	_, _ = fmt.Fprintln(logFile, line)

	if len(payload) > 0 {
		_, _ = logFile.Write(payload)
		_, _ = fmt.Fprintln(logFile)
	}
}

// isWriteKey tells a write's stub key (and its log line, the same text) from
// a read's and from a logged payload.
func isWriteKey(key string) bool {
	for _, prefix := range []string{"POST ", "PUT ", "PATCH ", "DELETE "} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}

	return false
}

// compliantResponses answers every audited endpoint with baseline-satisfying
// values.
func compliantResponses() map[string]stubResponse {
	return map[string]stubResponse{
		"GET repos/test/repo":                                 {Body: compliantRepoJSON},
		"GET repos/test/repo/contents/.repository.yaml":       {NotFound: true},
		"GET repos/test/repo/vulnerability-alerts":            {Body: ""},
		"GET repos/test/repo/automated-security-fixes":        {Body: `{"enabled": false}`},
		"GET repos/test/repo/private-vulnerability-reporting": {Body: `{"enabled": true}`},
		"GET repos/test/repo/actions/permissions/workflow": {
			Body: `{"default_workflow_permissions":"read","can_approve_pull_request_reviews":false}`,
		},
		"GET repos/test/repo/actions/permissions": {Body: `{"enabled":true,"allowed_actions":"selected"}`},
		"GET repos/test/repo/actions/permissions/selected-actions": {
			Body: `{"github_owned_allowed":true,"verified_allowed":false,"patterns_allowed":["farcloser/limen/.github/workflows/*@*"]}`,
		},
		"GET repos/test/repo/rulesets?per_page=100": {
			Body: `[{"id":1,"name":"limen:main","target":"branch","enforcement":"active"},{"id":2,"name":"limen:tags","target":"tag","enforcement":"active"}]`,
		},
		"GET repos/test/repo/rulesets/1": {
			Body: `{"bypass_actors":[{"actor_id":5,"actor_type":"RepositoryRole","bypass_mode":"always"}],"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":1,"dismiss_stale_reviews_on_push":true,"allowed_merge_methods":["merge","squash","rebase"]}},{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_signatures"},{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":false,"required_status_checks":[{"context":"verify (ubuntu-24.04)"}]}}]}`,
		},
		"GET repos/test/repo/rulesets/2": {
			Body: `{"bypass_actors":[{"actor_id":5,"actor_type":"RepositoryRole","bypass_mode":"always"}],"rules":[{"type":"creation"},{"type":"update"},{"type":"deletion"}]}`,
		},
		"GET repos/test/repo/actions/permissions/fork-pr-contributor-approval": {
			Body: `{"approval_policy":"first_time_contributors"}`,
		},
		"GET repos/test/repo/collaborators?affiliation=outside&per_page=100": {Body: `[]`},
		"GET repos/test/repo/hooks?per_page=100":                             {Body: `[]`},
		"GET repos/test/repo/keys?per_page=100":                              {Body: `[]`},
		"GET repos/test/repo/pages":                                          {NotFound: true},
		"GET repos/test/repo/actions/secrets?per_page=100":                   {Body: `{"total_count":0,"secrets":[]}`},
		"GET repos/test/repo/environments?per_page=100": {
			Body: `{"total_count":0,"environments":[]}`,
		},
		"GET repos/test/repo/contents/.github/workflows": {Body: `[]`},
		// Rulesets alone protect the branch: protected, and no classic protection.
		"GET repos/test/repo/branches/main": {
			Body: `{"name":"main","protected":true,"protection":{"enabled":false}}`,
		},
		// The three places GitHub resolves a community-health file from, none
		// holding one: a directory named as such a file is not one.
		"GET repos/test/repo/contents": {
			Body: `[{"name":"README.md","type":"file"},{"name":"security","type":"dir"},{"name":".github","type":"dir"}]`,
		},
		"GET repos/test/repo/contents/.github": {Body: `[{"name":"workflows","type":"dir"}]`},
		"GET repos/test/repo/contents/docs":    {NotFound: true},
		// The dashboard beside one of Renovate's own pull requests, which the
		// issues listing returns too: only the issue counts.
		"GET repos/test/repo/issues?creator=app%2Frenovate&per_page=100&state=open": {
			Body: `[{"number":12,"title":"chore(deps): update x","pull_request":{"url":"…"}},{"number":9,"title":"Dependency Dashboard"}]`,
		},
		"GET orgs/test":                    {Body: `{"login":"test"}`},
		"GET orgs/test/teams?per_page=100": {Body: `[{"slug":"agents"}]`},
		"GET repos/test/repo/teams?per_page=100": {
			Body: `[{"slug":"agents","permission":"push"}]`,
		},
	}
}

func findingByCheck(findings []github.Finding, check string) (github.Finding, bool) {
	for _, finding := range findings {
		if finding.Check == check {
			return finding, true
		}
	}

	return github.Finding{}, false
}

func TestAuditCompliant(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	stubGH(t, compliantResponses())

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	if !github.AllOK(findings) {
		for _, finding := range findings {
			if !finding.OK() {
				t.Errorf("%s: %s (%s)", finding.Check, finding.Status, finding.Message)
			}
		}
	}

	if len(changes) != 0 {
		t.Errorf("compliant repository planned %d change(s)", len(changes))
	}
}

func TestAuditNonCompliant(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	responses := compliantResponses()
	responses["GET repos/test/repo"] = stubResponse{Body: `{
	  "private": true,
	  "default_branch": "master",
	  "description": "",
	  "topics": [],
	  "has_issues": false,
	  "has_wiki": true,
	  "has_projects": false,
	  "has_discussions": false,
	  "allow_merge_commit": false,
	  "allow_squash_merge": true,
	  "allow_rebase_merge": true,
	  "allow_auto_merge": false,
	  "allow_update_branch": true,
	  "allow_forking": true,
	  "delete_branch_on_merge": false,
	  "web_commit_signoff_required": false,
	  "squash_merge_commit_title": "COMMIT_OR_PR_TITLE",
	  "squash_merge_commit_message": "COMMIT_MESSAGES",
	  "security_and_analysis": {
	    "secret_scanning": {"status": "disabled"},
	    "secret_scanning_push_protection": {"status": "disabled"}
	  }
	}`}
	responses["GET repos/test/repo/vulnerability-alerts"] = stubResponse{NotFound: true}
	// Dependabot's own PRs on: a second dependency bot beside Renovate.
	responses["GET repos/test/repo/automated-security-fixes"] = stubResponse{Body: `{"enabled": true}`}
	responses["GET repos/test/repo/rulesets?per_page=100"] = stubResponse{Body: `[]`}
	// Renovate has pull requests open but no dashboard: a PR count would pass,
	// the processing check must not.
	responses["GET repos/test/repo/issues?creator=app%2Frenovate&per_page=100&state=open"] = stubResponse{
		Body: `[{"number":12,"title":"chore(deps): update x","pull_request":{"url":"…"}}]`,
	}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	wantFail := []string{
		"merge-methods", "squash-commit-defaults", "delete-branch-on-merge", "auto-merge",
		"web-commit-signoff", "issues", "wiki", "forking", "secret-scanning",
		"secret-scanning-push-protection", "dependabot-alerts", "dependabot-security-updates",
		"ruleset-default-branch", "ruleset-version-tags", "renovate-processing", "default-branch",
	}
	for _, check := range wantFail {
		finding, found := findingByCheck(findings, check)
		if !found || finding.Status != github.StatusFail {
			t.Errorf("%s: status %v, want fail", check, finding.Status)
		}
	}

	wantAdvisory := []string{"description"}
	for _, check := range wantAdvisory {
		finding, found := findingByCheck(findings, check)
		if !found || finding.Status != github.StatusAdvisory {
			t.Errorf("%s: status %v, want advisory", check, finding.Status)
		}
	}

	// Private repository: topics do not apply.
	if finding, _ := findingByCheck(findings, "topics"); finding.Status != github.StatusOK {
		t.Errorf("topics on a private repository: %v, want ok", finding.Status)
	}

	if len(changes) == 0 {
		t.Fatal("non-compliant repository planned no changes")
	}
}

// TestLegacyBranchProtection: classic protection on the default branch is an
// advisory naming the branch, read off the branch object; rulesets alone are
// not it; the override exempts it; a branch GitHub does not have, and a read
// that fails, are unverifiable, never a pass.
func TestLegacyBranchProtection(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	const key = "GET repos/test/repo/branches/main"

	responses := compliantResponses()
	responses[key] = stubResponse{Body: `{"name":"main","protected":true,"protection":{"enabled":true}}`}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "legacy-branch-protection")
	if finding.Status != github.StatusAdvisory || !strings.Contains(finding.Message, "main") {
		t.Errorf("classic protection: %v (%s), want an advisory naming the branch", finding.Status, finding.Message)
	}

	if len(changes) != 0 {
		t.Errorf("an advisory planned %d change(s)", len(changes))
	}

	findings, _ = connect(t).Audit(t.Context(), testRepo, map[string]string{"legacy-branch-protection": "migrating"})
	if finding, _ := findingByCheck(findings, "legacy-branch-protection"); finding.Status != github.StatusOK {
		t.Errorf("exempted: %v, want ok", finding.Status)
	}

	for name, unread := range map[string]stubResponse{"no such branch": {NotFound: true}, "a failed read": {Fail: true}} {
		responses[key] = unread
		stubGH(t, responses)

		findings, _ = connect(t).Audit(t.Context(), testRepo, nil)
		if finding, _ := findingByCheck(
			findings,
			"legacy-branch-protection",
		); finding.Status != github.StatusUnverifiable {
			t.Errorf("%s: %v, want unverifiable", name, finding.Status)
		}
	}
}

// TestCommunityHealthFiles: a security policy or contribution terms of the
// repository's own are an advisory naming each path, at each place GitHub
// resolves them from and under each spelling it reads (another extension,
// another case); the owner's .github repository is their source and passes
// unread; a listing that fails, and a repository whose object was not read,
// are unverifiable.
func TestCommunityHealthFiles(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	responses := compliantResponses()
	responses["GET repos/test/repo/contents"] = stubResponse{
		Body: `[{"name":"SECURITY.md","type":"file"},{"name":"README.md","type":"file"},{"name":"contributing","type":"dir"}]`,
	}
	responses["GET repos/test/repo/contents/.github"] = stubResponse{
		Body: `[{"name":"CONTRIBUTING.rst","type":"file"},{"name":"workflows","type":"dir"}]`,
	}
	responses["GET repos/test/repo/contents/docs"] = stubResponse{
		Body: `[{"name":"contributing.md","type":"file"},{"name":"security-notes.md","type":"file"}]`,
	}
	stubGH(t, responses)

	findings, _ := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "community-health-files")
	if finding.Status != github.StatusAdvisory ||
		finding.Current != "SECURITY.md, .github/CONTRIBUTING.rst, docs/contributing.md" ||
		!strings.Contains(finding.Message, "test/.github") {
		t.Errorf("own files: %v, current %q (%s), want an advisory naming the three paths and the owner's repository",
			finding.Status, finding.Current, finding.Message)
	}

	findings, _ = connect(t).Audit(t.Context(), testRepo, map[string]string{"community-health-files": "upstream's"})
	if finding, _ := findingByCheck(findings, "community-health-files"); finding.Status != github.StatusOK {
		t.Errorf("exempted: %v, want ok", finding.Status)
	}

	responses["GET repos/test/repo/contents/.github"] = stubResponse{Fail: true}
	stubGH(t, responses)

	findings, _ = connect(t).Audit(t.Context(), testRepo, nil)
	if finding, _ := findingByCheck(findings, "community-health-files"); finding.Status != github.StatusUnverifiable {
		t.Errorf("a failed listing: %v, want unverifiable", finding.Status)
	}

	// A name is matched up to its last dot: one with a second extension is
	// not the canonical file's name. And a listing at the API's ceiling may
	// be cut short, so "none" there is not known.
	responses = compliantResponses()
	responses["GET repos/test/repo/contents"] = stubResponse{
		Body: `[{"name":"SECURITY.en.md","type":"file"},{"name":"CONTRIBUTING.md.orig","type":"file"}]`,
	}
	stubGH(t, responses)

	findings, _ = connect(t).Audit(t.Context(), testRepo, nil)
	if finding, _ := findingByCheck(findings, "community-health-files"); finding.Status != github.StatusOK {
		t.Errorf("names with a second extension: %v (%s), want ok", finding.Status, finding.Current)
	}

	responses["GET repos/test/repo/contents/docs"] = stubResponse{
		Body: "[" + strings.Repeat(`{"name":"page.md","type":"file"},`, 999) + `{"name":"page.md","type":"file"}]`,
	}
	stubGH(t, responses)

	findings, _ = connect(t).Audit(t.Context(), testRepo, nil)
	if finding, _ := findingByCheck(findings, "community-health-files"); finding.Status != github.StatusUnverifiable {
		t.Errorf("a listing at the ceiling: %v, want unverifiable", finding.Status)
	}

	// A repository the token cannot see: every listing would answer 404, as
	// an absent directory does.
	unseen := map[string]stubResponse{
		"GET repos/test/repo":               {NotFound: true},
		"GET repos/test/repo/contents":      {NotFound: true},
		"GET repos/test/repo/contents/docs": {NotFound: true},
	}
	stubGH(t, unseen)

	findings, _ = connect(t).Audit(t.Context(), testRepo, nil)
	if finding, _ := findingByCheck(findings, "community-health-files"); finding.Status != github.StatusUnverifiable {
		t.Errorf("an unread repository: %v, want unverifiable", finding.Status)
	}

	// The source repository carries the files by definition: none is read.
	log := stubGH(t, map[string]stubResponse{})

	findings, _ = connect(t).Audit(t.Context(), "test/.github", nil)
	if finding, _ := findingByCheck(findings, "community-health-files"); finding.Status != github.StatusOK {
		t.Errorf("the .github repository: %v, want ok", finding.Status)
	}

	if calls, _ := xos.ReadFile(log); strings.Contains(string(calls), "/contents") {
		t.Error("the .github repository's own files were read as shadows")
	}
}

func TestAuditUnverifiable(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	// Everything errors (a token with no access at all).
	stubGH(t, map[string]stubResponse{})

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	if len(changes) != 0 {
		t.Errorf("unverifiable audit planned %d change(s)", len(changes))
	}

	for _, finding := range findings {
		if finding.Check == "code-scanning" {
			// Opt-in and not opted in: reported ok without any API call.
			continue
		}

		if finding.Status != github.StatusUnverifiable {
			t.Errorf("%s: status %v, want unverifiable", finding.Check, finding.Status)
		}
	}

	if github.AllOK(findings) {
		t.Error("an entirely unverifiable audit must not count as passing")
	}
}

func TestApplyChanges(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	responses := compliantResponses()
	responses["PATCH repos/test/repo"] = stubResponse{}
	responses["PUT repos/test/repo/vulnerability-alerts"] = stubResponse{}
	responses["DELETE repos/test/repo/automated-security-fixes"] = stubResponse{}
	responses["GET repos/test/repo"] = stubResponse{Body: strings.NewReplacer(
		`"has_wiki": false`, `"has_wiki": true`,
		`"has_issues": true`, `"has_issues": false`,
	).Replace(compliantRepoJSON)}
	responses["GET repos/test/repo/vulnerability-alerts"] = stubResponse{NotFound: true}
	responses["GET repos/test/repo/automated-security-fixes"] = stubResponse{Body: `{"enabled": true}`}
	logPath := stubGH(t, responses)

	_, changes := connect(t).Audit(t.Context(), testRepo, nil)
	if len(changes) == 0 {
		t.Fatal("expected planned changes")
	}

	for _, planned := range changes {
		if err := planned.Apply(t.Context()); err != nil {
			t.Errorf("%s: %v", planned.Check, err)
		}
	}

	log, err := xos.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading call log: %v", err)
	}

	calls := string(log)
	if !strings.Contains(calls, "PATCH repos/test/repo") {
		t.Error("expected a consolidated PATCH of the repository object")
	}

	if !strings.Contains(calls, `"has_wiki":false`) {
		t.Error("expected the PATCH payload to turn the wiki off")
	}

	if !strings.Contains(calls, `"has_issues":true`) {
		t.Error("expected the PATCH payload to turn issues on")
	}

	if !strings.Contains(calls, "PUT repos/test/repo/vulnerability-alerts") {
		t.Error("expected Dependabot alerts to be enabled")
	}

	if !strings.Contains(calls, "DELETE repos/test/repo/automated-security-fixes") {
		t.Error("expected Dependabot security updates to be disabled (Renovate is the one bot)")
	}
}

// TestRenameDefaultBranch: a default branch named otherwise is a
// failing verdict whose fix renames it to main through the branch rename
// endpoint.
func TestRenameDefaultBranch(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	responses := compliantResponses()
	responses["POST repos/test/repo/branches/master/rename"] = stubResponse{}
	responses["GET repos/test/repo"] = stubResponse{Body: strings.Replace(
		compliantRepoJSON, `"default_branch": "main"`, `"default_branch": "master"`, 1,
	)}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	if finding, _ := findingByCheck(findings, "default-branch"); finding.Status != github.StatusFail ||
		finding.Current != "master" || finding.Desired != "main" {
		t.Fatalf("default branch master: %+v, want a failing verdict master → main", finding)
	}

	var planned *github.Change

	for i := range changes {
		if changes[i].Check == "default-branch" {
			planned = &changes[i]
		}
	}

	if planned == nil || !strings.Contains(planned.Summary, "master → main") {
		t.Fatalf("expected a planned rename, got %+v", changes)
	}

	if err := planned.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}

	log, err := xos.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading call log: %v", err)
	}

	if calls := string(log); !strings.Contains(calls, "POST repos/test/repo/branches/master/rename") ||
		!strings.Contains(calls, `"new_name":"main"`) {
		t.Errorf("expected the branch rename call, got:\n%s", calls)
	}
}

func TestOverrideExempts(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	responses := compliantResponses()
	responses["GET repos/test/repo"] = stubResponse{Body: strings.Replace(
		compliantRepoJSON, `"has_wiki": false`, `"has_wiki": true`, 1,
	)}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(
		t.Context(),
		testRepo,
		map[string]string{"wiki": "hosts the operations runbook"},
	)

	finding, found := findingByCheck(findings, "wiki")
	if !found || finding.Status != github.StatusOK {
		t.Errorf("exempted wiki check: %v, want ok", finding.Status)
	}

	if !strings.Contains(finding.Message, "hosts the operations runbook") {
		t.Errorf("exemption message should carry the reason, got %q", finding.Message)
	}

	for _, planned := range changes {
		if planned.Check == "wiki" {
			t.Error("an exempted check must not plan a change")
		}
	}
}

// TestOverrideExemptsKeepsPatchClean: an exempted check's field must not ride
// along inside the consolidated PATCH another failing check triggers — fields
// are staged when a change is PLANNED, not when the check is evaluated.
// (TestOverrideExempts alone cannot catch this: its exempted check is the
// only failing toggle, so no other change carries the payload.)
func TestOverrideExemptsKeepsPatchClean(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := compliantResponses()
	responses["PATCH repos/test/repo"] = stubResponse{}
	body := strings.Replace(compliantRepoJSON, `"has_wiki": false`, `"has_wiki": true`, 1)
	body = strings.Replace(body, `"delete_branch_on_merge": true`, `"delete_branch_on_merge": false`, 1)
	responses["GET repos/test/repo"] = stubResponse{Body: body}
	logPath := stubGH(t, responses)

	_, changes := connect(t).Audit(
		t.Context(),
		testRepo,
		map[string]string{"wiki": "hosts the operations runbook"},
	)

	for _, planned := range changes {
		if planned.Check == "wiki" {
			t.Fatal("an exempted check must not plan a change")
		}

		if err := planned.Apply(t.Context()); err != nil {
			t.Fatalf("%s: %v", planned.Check, err)
		}
	}

	log, err := xos.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	calls := string(log)
	if !strings.Contains(calls, `"delete_branch_on_merge":true`) {
		t.Error("the planned toggle must be in the consolidated PATCH")
	}

	if strings.Contains(calls, "has_wiki") {
		t.Error("the exempted check's field must not appear in any applied payload")
	}
}

// TestWorkflowFixPreservesExemptedField: the workflow-permissions PUT
// replaces both fields, so a fix triggered by one check must write the
// exempted other field back at its CURRENT value, not at the baseline.
//
//nolint:paralleltest // serial: sets the process environment.
func TestWorkflowFixPreservesExemptedField(t *testing.T) {
	responses := compliantResponses()
	responses["PUT repos/test/repo/actions/permissions/workflow"] = stubResponse{}
	responses["GET repos/test/repo/actions/permissions/workflow"] = stubResponse{
		Body: `{"default_workflow_permissions":"write","can_approve_pull_request_reviews":true}`,
	}
	logPath := stubGH(t, responses)

	_, changes := connect(t).Audit(t.Context(), testRepo, map[string]string{
		"actions-workflow-permissions": "release automation pushes tags",
	})

	for _, planned := range changes {
		if planned.Check == "actions-workflow-permissions" {
			t.Fatal("an exempted check must not plan a change")
		}

		if planned.Check == "actions-approve-pull-requests" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	calls := string(log)

	if !strings.Contains(calls, `"can_approve_pull_request_reviews":false`) {
		t.Error("the failing field must move to the baseline")
	}

	if !strings.Contains(calls, `"default_workflow_permissions":"write"`) {
		t.Error("the exempted field must keep its current value in the PUT")
	}
}

// TestRulesetsBeyondFirstPage: the canonical rulesets sit on the second page
// of the listing, behind a full page of others. The listing is read whole,
// so both are found and reconciled — never reported absent and re-created.
func TestRulesetsBeyondFirstPage(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	entries := make([]string, 100)
	for i := range entries {
		entries[i] = fmt.Sprintf(`{"id":%d,"name":"other-%d","target":"branch","enforcement":"active"}`, i+10, i)
	}

	responses := compliantResponses()
	canonical := responses["GET repos/test/repo/rulesets?per_page=100"].Body
	responses["GET repos/test/repo/rulesets?per_page=100"] = stubResponse{
		Pages: []string{"[" + strings.Join(entries, ",") + "]", canonical},
	}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	for _, check := range []string{"ruleset-default-branch", "ruleset-version-tags"} {
		if finding, found := findingByCheck(findings, check); !found || finding.Status != github.StatusOK {
			t.Errorf("%s on the second page: %v (%s), want ok", check, finding.Status, finding.Message)
		}
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" || planned.Check == "ruleset-version-tags" {
			t.Errorf("%s: a change was planned for a ruleset that exists on a later page", planned.Check)
		}
	}
}

// listPaths are the list endpoints an audit of one repository and its
// organization reads, as the stub logs them. Every one must be read whole:
// a page is not an inventory.
var listPaths = []string{ //nolint:gochecknoglobals // test table.
	"GET repos/test/repo/rulesets?per_page=100",
	"GET repos/test/repo/collaborators?affiliation=outside&per_page=100",
	"GET repos/test/repo/hooks?per_page=100",
	"GET repos/test/repo/keys?per_page=100",
	"GET repos/test/repo/issues?creator=app%2Frenovate&per_page=100&state=open",
	"GET repos/test/repo/teams?per_page=100",
	"GET repos/test/repo/actions/secrets?per_page=100",
	"GET repos/test/repo/environments?per_page=100",
	"GET orgs/test/teams?per_page=100",
	"GET orgs/test-org/members?per_page=100&role=admin",
	"GET orgs/test-org/hooks?per_page=100",
	"GET orgs/test-org/teams?per_page=100",
	"GET orgs/test-org/teams/agents/members?per_page=100",
	"GET orgs/test-org/teams/agents/repos?per_page=100",
	"GET orgs/test-org/repos?per_page=100&type=all",
	"GET orgs/test-org/personal-access-tokens?per_page=100",
	"GET orgs/test-org/code-security/configurations?per_page=100",
	"GET orgs/test-org/actions/runners?per_page=100",
	"GET orgs/test-org/actions/secrets?per_page=100",
	"GET orgs/test-org/installations?per_page=100",
}

// TestEveryListingPaginates: an audit of a repository and of its organization
// follows every list it reads to its last page: the server links each
// listing's first page to an empty second one, and the log must show the
// second page fetched for every listing; no list is read as one page.
func TestEveryListingPaginates(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := compliantResponses()
	maps.Copy(responses, compliantOrgResponses())
	logPath := stubGH(t, responses)

	connect(t).Audit(t.Context(), testRepo, nil)
	connect(t).AuditOrg(t.Context(), testOrg, map[string]string{"org-admins": "alice is the org"})

	log, err := xos.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading call log: %v", err)
	}

	calls := strings.Split(strings.TrimSpace(string(log)), "\n")

	for _, want := range listPaths {
		if !slices.Contains(calls, want) {
			t.Errorf("listing not read: want a call %q", want)
		}

		if !slices.Contains(calls, secondPage(want)) {
			t.Errorf("listing not read whole: want its second page %q", secondPage(want))
		}
	}

	for _, call := range calls {
		if strings.HasPrefix(call, "GET ") && strings.Contains(call, "per_page=") &&
			!strings.Contains(call, "page=2") &&
			!slices.Contains(calls, secondPage(call)) {
			t.Errorf("a list fetched as one page: %q", call)
		}
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	path := filepath.Join(dir, filepath.FromSlash(github.OverridePath))

	write := func(content string) {
		if err := xos.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Missing file: no exceptions (an empty, non-nil map), no error.
	missing, err := github.LoadOverrides(t.TempDir())
	if err != nil || len(missing) != 0 {
		t.Errorf("missing file: overrides %v, err %v", missing, err)
	}

	write("# comment\n\nwiki: hosts the runbook\npages: marketing site\n")

	overrides, err := github.LoadOverrides(dir)
	if err != nil {
		t.Fatalf("valid file: %v", err)
	}

	if overrides["wiki"] != "hosts the runbook" || overrides["pages"] != "marketing site" {
		t.Errorf("parsed overrides: %v", overrides)
	}

	write("nonsense-check: because\n")

	if _, err = github.LoadOverrides(dir); err == nil {
		t.Error("unknown check identifier must fail the file")
	}

	write("wiki:\n")

	if _, err = github.LoadOverrides(dir); err == nil {
		t.Error("an exception without a reason must fail the file")
	}

	// Inline comments are YAML-legal and editors highlight them as such: the
	// parser must treat them as commentary — and a comment-only reason is
	// still no reason.
	write("wiki: hosts the runbook  # revisit\n")

	overrides, err = github.LoadOverrides(dir)
	if err != nil || overrides["wiki"] != "hosts the runbook" {
		t.Errorf("inline comments: overrides %v, err %v", overrides, err)
	}

	write("wiki: # todo write a reason\n")

	if _, err := github.LoadOverrides(dir); err == nil {
		t.Error("a comment-only reason must fail the file")
	}
}

func TestInferRepo(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		remote string
		want   string
		wantOK bool
	}{
		{name: "ssh", remote: "git@github.com:farcloser/limen.git", want: "farcloser/limen", wantOK: true},
		{name: "https", remote: "https://github.com/farcloser/limen", want: "farcloser/limen", wantOK: true},
		{
			name:   "https with .git",
			remote: "https://github.com/farcloser/limen.git",
			want:   "farcloser/limen",
			wantOK: true,
		},
		{name: "not github", remote: "https://gitlab.com/x/y.git", wantOK: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			for _, args := range [][]string{
				{"init", "--quiet"},
				{"remote", "add", "origin", testCase.remote},
			} {
				gitCmd := exec.Command(
					"git",
					append([]string{"-C", dir}, args...)...,
				)
				if out, gitErr := gitCmd.CombinedOutput(); gitErr != nil {
					t.Fatalf("git %v: %v: %s", args, gitErr, out)
				}
			}

			slug, err := github.InferRepo(t.Context(), dir)

			if testCase.wantOK && (err != nil || slug != testCase.want) {
				t.Errorf("InferRepo = %q, %v; want %q", slug, err, testCase.want)
			}

			if !testCase.wantOK && err == nil {
				t.Errorf("InferRepo = %q, want error", slug)
			}
		})
	}
}

// TestActionsDisabled: Actions switched off at the repository fails the
// allowed-actions check naming it (every required check could never run),
// and the fix enables them with the restricted policy.
func TestActionsDisabled(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	responses := compliantResponses()
	responses["PUT repos/test/repo/actions/permissions"] = stubResponse{}
	responses["PUT repos/test/repo/actions/permissions/selected-actions"] = stubResponse{}
	responses["GET repos/test/repo/actions/permissions"] = stubResponse{
		Body: `{"enabled":false,"allowed_actions":"selected"}`,
	}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, found := findingByCheck(findings, "actions-allowed")
	if !found || finding.Status != github.StatusFail || finding.Current != "disabled" {
		t.Fatalf("Actions disabled: %v %q, want fail naming it", finding.Status, finding.Current)
	}

	for _, planned := range changes {
		if planned.Check == "actions-allowed" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	if !strings.Contains(string(log), "PUT repos/test/repo/actions/permissions") ||
		!strings.Contains(string(log), `"enabled":true`) {
		t.Errorf("expected Actions to be enabled via PUT, got: %s", log)
	}
}

func TestForkPRApproval(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	responses := compliantResponses()
	responses["PUT repos/test/repo/actions/permissions/fork-pr-contributor-approval"] = stubResponse{}
	responses["GET repos/test/repo/actions/permissions/fork-pr-contributor-approval"] = stubResponse{
		Body: `{"approval_policy":"first_time_contributors_new_to_github"}`,
	}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, found := findingByCheck(findings, "actions-fork-pr-approval")
	if !found || finding.Status != github.StatusFail {
		t.Errorf("weakest approval policy: %v, want fail", finding.Status)
	}

	for _, planned := range changes {
		if planned.Check == "actions-fork-pr-approval" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, err := xos.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(log), "PUT repos/test/repo/actions/permissions/fork-pr-contributor-approval") {
		t.Error("expected the approval policy to be raised via PUT")
	}

	if !strings.Contains(string(log), `"approval_policy":"first_time_contributors"`) {
		t.Error("expected the baseline approval policy in the payload")
	}
}

func TestActionsAccessLevel(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	// Public repository: not applicable, and the endpoint is never queried.
	stubGH(t, compliantResponses())

	findings, _ := connect(t).Audit(t.Context(), testRepo, nil)
	if finding, _ := findingByCheck(findings, "actions-access-level"); finding.Status != github.StatusOK {
		t.Errorf("public repository access level: %v, want ok (not applicable)", finding.Status)
	}

	// Private repository with outside access: fail with a fix down to none.
	responses := compliantResponses()
	responses["GET repos/test/repo"] = stubResponse{
		Body: strings.Replace(compliantRepoJSON, `"private": false`, `"private": true`, 1),
	}
	responses["GET repos/test/repo/actions/permissions/access"] = stubResponse{Body: `{"access_level":"organization"}`}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)
	if finding, _ := findingByCheck(findings, "actions-access-level"); finding.Status != github.StatusFail {
		t.Errorf("private repository with organization access: %v, want fail", finding.Status)
	}

	planned := false

	for _, change := range changes {
		if change.Check == "actions-access-level" {
			planned = true
		}
	}

	if !planned {
		t.Error("expected a planned change down to access level none")
	}
}

func TestCodeScanningOptIn(t *testing.T) { //nolint:paralleltest // serial by design: sets the process environment.
	// Not opted in: ok, and the endpoint is never queried (the stub would
	// error, which would surface as unverifiable).
	stubGH(t, compliantResponses())

	findings, _ := connect(t).Audit(t.Context(), testRepo, nil)
	if finding, _ := findingByCheck(findings, "code-scanning"); finding.Status != github.StatusOK {
		t.Errorf("not opted in: %v, want ok", finding.Status)
	}

	// Opted in via the override file, not configured: fail with a fix.
	responses := compliantResponses()
	responses["PATCH repos/test/repo/code-scanning/default-setup"] = stubResponse{}
	responses["GET repos/test/repo/code-scanning/default-setup"] = stubResponse{Body: `{"state":"not-configured"}`}
	logPath := stubGH(t, responses)

	optIn := map[string]string{"code-scanning": "this repo parses untrusted input"}

	findings, changes := connect(t).Audit(t.Context(), testRepo, optIn)
	if finding, _ := findingByCheck(findings, "code-scanning"); finding.Status != github.StatusFail {
		t.Errorf("opted in and not configured: %v, want fail (opt-in must not read as exemption)", finding.Status)
	}

	for _, planned := range changes {
		if planned.Check == "code-scanning" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	if !strings.Contains(string(log), "PATCH repos/test/repo/code-scanning/default-setup") {
		t.Error("expected default setup to be configured via PATCH")
	}

	// Opted in and configured: ok, nothing to write.
	delete(responses, "PATCH repos/test/repo/code-scanning/default-setup")
	responses["GET repos/test/repo/code-scanning/default-setup"] = stubResponse{Body: `{"state":"configured"}`}
	stubGH(t, responses)

	findings, _ = connect(t).Audit(t.Context(), testRepo, optIn)
	if finding, _ := findingByCheck(findings, "code-scanning"); finding.Status != github.StatusOK {
		t.Errorf("opted in and configured: %v, want ok", finding.Status)
	}
}

func TestOutsideCollaborators(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := compliantResponses()
	responses["GET repos/test/repo/collaborators?affiliation=outside&per_page=100"] = stubResponse{
		Body: `[{"login":"drifter","role_name":"admin","permissions":{"push":true,"maintain":true,"admin":true}},` +
			`{"login":"reader","role_name":"read","permissions":{"push":false,"maintain":false,"admin":false}}]`,
	}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, found := findingByCheck(findings, "outside-collaborators")
	if !found || finding.Status != github.StatusAdvisory {
		t.Errorf("outside collaborator with admin: %v, want advisory", finding.Status)
	}

	if !strings.Contains(finding.Current, "drifter") || strings.Contains(finding.Current, "reader") {
		t.Errorf("advisory should name only the elevated collaborator, got %q", finding.Current)
	}

	for _, planned := range changes {
		if planned.Check == "outside-collaborators" {
			t.Error("people are never auto-fixed: no change may be planned")
		}
	}
}

func TestRulesetContextPreservation(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	// limen:main is missing non_fast_forward but carries the project's own
	// status-check context: the reconcile payload must preserve it and must not
	// inject the canonical defaults.
	responses := compliantResponses()
	responses["PUT repos/test/repo/rulesets/1"] = stubResponse{}
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request"},{"type":"deletion"},` +
			`{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"my-ci"}]}}]}`,
	}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail {
		t.Fatalf("ruleset missing a rule: %v, want fail", finding.Status)
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	payload := string(log)

	if !strings.Contains(payload, `"context":"my-ci"`) {
		t.Error("reconcile must preserve the project's own status-check contexts")
	}

	if strings.Contains(payload, `"context":"gate"`) {
		t.Error("reconcile must not replace project contexts with the canonical default")
	}
}

// gateWorkflowResponse is the contents-API answer for a ci.yaml that carries
// the gate job, the shape every create-path test needs to read as canonical.
func gateWorkflowResponse() stubResponse {
	return stubResponse{
		Body: `{"type":"file","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString(
			[]byte("jobs:\n  verify:\n    runs-on: x\n  gate:\n    needs: verify\n"),
		) + `"}`,
	}
}

// securityWorkflowResponse is the contents-API answer for a security.yaml that
// carries the security job: the lane's one check, required where it exists.
func securityWorkflowResponse() stubResponse {
	return stubResponse{
		Body: `{"type":"file","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString(
			[]byte("jobs:\n  security:\n    runs-on: x\n"),
		) + `"}`,
	}
}

// A ruleset requiring the gate alone, on a repository whose default branch
// carries the security lane, is missing the check that makes a vulnerability
// block a merge: the audit fails it and the reconcile adds the context.
//
//nolint:paralleltest // serial: sets the process environment.
func TestRulesetRequiresSecurityWithLane(t *testing.T) {
	responses := compliantResponses()
	responses["PUT repos/test/repo/rulesets/1"] = stubResponse{}
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":1,"dismiss_stale_reviews_on_push":true,"allowed_merge_methods":["merge","squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"gate"}]}}]}`,
	}
	responses["GET repos/test/repo/contents/.github/workflows/ci.yaml"] = gateWorkflowResponse()
	responses["GET repos/test/repo/contents/.github/workflows/security.yaml"] = securityWorkflowResponse()
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail || !strings.Contains(finding.Message, "security") {
		t.Fatalf(
			"gate alone with a security lane: %v (%s), want fail naming the check",
			finding.Status, finding.Message,
		)
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	payload := string(log)

	if !strings.Contains(payload, `"context":"gate"`) || !strings.Contains(payload, `"context":"security"`) {
		t.Errorf("reconcile must require both the gate and the security check, got: %s", payload)
	}
}

// The reverse: a ruleset requiring the security check on a repository whose
// default branch has no lane reporting it would wait forever, so the audit
// moves it back onto the gate alone.
//
//nolint:paralleltest // serial: sets the process environment.
func TestRulesetDropsSecurityWithoutLane(t *testing.T) {
	responses := compliantResponses()
	responses["PUT repos/test/repo/rulesets/1"] = stubResponse{}
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":1,"dismiss_stale_reviews_on_push":true,"allowed_merge_methods":["merge","squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"gate"},{"context":"security"}]}}]}`,
	}
	responses["GET repos/test/repo/contents/.github/workflows/ci.yaml"] = gateWorkflowResponse()
	responses["GET repos/test/repo/contents/.github/workflows/security.yaml"] = stubResponse{NotFound: true}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail || !strings.Contains(finding.Message, "waits on it forever") {
		t.Fatalf("security required without a lane: %v (%s), want fail", finding.Status, finding.Message)
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	payload := string(log)

	if !strings.Contains(payload, `"context":"gate"`) || strings.Contains(payload, `"context":"security"`) {
		t.Errorf("reconcile must keep the gate and drop the security check, got: %s", payload)
	}
}

// Creating limen:main on a repository whose default branch carries both
// workflows requires both checks from the start.
//
//nolint:paralleltest // serial: sets the process environment.
func TestRulesetCreatesWithSecurityContext(t *testing.T) {
	responses := compliantResponses()
	responses["POST repos/test/repo/rulesets"] = stubResponse{}
	responses["GET repos/test/repo/rulesets?per_page=100"] = stubResponse{
		Body: `[{"id":2,"name":"limen:tags","target":"tag","enforcement":"active"}]`,
	}
	responses["GET repos/test/repo/contents/.github/workflows/ci.yaml"] = gateWorkflowResponse()
	responses["GET repos/test/repo/contents/.github/workflows/security.yaml"] = securityWorkflowResponse()
	logPath := stubGH(t, responses)

	_, changes := connect(t).Audit(t.Context(), testRepo, nil)

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	payload := string(log)

	if !strings.Contains(payload, `"context":"gate"`) || !strings.Contains(payload, `"context":"security"`) {
		t.Errorf("a created ruleset must require the gate and the security check, got: %s", payload)
	}
}

// No limen:main, and no gate job for it to require: the fixer must not create
// one. A pre-gate repository reached by the sweep for the first time got a
// ruleset requiring `gate` from a workflow that never reports it, and every
// pull request waited forever on "Expected". An unreadable ci.yaml (an empty
// repository) is the same case.
func TestRulesetNotCreatedWithoutGate(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	noGate := `{"type":"file","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString(
		[]byte("jobs:\n  verify:\n    runs-on: x\n"),
	) + `"}`

	// Serial by construction (the responses are process-wide state), so the
	// cases share one test instead of t.Run.
	cases := map[string]stubResponse{
		"no gate job": {Body: noGate},
		"no workflow": {NotFound: true},
	}

	for name, workflow := range cases {
		responses := compliantResponses()
		responses["GET repos/test/repo/rulesets?per_page=100"] = stubResponse{
			Body: `[{"id":2,"name":"limen:tags","target":"tag","enforcement":"active"}]`,
		}
		responses["GET repos/test/repo/contents/.github/workflows/ci.yaml"] = workflow
		logPath := stubGH(t, responses)

		findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

		finding, _ := findingByCheck(findings, "ruleset-default-branch")
		if finding.Status != github.StatusFail {
			t.Fatalf("%s: absent limen:main: %v, want fail", name, finding.Status)
		}

		if !strings.Contains(finding.Message, "gate job") {
			t.Errorf("%s: the finding must name the missing job, got: %s", name, finding.Message)
		}

		for _, planned := range changes {
			if planned.Check == "ruleset-default-branch" {
				t.Fatalf("%s: planned %q: nothing may be created without a gate job", name, planned.Summary)
			}
		}

		log, _ := xos.ReadFile(logPath)
		if strings.Contains(string(log), "POST") {
			t.Errorf("%s: no write may reach GitHub, got: %s", name, log)
		}
	}
}

// The same legacy contexts on a repository whose ci.yaml has NO gate job stay
// preserved: moving them would require a check nothing reports.
//
//nolint:paralleltest // serial: sets the process environment.
func TestRulesetKeepsLegacyContextsWithoutGate(t *testing.T) {
	responses := compliantResponses()
	responses["GET repos/test/repo/contents/.github/workflows/ci.yaml"] = stubResponse{
		Body: `{"type":"file","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString(
			[]byte("jobs:\n  verify:\n    runs-on: x\n"),
		) + `"}`,
	}
	stubGH(t, responses)

	findings, _ := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusOK {
		t.Fatalf("legacy contexts without a gate job: %v (%s), want ok (preserved)", finding.Status, finding.Message)
	}
}

func TestRulesetAllowsMergeCommits(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	// A created limen:main must allow merge commits and must NOT require linear
	// history. The two together left squash as the only usable method — GitHub
	// disables rebase merges on a signature-required branch (it cannot sign the
	// commits it rewrites), and linear history forbids merge commits — so every
	// multi-commit pull request collapsed to one commit. A merge commit is the
	// only method that lands the commits AND their signatures intact.
	responses := compliantResponses()
	responses["POST repos/test/repo/rulesets"] = stubResponse{}
	responses["GET repos/test/repo/rulesets?per_page=100"] = stubResponse{
		Body: `[{"id":2,"name":"limen:tags","target":"tag","enforcement":"active"}]`,
	}
	responses["GET repos/test/repo/contents/.github/workflows/ci.yaml"] = gateWorkflowResponse()
	logPath := stubGH(t, responses)

	_, changes := connect(t).Audit(t.Context(), testRepo, nil)

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)

	payload := string(log)
	if !strings.Contains(payload, `"merge"`) {
		t.Errorf("merge commits must be an allowed merge method, got: %s", payload)
	}

	if strings.Contains(payload, "required_linear_history") {
		t.Error("linear history must not be required: it forbids the only merge method that keeps signatures")
	}
}

func TestRulesetCreatesSingleGateContext(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	// Creating limen:main from nothing must require exactly one context — the
	// aggregate gate. Requiring the matrix legs instead bakes one repository's
	// runner list into every ruleset, and a project whose CI differs then waits
	// forever on checks nothing reports.
	responses := compliantResponses()
	responses["POST repos/test/repo/rulesets"] = stubResponse{}
	responses["GET repos/test/repo/rulesets?per_page=100"] = stubResponse{
		Body: `[{"id":2,"name":"limen:tags","target":"tag","enforcement":"active"}]`,
	}
	responses["GET repos/test/repo/contents/.github/workflows/ci.yaml"] = gateWorkflowResponse()
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail {
		t.Fatalf("absent limen:main: %v, want fail", finding.Status)
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)

	payload := string(log)
	if !strings.Contains(payload, `"context":"gate"`) {
		t.Errorf("a created ruleset must require the gate context, got: %s", payload)
	}

	if strings.Contains(payload, "verify (") {
		t.Error("a created ruleset must not name the CI matrix legs as contexts")
	}
}

func TestRulesetRequiresSignatures(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	// A limen:main that is otherwise canonical but does not require signed
	// commits is drift: the DCO trailer git-validation checks is a typed
	// assertion, not proof of authorship. The reconcile must add the rule back.
	responses := compliantResponses()
	responses["PUT repos/test/repo/rulesets/1"] = stubResponse{}
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":1,"dismiss_stale_reviews_on_push":true,"allowed_merge_methods":["merge","squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"my-ci"}]}}]}`,
	}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail {
		t.Fatalf("limen:main without required_signatures: %v, want fail", finding.Status)
	}

	if !strings.Contains(finding.Current, "required_signatures") {
		t.Errorf("the finding must name the missing rule, got %q", finding.Current)
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	if !strings.Contains(string(log), "required_signatures") {
		t.Error("the reconcile payload must carry required_signatures")
	}
}

func TestRulesetEmptyContextsFail(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := compliantResponses()
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":1,"dismiss_stale_reviews_on_push":true,"allowed_merge_methods":["merge","squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[]}}]}`,
	}
	stubGH(t, responses)

	findings, _ := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail {
		t.Errorf("required status checks with no contexts: %v, want fail", finding.Status)
	}
}

// TestRulesetKeptApprovalsFixed: a ruleset that keeps an approval across
// pushes, and nothing else wrong, fails naming the flag, and the reconcile
// sends it as true.
func TestRulesetKeptApprovalsFixed(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := compliantResponses()
	responses["PUT repos/test/repo/rulesets/1"] = stubResponse{}
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"bypass_actors":[{"actor_id":5,"actor_type":"RepositoryRole","bypass_mode":"always"}],` +
			`"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":1,` +
			`"dismiss_stale_reviews_on_push":false,"allowed_merge_methods":["merge","squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":false,` +
			`"required_status_checks":[{"context":"verify (ubuntu-24.04)"}]}}]}`,
	}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail || !strings.Contains(finding.Current, "dismiss stale reviews") {
		t.Fatalf("a ruleset keeping stale approvals: %v %q, want fail naming the flag", finding.Status, finding.Current)
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	if !strings.Contains(string(log), `"dismiss_stale_reviews_on_push":true`) {
		t.Errorf("the reconcile payload must dismiss stale reviews, got: %s", log)
	}
}

func TestRulesetStaleShapeReconciled(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	// The pre-"Fix merging" canonical shape: every required rule present — the
	// rule-presence test alone reads it as compliant — plus required_linear_history
	// and a merge-method list without "merge". On a signature-required branch
	// GitHub disables rebase, and linear history forbids merge commits, so the
	// ruleset audited clean while blocking merges. It must fail, and the
	// reconcile must drop the forbidden rule while preserving the project's
	// own status-check context.
	responses := compliantResponses()
	responses["PUT repos/test/repo/rulesets/1"] = stubResponse{}
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":1,"dismiss_stale_reviews_on_push":true,"allowed_merge_methods":["squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_linear_history"},` +
			`{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"my-ci"}]}}]}`,
	}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail {
		t.Fatalf("stale canonical ruleset: %v, want fail", finding.Status)
	}

	if !strings.Contains(finding.Current, "required_linear_history") {
		t.Errorf("the finding must name the forbidden rule, got %q", finding.Current)
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-default-branch" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	payload := string(log)

	if strings.Contains(payload, "required_linear_history") {
		t.Error("the reconcile payload must drop required_linear_history")
	}

	if !strings.Contains(payload, `"merge"`) {
		t.Errorf("the reconcile payload must allow merge commits, got: %s", payload)
	}

	if !strings.Contains(payload, `"context":"my-ci"`) {
		t.Error("the reconcile must preserve the project's own status-check contexts")
	}
}

func TestRulesetApprovalDriftFails(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	// Exactly the canonical rules, but no approval is required — the state
	// every repository was in before this became canonical. A write-level
	// identity could open a pull request, wait for its own green gate and
	// merge it with no second party involved, which is the thing the count
	// exists to prevent.
	responses := compliantResponses()
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":0,"allowed_merge_methods":["merge","squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"my-ci"}]}}]}`,
	}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail {
		t.Fatalf("zero required approvals: %v, want fail", finding.Status)
	}

	if !strings.Contains(finding.Current, "0") || !strings.Contains(finding.Desired, "1") {
		t.Errorf("the finding must name both counts, got current=%q desired=%q", finding.Current, finding.Desired)
	}

	planned := false

	for _, change := range changes {
		if change.Check == "ruleset-default-branch" {
			planned = true
		}
	}

	if !planned {
		t.Error("approval drift must plan a reconcile")
	}
}

// A pull_request rule that reports no count at all cannot prove a second
// identity is required, so absence is drift rather than a pass.
func TestRulesetApprovalAbsentFails(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := compliantResponses()
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request","parameters":{"allowed_merge_methods":["merge","squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"my-ci"}]}}]}`,
	}
	stubGH(t, responses)

	findings, _ := connect(t).Audit(t.Context(), testRepo, nil)

	if finding, _ := findingByCheck(findings, "ruleset-default-branch"); finding.Status != github.StatusFail {
		t.Fatalf("an unreported approval count: %v, want fail", finding.Status)
	}
}

func TestRulesetMergeMethodDriftFails(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	// Exactly the canonical rules, but the pull_request rule does not allow
	// merge commits: parameter drift the rule-presence test cannot see, and
	// below the floor — "merge-methods" mandates the same availability at
	// the repository level.
	responses := compliantResponses()
	responses["GET repos/test/repo/rulesets/1"] = stubResponse{
		Body: `{"rules":[{"type":"pull_request","parameters":{"required_approving_review_count":1,"dismiss_stale_reviews_on_push":true,"allowed_merge_methods":["squash","rebase"]}},` +
			`{"type":"deletion"},{"type":"non_fast_forward"},{"type":"required_signatures"},` +
			`{"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"my-ci"}]}}]}`,
	}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-default-branch")
	if finding.Status != github.StatusFail {
		t.Fatalf("merge-method drift: %v, want fail", finding.Status)
	}

	if !strings.Contains(finding.Current, "merge") {
		t.Errorf("the finding must name the missing method, got %q", finding.Current)
	}

	planned := false

	for _, change := range changes {
		if change.Check == "ruleset-default-branch" {
			planned = true
		}
	}

	if !planned {
		t.Error("merge-method drift must plan a reconcile")
	}
}

// TestDependabotAlerts404WithoutAdmin: GET /vulnerability-alerts answers
// 204/404 rather than 200/403, so "alerts are off" and "this token may not
// ask" arrive identically. Read as off, limen told a repository with seven
// open alerts that it had none enabled — a confident fail where the doctrine
// requires "what cannot be verified does not pass" to hold in both directions.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestDependabotAlerts404WithoutAdmin(t *testing.T) {
	responses := compliantResponses()
	responses["GET repos/test/repo/vulnerability-alerts"] = stubResponse{NotFound: true}
	// No security_and_analysis: exactly what a token without administration
	// read receives on the repository object.
	responses["GET repos/test/repo"] = stubResponse{Body: repoWithoutSecurityBlock}

	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), "test/repo", nil)

	finding, found := findingByCheck(findings, "dependabot-alerts")
	if !found || finding.Status != github.StatusUnverifiable {
		t.Fatalf("an unreadable alerts endpoint must be unverifiable, got %v (%s)",
			finding.Status, finding.Message)
	}

	for _, change := range changes {
		if change.Check == "dependabot-alerts" {
			t.Error("a verdict limen could not reach must plan no write")
		}
	}
}

// TestDependabotAlerts404WithAdmin: the same 404, corroborated by a repository
// object that DID carry security_and_analysis, is a genuine "off" — the check
// must still fail there, or the fix would never run for anyone.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestDependabotAlerts404WithAdmin(t *testing.T) {
	responses := compliantResponses()
	responses["GET repos/test/repo/vulnerability-alerts"] = stubResponse{NotFound: true}

	stubGH(t, responses)

	findings, _ := connect(t).Audit(t.Context(), "test/repo", nil)

	finding, found := findingByCheck(findings, "dependabot-alerts")
	if !found || finding.Status != github.StatusFail {
		t.Fatalf("alerts genuinely off must still fail, got %v (%s)", finding.Status, finding.Message)
	}
}

// The godolint case: limen:tags carries every rule but an empty bypass list,
// so no one may create a v* tag and the release push is refused. It must fail,
// and the reconcile must put the repository admins back.
//
//nolint:paralleltest // serial: sets the process environment.
func TestRulesetTagsWithoutBypassFails(t *testing.T) {
	responses := compliantResponses()
	responses["PUT repos/test/repo/rulesets/2"] = stubResponse{}
	responses["GET repos/test/repo/rulesets/2"] = stubResponse{
		Body: `{"bypass_actors":[],"rules":[{"type":"creation"},{"type":"update"},{"type":"deletion"}]}`,
	}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-version-tags")
	if finding.Status != github.StatusFail {
		t.Fatalf("an empty bypass list: %v (%s), want fail", finding.Status, finding.Message)
	}

	for _, planned := range changes {
		if planned.Check == "ruleset-version-tags" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	if !strings.Contains(string(log), `"actor_type":"RepositoryRole"`) {
		t.Error("the reconcile must write the repository-admin bypass")
	}
}

// An actor beside the admins widens who may press the release button.
//
//nolint:paralleltest // serial: sets the process environment.
func TestRulesetExtraBypassActorFails(t *testing.T) {
	responses := compliantResponses()
	responses["GET repos/test/repo/rulesets/2"] = stubResponse{
		Body: `{"bypass_actors":[{"actor_id":5,"actor_type":"RepositoryRole","bypass_mode":"always"},` +
			`{"actor_id":42,"actor_type":"Integration","bypass_mode":"always"}],` +
			`"rules":[{"type":"creation"},{"type":"update"},{"type":"deletion"}]}`,
	}
	stubGH(t, responses)

	findings, _ := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-version-tags")
	if finding.Status != github.StatusFail {
		t.Fatalf("an extra bypass actor: %v (%s), want fail", finding.Status, finding.Message)
	}
}

// GitHub omits bypass_actors for a token that is not a repository admin: the
// list cannot be judged, and nothing may be written on that reading.
//
//nolint:paralleltest // serial: sets the process environment.
func TestRulesetBypassHiddenIsUnverifiable(t *testing.T) {
	responses := compliantResponses()
	responses["GET repos/test/repo/rulesets/2"] = stubResponse{
		Body: `{"rules":[{"type":"creation"},{"type":"update"},{"type":"deletion"}]}`,
	}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "ruleset-version-tags")
	if finding.Status != github.StatusUnverifiable {
		t.Fatalf("a hidden bypass list: %v (%s), want unverifiable", finding.Status, finding.Message)
	}

	for _, change := range changes {
		if change.Check == "ruleset-version-tags" {
			t.Error("a verdict limen could not reach must plan no write")
		}
	}
}

// TestRepoAllowlistNamesLimen: a restricted repository policy whose
// allowlist does not name limen's reusable workflows fails, and the fix adds
// the pattern beside what the list carries.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestRepoAllowlistNamesLimen(t *testing.T) {
	responses := compliantResponses()
	responses["GET repos/test/repo/actions/permissions/selected-actions"] = stubResponse{
		Body: `{"github_owned_allowed":true,"verified_allowed":false,"patterns_allowed":["octo/*"]}`,
	}
	responses["PUT repos/test/repo/actions/permissions/selected-actions"] = stubResponse{}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	finding, _ := findingByCheck(findings, "actions-allowed")
	if finding.Status != github.StatusFail ||
		!strings.Contains(finding.Message, "farcloser/limen/.github/workflows/*@*") {
		t.Fatalf("an allowlist without limen: %v (%s), want fail naming the pattern", finding.Status, finding.Message)
	}

	for _, planned := range changes {
		if planned.Check == "actions-allowed" {
			if err := planned.Apply(t.Context()); err != nil {
				t.Fatalf("apply: %v", err)
			}
		}
	}

	log, _ := xos.ReadFile(logPath)
	if !strings.Contains(string(log), `"patterns_allowed":["octo/*","farcloser/limen/.github/workflows/*@*"]`) {
		t.Errorf("the fix must add the pattern beside the curated list:\n%s", log)
	}
}

// TestFarcloserNeedsNoPattern: a restricted policy admits the owner's own
// repositories, so in farcloser limen's workflows run without a pattern and
// local_only is as good as any: both pass, and nothing is planned.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestFarcloserNeedsNoPattern(t *testing.T) {
	for name, policy := range map[string]string{"selected": "selected", "local_only": "local_only"} {
		responses := map[string]stubResponse{}
		for key, value := range compliantResponses() {
			responses[strings.ReplaceAll(key, "repos/test/repo", "repos/farcloser/thing")] = value
		}

		responses["GET repos/farcloser/thing/actions/permissions"] = stubResponse{
			Body: `{"enabled":true,"allowed_actions":"` + policy + `"}`,
		}
		delete(responses, "GET repos/farcloser/thing/actions/permissions/selected-actions")
		responses["GET orgs/farcloser"] = stubResponse{Body: `{"login":"farcloser"}`}
		responses["GET orgs/farcloser/teams?per_page=100"] = stubResponse{Body: `[{"slug":"agents"}]`}
		stubGH(t, responses)

		findings, changes := connect(t).Audit(t.Context(), "farcloser/thing", nil)

		if finding, _ := findingByCheck(findings, "actions-allowed"); finding.Status != github.StatusOK {
			t.Errorf("%s in farcloser: %v (%s), want ok", name, finding.Status, finding.Message)
		}

		for _, planned := range changes {
			if planned.Check == "actions-allowed" {
				t.Errorf("%s in farcloser: a change was planned", name)
			}
		}
	}
}
