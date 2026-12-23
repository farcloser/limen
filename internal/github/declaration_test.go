package github_test

import (
	"strings"
	"testing"

	"github.com/farcloser/limen/internal/github"
)

const declarationPath = "GET repos/test/repo/contents/.repository.yaml"

// declaredResponses is a compliant repository (the description "a
// description", no homepage, the one topic "tooling") whose default branch
// carries the given declaration.
func declaredResponses(declaration string) map[string]stubResponse {
	responses := compliantResponses()
	responses[declarationPath] = fileResponse(declaration)

	return responses
}

func declarationChecks() []string {
	return []string{"description", "homepage", "topics"}
}

// TestDeclarationHeld: a repository GitHub shows as it declares itself
// passes the three checks and plans nothing, whatever order GitHub lists the
// topics in.
func TestDeclarationHeld(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := declaredResponses("description: \"a description\"\ntopics:\n  - go\n  - tooling\n")
	responses["GET repos/test/repo"] = stubResponse{Body: strings.Replace(
		compliantRepoJSON, `"topics": ["tooling"]`, `"topics": ["tooling", "go"]`, 1,
	)}
	stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	for _, check := range declarationChecks() {
		if finding, found := findingByCheck(findings, check); !found || finding.Status != github.StatusOK {
			t.Errorf("%s: %+v, want ok", check, finding)
		}
	}

	if len(changes) != 0 {
		t.Errorf("a repository that is what it declares planned %+v", changes)
	}
}

// TestDeclarationDiffers: each of the three that differs from the
// declaration fails, naming both, and the fix copies the declaration: the
// description and the homepage in the one PATCH of the repository, the
// topics in a PUT of the whole list.
func TestDeclarationDiffers(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := declaredResponses("description: \"A \\\"new\\\" one: with a colon\"\n" +
		"homepage: \"https://example.org/\"\ntopics:\n  - go\n  - tooling\n")
	responses["PATCH repos/test/repo"] = stubResponse{}
	responses["PUT repos/test/repo/topics"] = stubResponse{}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	want := map[string][2]string{
		"description": {"a description", `A "new" one: with a colon`},
		"homepage":    {"(none)", "https://example.org/"},
		"topics":      {"tooling", "go tooling"},
	}
	for check, values := range want {
		finding, _ := findingByCheck(findings, check)
		if finding.Status != github.StatusFail || finding.Current != values[0] || finding.Desired != values[1] {
			t.Errorf("%s: %+v, want a failure %q → %q", check, finding, values[0], values[1])
		}
	}

	if len(changes) != len(want) {
		t.Fatalf("planned %+v, want the three and nothing else", changes)
	}

	for _, change := range changes {
		if err := change.Apply(t.Context()); err != nil {
			t.Fatalf("%s: %v", change.Check, err)
		}
	}

	log := calls(t, logPath)
	for _, payload := range []string{
		`"description":"A \"new\" one: with a colon"`,
		`"homepage":"https://example.org/"`,
		`{"names":["go","tooling"]}`,
	} {
		if !strings.Contains(log, payload) {
			t.Errorf("no write carried %s:\n%s", payload, log)
		}
	}
}

// TestDeclarationClears: a declaration without a homepage, and one with no
// topic, take what GitHub shows away: the empty string and the empty list,
// neither of which GitHub accepts as null.
func TestDeclarationClears(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := declaredResponses("description: \"a description\"\ntopics: []\n")
	responses["GET repos/test/repo"] = stubResponse{Body: strings.NewReplacer(
		`"private": false`, `"private": true`,
		`"description": "a description"`, `"description": "a description", "homepage": "https://old.example/"`,
	).Replace(compliantRepoJSON)}
	responses["PATCH repos/test/repo"] = stubResponse{}
	responses["PUT repos/test/repo/topics"] = stubResponse{}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	if finding, _ := findingByCheck(findings, "homepage"); finding.Status != github.StatusFail ||
		finding.Current != "https://old.example/" || finding.Desired != "(none)" {
		t.Errorf("homepage: %+v, want a failure towards none", finding)
	}

	if finding, _ := findingByCheck(findings, "topics"); finding.Status != github.StatusFail ||
		finding.Current != "tooling" || finding.Desired != "(none)" {
		t.Errorf("topics: %+v, want a failure towards none", finding)
	}

	for _, check := range []string{"homepage", "topics"} {
		if err := planned(t, changes, check).Apply(t.Context()); err != nil {
			t.Fatalf("%s: %v", check, err)
		}
	}

	log := calls(t, logPath)
	for _, payload := range []string{`"homepage":""`, `{"names":[]}`} {
		if !strings.Contains(log, payload) {
			t.Errorf("no write carried %s:\n%s", payload, log)
		}
	}
}

