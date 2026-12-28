// Tests for the -all-repos sweep, through the same fake gh as the
// repository and org audits.

package github_test

import (
	"strconv"
	"strings"
	"testing"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen/internal/github"
)

// TestOrgReposSkipsArchived: archived repositories are left out — GitHub
// freezes their settings, so every fixable check would fail forever against a
// write the API refuses.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestOrgReposSkipsArchived(t *testing.T) {
	stubGH(t, map[string]stubResponse{
		"GET orgs/test-org/repos?per_page=100&type=all": {
			Body: `[{"name": "zeta", "archived": false}, {"name": "old", "archived": true},` +
				`{"name": "alpha", "archived": false}]`,
		},
	})

	repos, err := connect(t).OrgRepos(t.Context(), testOrg)
	if err != nil {
		t.Fatalf("OrgRepos: %v", err)
	}

	if got := strings.Join(repos, " "); got != "test-org/alpha test-org/zeta" {
		t.Errorf("OrgRepos = %q, want the two live repositories, sorted", got)
	}
}

// TestOrgReposPaginates: the sweep reads every page, not the first: the
// server serves the 140 entries on one page with a Link to an empty second,
// and what this pins is that the Link is followed and nothing truncates.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestOrgReposPaginates(t *testing.T) {
	const total = 140

	entries := make([]string, 0, total)
	for index := range total {
		entries = append(entries, `{"name": "repo`+strconv.Itoa(index)+`", "archived": false}`)
	}

	logPath := stubGH(t, map[string]stubResponse{
		"GET orgs/test-org/repos?per_page=100&type=all": {Body: "[" + strings.Join(entries, ",") + "]"},
	})

	repos, err := connect(t).OrgRepos(t.Context(), testOrg)
	if err != nil {
		t.Fatalf("OrgRepos: %v", err)
	}

	if len(repos) != total {
		t.Errorf("OrgRepos returned %d repositories, want all %d — a sweep must not stop at a page",
			len(repos), total)
	}

	log, err := xos.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading call log: %v", err)
	}

	if !strings.Contains(string(log), secondPage("GET orgs/test-org/repos?per_page=100&type=all")) {
		t.Error("the repository listing must follow the Link to the next page")
	}
}

// TestOrgReposUnreadable: a token that cannot list the organization's
// repositories fails the run rather than sweeping an empty set — zero
// repositories audited must never report as zero problems.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestOrgReposUnreadable(t *testing.T) {
	stubGH(t, map[string]stubResponse{
		"GET orgs/test-org/repos?per_page=100&type=all": {Fail: true},
	})

	if _, err := connect(t).OrgRepos(t.Context(), testOrg); err == nil {
		t.Error("an unreadable repository list must be an error, not an empty sweep")
	}
}

// TestAuditManyTagsTargets: every finding and change carries the target it
// came from, the organization first and the repositories in the order given.
// Without the tag a sweep's report says which checks failed but not where.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestAuditManyTagsTargets(t *testing.T) {
	stubGH(t, compliantOrgResponses())

	findings, _ := connect(t).AuditMany(t.Context(), testOrg, []string{"test-org/alpha", "test-org/beta"}, nil)

	if len(findings) == 0 {
		t.Fatal("no findings")
	}

	seen := []string{}

	for _, finding := range findings {
		if finding.Target == "" {
			t.Fatalf("%s carries no target", finding.Check)
		}

		if len(seen) == 0 || seen[len(seen)-1] != finding.Target {
			seen = append(seen, finding.Target)
		}
	}

	want := "org test-org test-org/alpha test-org/beta"
	if got := strings.Join(seen, " "); got != want {
		t.Errorf("target order = %q, want %q", got, want)
	}
}

// enforcedConfig422 is gh's verbatim refusal when an organization code
// security configuration owns the setting a repository write tried to change.
const enforcedConfig422 = "gh: An enforced security configuration prevented modifying dependabot " +
	"security updates enablement. Contact your organization owner for details. (HTTP 422)"

// TestOrgEnforcedWriteNamesTheOrg: this refusal is not a failure to apply, it
// is a statement that the repository endpoint is the wrong place — every
// attempt will fail identically while the configuration stands. Reported as a
// generic apply error it reads like a token or outage problem, which is how it
// went unexplained on forkcloser.
//
//nolint:paralleltest // serial by design: sets the process environment.
func TestOrgEnforcedWriteNamesTheOrg(t *testing.T) {
	responses := compliantResponses()
	responses["GET repos/test/repo/automated-security-fixes"] = stubResponse{Body: `{"enabled": true}`}
	responses["DELETE repos/test/repo/automated-security-fixes"] = stubResponse{Stderr: enforcedConfig422}

	stubGH(t, responses)

	_, changes := connect(t).Audit(t.Context(), "test/repo", nil)

	var planned *github.Change

	for index, change := range changes {
		if change.Check == "dependabot-security-updates" {
			planned = &changes[index]
		}
	}

	if planned == nil {
		t.Fatal("no change planned for the enabled setting")
	}

	err := planned.Apply(t.Context())
	if err == nil || !strings.Contains(err.Error(), "enforced organization code security configuration") {
		t.Fatalf("Apply = %v, want an org-enforced refusal", err)
	}

	if !strings.Contains(err.Error(), "-org test") {
		t.Errorf("the error must point at the organization that owns the setting, got: %v", err)
	}
}
