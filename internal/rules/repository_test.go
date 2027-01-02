package rules_test

import (
	"path/filepath"
	"strings"
	"testing"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen/internal/repository"
	"github.com/farcloser/limen/internal/rules"
)

// TestRepositoryRule: every repository declares what it is, in
// .repository.yaml, and is held to the declaration's shape; one that carries
// no declaration fails.
func TestRepositoryRule(t *testing.T) {
	t.Parallel()

	const (
		rule = "repository"
		file = ".repository.yaml"
	)

	files := compliantFiles()
	delete(files, file)

	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), rule); f.OK() || f.Path != "" ||
		!strings.Contains(f.Message, "no "+file) {
		t.Errorf("a repository without %s must fail saying so, got: %+v", file, f)
	}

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

// TestRepositoryRemediation: what a repository is, is its author's to say.
// Fix writes no declaration and says one is missing; bootstrap writes the one
// it was given; neither rewrites a file that is not the shape.
func TestRepositoryRemediation(t *testing.T) {
	t.Parallel()

	const (
		rule = "repository"
		file = ".repository.yaml"
	)

	missing := compliantFiles()
	delete(missing, file)

	dir := writeRepo(t, missing)

	outcome := outcomeFor(rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()}), rule)
	if outcome.Action != rules.ActionAdvisory || !strings.Contains(outcome.Message, "no "+file) {
		t.Errorf("fix without the file = %+v, want an advisory saying it is missing", outcome)
	}

	if fileExists(filepath.Join(dir, file)) {
		t.Errorf("fix wrote a %s nobody declared", file)
	}

	opts := rules.FixOptions{
		Policy: rules.DefaultPolicy(),
		Declaration: repository.Declaration{
			Description: `A "thing"`,
			Homepage:    "https://example.org/thing",
			Topics:      []string{"go", "thing"},
		},
	}

	outcome = outcomeFor(rules.Fix(t.Context(), dir, opts), rule)
	if outcome.Action != rules.ActionCreated || outcome.Path != file {
		t.Errorf("a declaration given = %+v, want the file created", outcome)
	}

	const written = `description: "A \"thing\""` + "\nhomepage: \"https://example.org/thing\"\ntopics:\n  - go\n  - thing\n"

	if data, err := xos.ReadFile(filepath.Join(dir, file)); err != nil || string(data) != written {
		t.Errorf("wrote %q (%v), want %q", data, err, written)
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), rule); !f.OK() {
		t.Errorf("the file written must pass the rule, got: %+v", f)
	}

	// A second run finds it there and leaves it.
	if again := outcomeFor(rules.Fix(t.Context(), dir, opts), rule); again.Action != rules.ActionNone {
		t.Errorf("a second run = %+v, want nothing done", again)
	}

	// A file that is not the shape is its author's to mend, whatever was given.
	broken := compliantFiles()
	broken[file] = "description: A thing\ntopics: []\n"

	dir = writeRepo(t, broken)

	outcome = outcomeFor(rules.Fix(t.Context(), dir, opts), rule)
	if outcome.Action != rules.ActionAdvisory || outcome.Path != file || !strings.Contains(outcome.Message, "line 1") {
		t.Errorf("a file that is not the shape = %+v, want an advisory naming the line", outcome)
	}

	if data, err := xos.ReadFile(filepath.Join(dir, file)); err != nil || string(data) != broken[file] {
		t.Errorf("the file was rewritten: %q (%v)", data, err)
	}

	// A declaration nothing can write: said, and nothing written.
	dir = writeRepo(t, missing)

	opts.Declaration.Topics = []string{"Thing"}

	outcome = outcomeFor(rules.Fix(t.Context(), dir, opts), rule)
	if outcome.Action != rules.ActionAdvisory || !strings.Contains(outcome.Message, `"Thing"`) {
		t.Errorf("a declaration GitHub refuses = %+v, want an advisory naming the topic", outcome)
	}

	if fileExists(filepath.Join(dir, file)) {
		t.Errorf("a %s GitHub refuses was written", file)
	}
}
