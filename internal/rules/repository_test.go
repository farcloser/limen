package rules_test

import (
	"strings"
	"testing"

	"github.com/farcloser/limen/internal/rules"
)

// TestRepositoryRule: a repository that declares what it is, in
// .repository.yaml, is held to the declaration's shape; one that does not is
// asked nothing.
func TestRepositoryRule(t *testing.T) {
	t.Parallel()

	const (
		rule = "repository"
		file = ".repository.yaml"
	)

	if f := findingByRule(
		rules.Check(writeRepo(t, compliantFiles()), rules.DefaultPolicy()),
		rule,
	); f.Message != "rule not evaluated" {
		t.Errorf("no %s must produce no finding, got: %+v", file, f)
	}

	files := compliantFiles()
	files[file] = "description: \"A thing: what it does\"\ntopics:\n  - thing\n"

	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), rule); !f.OK() || f.Path != file {
		t.Errorf("a declaration of the shape must pass, at its path, got: %+v", f)
	}

	// What YAML takes and the shape does not: a plain scalar.
	files[file] = "description: A thing\ntopics:\n  - thing\n"

	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), rule)
	if f.OK() || f.Path != file || !strings.Contains(f.Message, "line 1") ||
		!strings.Contains(f.Message, "double-quoted") {
		t.Errorf("a plain description must fail naming the line and the quotes, got: %+v", f)
	}

	files[file] = "description: \"A thing\"\ntopics:\n  - Thing\n"

	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), rule)
	if f.OK() || !strings.Contains(f.Message, "line 3") || !strings.Contains(f.Message, `"Thing"`) {
		t.Errorf("a topic GitHub refuses must fail naming the line and the topic, got: %+v", f)
	}
}