// TestDeclarationWithoutTopicsOnPublic: a public repository that declares no
// topic is told so and keeps the ones it has; the list is its own to write.
func TestDeclarationWithoutTopicsOnPublic(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	stubGH(t, declaredResponses("description: \"a description\"\ntopics: []\n"))

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	if finding, _ := findingByCheck(findings, "topics"); finding.Status != github.StatusAdvisory {
		t.Errorf("topics: %+v, want an advisory", finding)
	}

	if len(changes) != 0 {
		t.Errorf("planned %+v, want nothing: the topics GitHub shows are not removed", changes)
	}
}

// TestDeclarationNotTheShape: a declaration limen cannot read is compared
// with nothing. The three checks say so, with the line, and the fixer writes
// nothing from a file it did not understand.
func TestDeclarationNotTheShape(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	stubGH(t, declaredResponses("description: a plain scalar\ntopics: []\n"))

	findings, changes := connect(t).Audit(t.Context(), testRepo, nil)

	for _, check := range declarationChecks() {
		finding, _ := findingByCheck(findings, check)
		if finding.Status != github.StatusAdvisory || !strings.Contains(finding.Message, "line 1") {
			t.Errorf("%s: %+v, want an advisory naming line 1", check, finding)
		}
	}

	if len(changes) != 0 {
		t.Errorf("planned %+v from a declaration that cannot be read", changes)
	}
}

// TestDeclarationUnreadable: a declaration GitHub does not hand over is not
// an absent one. The three checks are unverifiable, never judged as those of
// a repository that declares nothing.
func TestDeclarationUnreadable(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := compliantResponses()
	responses[declarationPath] = stubResponse{Fail: true}
	stubGH(t, responses)

	findings, _ := connect(t).Audit(t.Context(), testRepo, nil)

	for _, check := range declarationChecks() {
		if finding, _ := findingByCheck(findings, check); finding.Status != github.StatusUnverifiable {
			t.Errorf("%s: %+v, want unverifiable", check, finding)
		}
	}
}

// TestDeclarationExempted: an exempted check keeps what GitHub shows, and
// its field stays out of the PATCH the other one triggers.
func TestDeclarationExempted(t *testing.T) { //nolint:paralleltest // serial: sets the process environment.
	responses := declaredResponses("description: \"another\"\nhomepage: \"https://example.org/\"\n" +
		"topics:\n  - tooling\n")
	responses["PATCH repos/test/repo"] = stubResponse{}
	logPath := stubGH(t, responses)

	findings, changes := connect(t).Audit(t.Context(), testRepo, map[string]string{"description": "set by the mirror"})

	if finding, _ := findingByCheck(findings, "description"); finding.Status != github.StatusOK ||
		!strings.Contains(finding.Message, "set by the mirror") {
		t.Errorf("description: %+v, want ok with the reason", finding)
	}

	if len(changes) != 1 || changes[0].Check != "homepage" {
		t.Fatalf("planned %+v, want the homepage alone", changes)
	}

	if err := changes[0].Apply(t.Context()); err != nil {
		t.Fatal(err)
	}

	if log := calls(t, logPath); !strings.Contains(log, `{"homepage":"https://example.org/"}`) {
		t.Errorf("the PATCH carries more or less than the homepage:\n%s", log)
	}
}
