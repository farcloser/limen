package rules_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/farcloser/limen"
	"github.com/farcloser/limen/internal/license"
	"github.com/farcloser/limen/internal/repository"
	"github.com/farcloser/limen/internal/rules"
)

func bootstrapOpts() rules.FixOptions {
	return rules.FixOptions{
		Policy: rules.DefaultPolicy(), License: license.Closed, Holder: "Farcloser", Year: 2026,
		ToolPins:    limenToolPins(),
		Declaration: repository.Declaration{Description: "A thing", Topics: []string{"thing"}},
	}
}

// limenToolPins are the pins a release of this tree embeds: limen's own
// .limen/tools/go.mod and each .limen/tools/<name>/go.mod, read from the repository the
// way the release hook copies them. A read failure leaves them empty, which
// the seeding tests then report as the development-build advisory.
func limenToolPins() rules.ToolPins {
	shared, _ := os.ReadFile(filepath.Join("..", "..", ".limen", "tools", "go.mod"))
	isolated := map[string]string{}

	mods, _ := filepath.Glob(filepath.Join("..", "..", ".limen", "tools", "*", "go.mod"))
	for _, mod := range mods {
		if data, err := os.ReadFile(mod); err == nil {
			isolated[filepath.Base(filepath.Dir(mod))] = string(data)
		}
	}

	return rules.NewToolPins(string(shared), isolated)
}

// outcomesFor returns every outcome a rule produced, in order, for rules that
// remediate more than one file.
func outcomesFor(outcomes []rules.Outcome, rule string) []rules.Outcome {
	var got []rules.Outcome

	for _, o := range outcomes {
		if o.Rule == rule {
			got = append(got, o)
		}
	}

	return got
}

func outcomeFor(outcomes []rules.Outcome, rule string) rules.Outcome {
	for _, o := range outcomes {
		if o.Rule == rule {
			return o
		}
	}

	return rules.Outcome{Rule: rule, Action: rules.ActionFailed, Message: "rule not remediated"}
}

// TestFixCreatesEverything is the bootstrap path minus `git init`: a repo that is
// only a .git directory is remediated into a fully compliant one, and rules.Check then
// passes every rule. (The .git is pre-seeded so the test does not shell out.)
func TestFixCreatesEverything(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, nil) // just .git

	outcomes := rules.Fix(t.Context(), dir, bootstrapOpts())
	if !rules.AllResolved(outcomes) {
		for _, o := range outcomes {
			if !resolved(o.Action) {
				t.Errorf("unresolved: %s -> %s (%s)", o.Rule, o.Action, o.Message)
			}
		}
	}

	if l := outcomeFor(outcomes, "license"); l.Action != rules.ActionCreated {
		t.Errorf("license action = %s, want created", l.Action)
	}
	// The remediated tree must satisfy rules.Check.
	if findings := rules.Check(dir, rules.DefaultPolicy()); !rules.AllOK(findings) {
		for _, f := range findings {
			if !f.OK() {
				t.Errorf("post-fix check failure: %s -> %s", f.Rule, f.Message)
			}
		}
	}
}

// TestFixIsIdempotent runs fix twice; the second run must change nothing.
func TestFixIsIdempotent(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, nil)
	rules.Fix(t.Context(), dir, bootstrapOpts())

	second := rules.Fix(t.Context(), dir, bootstrapOpts())
	for _, o := range second {
		if o.Action != rules.ActionNone {
			t.Errorf("second fix touched %s: %s (%s)", o.Rule, o.Action, o.Message)
		}
	}
}

// TestFixAppendsRequiredGitignore: an existing .gitignore keeps every line of
// its own; fix appends only the required patterns it lacks, then leaves it.
func TestFixAppendsRequiredGitignore(t *testing.T) {
	t.Parallel()

	const own = "# the project's own\nbin/\n.idea/\n/tmp" // no final newline

	dir := writeRepo(t, map[string]string{".gitignore": own})

	o := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "gitignore")
	if o.Action != rules.ActionMerged {
		t.Fatalf("gitignore action = %s (%s), want merged", o.Action, o.Message)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if want := own + "\n\n# Required by limen (book/mandatory-files.md, \".gitignore\").\n" +
		"/.build\n/_scratch\n.claude\n"; string(data) != want {
		t.Errorf(".gitignore after fix:\n%q\nwant:\n%q", data, want)
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "gitignore"); !f.OK() {
		t.Errorf("the fixed .gitignore should pass: %s", f.Message)
	}

	if again := outcomeFor(
		rules.Fix(t.Context(), dir, bootstrapOpts()),
		"gitignore",
	); again.Action != rules.ActionNone {
		t.Errorf("second fix: %s (%s), want none", again.Action, again.Message)
	}
}

// TestFixGitignoreAfterNegation: a required pattern negated later in the file
// is appended again, last, where it wins.
func TestFixGitignoreAfterNegation(t *testing.T) {
	t.Parallel()

	dir := writeRepo(t, map[string]string{".gitignore": "/.build\n/_scratch\n.claude\n.idea\n!.build/\n"})

	if o := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "gitignore"); o.Action != rules.ActionMerged {
		t.Fatalf("gitignore action = %s (%s), want merged", o.Action, o.Message)
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "gitignore"); !f.OK() {
		t.Errorf("the fixed .gitignore should pass: %s", f.Message)
	}
}

// TestStrayJustModule: a *.just under .limen/just/ that is no canonical module
// (v0.0.1's _lib.just, outlived by its rename) fails the check, naming it, and
// fix removes it; the canonical modules stay.
func TestStrayJustModule(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files[".limen/just/_lib.just"] = "# an earlier limen's module\n"
	root := writeRepo(t, files)

	if f := findingByRule(rules.Check(root, rules.DefaultPolicy()), "justfile"); f.OK() ||
		!strings.Contains(f.Message, ".limen/just/_lib.just") {
		t.Fatalf("a stray module should fail naming it, got: %+v", f)
	}

	rules.Fix(t.Context(), root, bootstrapOpts())

	if _, err := os.Stat(filepath.Join(root, ".limen", "just", "_lib.just")); !os.IsNotExist(err) {
		t.Errorf("fix left the stray module: %v", err)
	}

	if _, err := os.Stat(filepath.Join(root, ".limen", "just", "lib.just")); err != nil {
		t.Errorf("fix removed a canonical module: %v", err)
	}

	if f := findingByRule(rules.Check(root, rules.DefaultPolicy()), "justfile"); !f.OK() {
		t.Errorf("after fix: %s", f.Message)
	}
}

// TestFixJustfileRegimes: the root Justfile is the project's own — a missing
// one is seeded, one lacking the shared-baseline import gets it APPENDED
// (never overwritten), and one carrying it is untouched.
func TestFixJustfileRegimes(t *testing.T) {
	t.Parallel()

	// Missing -> seeded; the seed carries the import and ends in a newline
	// (just --fmt rejects a file without one — a fresh repo must not be born
	// lint-red).
	seeded := writeRepo(t, nil)
	if o := justfileOutcome(rules.Fix(t.Context(), seeded, bootstrapOpts())); o.Action != rules.ActionCreated {
		t.Fatalf("missing Justfile: %s, want created", o.Action)
	}

	data, _ := os.ReadFile(filepath.Join(seeded, ".justfile"))
	if !strings.Contains(string(data), rules.CanonicalJustfileImport) || !strings.HasSuffix(string(data), "\n") {
		t.Errorf("seed must carry the import and end in a newline, got: %q", data)
	}

	// Present without the import -> merged: import appended, content kept.
	ownRecipes := "greet:\n\t@echo hand-rolled\n"

	merged := writeRepo(t, map[string]string{".justfile": ownRecipes})
	if o := justfileOutcome(rules.Fix(t.Context(), merged, bootstrapOpts())); o.Action != rules.ActionMerged {
		t.Fatalf("Justfile without the import: %s, want merged", o.Action)
	}

	data, _ = os.ReadFile(filepath.Join(merged, ".justfile"))
	if !strings.Contains(string(data), "hand-rolled") ||
		!strings.Contains(string(data), rules.CanonicalJustfileImport) {
		t.Errorf("merge must keep the project's recipes and add the import, got: %q", data)
	}

	// A former security workflow that ran `just do security`: one fix both
	// pins the workflow and appends the recipe the pinned one runs.
	former := writeRepo(t, map[string]string{
		".justfile":                       rules.CanonicalJustfileImport + "\n",
		".github/workflows/security.yaml": "name: security\njobs:\n  scan:\n    steps:\n      - run: just do security\n",
	})
	rules.Fix(t.Context(), former, bootstrapOpts())

	data, _ = os.ReadFile(filepath.Join(former, ".justfile"))
	if !strings.Contains(string(data), "\nsecurity: do::security::default\n") {
		t.Errorf("fix over a former security workflow must append the recipe, got: %q", data)
	}

	// Present with the import but no `security` recipe, which the pinned
	// security workflow runs -> merged: the recipe appended, content kept,
	// and the rule passes after.
	withImport := rules.CanonicalJustfileImport + "\n\ngreet:\n\t@echo mine\n"

	noSecurity := writeRepo(t, map[string]string{".justfile": withImport})
	if o := justfileOutcome(rules.Fix(t.Context(), noSecurity, bootstrapOpts())); o.Action != rules.ActionMerged ||
		!strings.Contains(o.Message, "security: do::security::default") {
		t.Fatalf("Justfile without the security recipe: %s (%s), want merged appending it", o.Action, o.Message)
	}

	data, _ = os.ReadFile(filepath.Join(noSecurity, ".justfile"))
	if !strings.HasPrefix(string(data), withImport) ||
		!strings.Contains(string(data), "\nsecurity: do::security::default\n") {
		t.Errorf("the recipe must be appended after the project's content, got: %q", data)
	}

	// Present with the import and the recipe -> the project's own, untouched.
	own := withImport + "\nsecurity: do::security::default\n"

	untouched := writeRepo(t, map[string]string{".justfile": own})
	if o := justfileOutcome(rules.Fix(t.Context(), untouched, bootstrapOpts())); o.Action != rules.ActionNone {
		t.Fatalf("compliant Justfile: %s, want none", o.Action)
	}

	data, _ = os.ReadFile(filepath.Join(untouched, ".justfile"))
	if string(data) != own {
		t.Error("a compliant Justfile must never be modified")
	}
}

func justfileOutcome(outcomes []rules.Outcome) rules.Outcome {
	for _, o := range outcomes {
		if o.Rule == "justfile" && (o.Path == "Justfile" || o.Path == "justfile" || o.Path == ".justfile") {
			return o
		}
	}

	return rules.Outcome{Rule: "justfile", Action: rules.ActionFailed, Message: "no root Justfile outcome"}
}

func TestFixOverwritesDriftedEditorconfig(t *testing.T) {
	t.Parallel()

	// A drifted .editorconfig (extra section) is overwritten to the canonical
	// exactly — content-pinned, no merge, no advisory.
	drifted := rules.CanonicalEditorconfig + "\n[*.lua]\nindent_size = 2\n"
	dir := writeRepo(t, map[string]string{".editorconfig": drifted})

	o := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "editorconfig")
	if o.Action != rules.ActionOverwrote {
		t.Fatalf("editorconfig action = %s, want overwrote", o.Action)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".editorconfig"))
	if string(data) != rules.CanonicalEditorconfig {
		t.Error("editorconfig was not reset to the canonical exactly")
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "editorconfig"); !f.OK() {
		t.Errorf("editorconfig should pass after overwrite: %s", f.Message)
	}
}

// TestFixLicensePolicy: fix (no chosen license) never invents a LICENSE, while
// bootstrap writes the chosen one; a present-but-disallowed LICENSE is advisory
// either way.
func TestFixLicensePolicy(t *testing.T) {
	t.Parallel()

	// Missing + fix (no License) -> advisory, no file written.
	dir := writeRepo(t, nil)
	if o := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()}),
		"license",
	); o.Action != rules.ActionAdvisory {
		t.Errorf("fix on missing LICENSE = %s, want advisory", o.Action)
	}

	if _, err := os.Stat(filepath.Join(dir, "LICENSE")); err == nil {
		t.Error("fix must not create a LICENSE")
	}

	// Missing + bootstrap (License=Closed) -> created and recognized.
	dir2 := writeRepo(t, nil)
	if o := outcomeFor(
		rules.Fix(t.Context(), dir2, bootstrapOpts()),
		"license",
	); o.Action != rules.ActionCreated {
		t.Fatalf("bootstrap on missing LICENSE = %s, want created", o.Action)
	}

	if f := findingByRule(
		rules.Check(dir2, rules.DefaultPolicy()),
		"license",
	); !f.OK() ||
		f.Message != "license Closed-source" {
		t.Errorf("generated LICENSE not recognized as Closed-source: %s", f.Message)
	}

	// Present-but-disallowed -> advisory, untouched.
	dir3 := writeRepo(t, map[string]string{"LICENSE": "GNU GENERAL PUBLIC LICENSE Version 3\n"})
	if o := outcomeFor(
		rules.Fix(t.Context(), dir3, bootstrapOpts()),
		"license",
	); o.Action != rules.ActionAdvisory {
		t.Errorf("disallowed LICENSE = %s, want advisory", o.Action)
	}
}

func TestFixOverwritesDriftedShellcheck(t *testing.T) {
	t.Parallel()

	// Shell present, a drifted .limen/.shellcheckrc -> overwritten to the canonical
	// exactly (content-pinned: the repo's own directive is not preserved).
	dir := writeRepo(t, map[string]string{
		"build.sh":             "#!/bin/sh\necho hi\n",
		".limen/.shellcheckrc": rules.CanonicalShellcheckrc + "\ndisable=SC2034\n",
	})

	o := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "shellcheck")
	if o.Action != rules.ActionOverwrote {
		t.Fatalf("shellcheck action = %s, want overwrote", o.Action)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".limen", ".shellcheckrc"))
	if string(data) != rules.CanonicalShellcheckrc {
		t.Errorf("shellcheck was not reset to the canonical exactly:\n%s", data)
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "shellcheck"); !f.OK() {
		t.Errorf("shellcheck should pass after overwrite: %s", f.Message)
	}
}

// TestFixKeepsLowercaseReadme: a readme.md is the README; the fixer leaves it
// alone and never writes README.md beside it. (On a case-insensitive
// filesystem the two names are one file, so the check is on the directory
// listing, not on a Stat of README.md.)
func TestFixKeepsLowercaseReadme(t *testing.T) {
	t.Parallel()

	const body = "# the real readme\n"

	dir := writeRepo(t, map[string]string{"readme.md": body})

	if o := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "readme"); o.Action != rules.ActionNone {
		t.Fatalf("readme action = %s (%s), want none", o.Action, o.Message)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range entries {
		if e.Name() == "README.md" {
			t.Fatalf("fix planted %s beside readme.md", "README.md")
		}
	}

	if data, _ := os.ReadFile(filepath.Join(dir, "readme.md")); string(data) != body {
		t.Errorf("readme.md was rewritten:\n%s", data)
	}
}

func TestShellcheckrcIsUnconditional(t *testing.T) {
	t.Parallel()

	// A repository with no shell at all still gets .limen/.shellcheckrc: the
	// linter passes --rcfile unconditionally, so a repo without the file gets
	// "unable to read --rcfile" from `lint shell` — a warning that reads like
	// breakage rather than an inapplicable rule.
	dir := writeRepo(t, map[string]string{"README.md": "# no shell here\n"})

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "shellcheck"); f.OK() {
		t.Error("a repository missing .limen/.shellcheckrc must fail, shell or not")
	}

	if o := outcomeFor(
		rules.Fix(t.Context(), dir, bootstrapOpts()),
		"shellcheck",
	); o.Action != rules.ActionCreated {
		t.Fatalf("shellcheck action = %s, want created", o.Action)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".limen", ".shellcheckrc"))
	if string(data) != rules.CanonicalShellcheckrc {
		t.Errorf("seeded .shellcheckrc is not the canonical:\n%s", data)
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "shellcheck"); !f.OK() {
		t.Errorf("shellcheck should pass after seeding: %s", f.Message)
	}
}

func TestFixAgents(t *testing.T) {
	t.Parallel()

	// Missing -> AGENTS.md created from the canonical, CLAUDE.md seeded.
	dir := writeRepo(t, nil)

	outcomes := rules.Fix(t.Context(), dir, bootstrapOpts())
	if got := outcomesFor(
		outcomes,
		"agents",
	); len(got) != 2 || got[0].Action != rules.ActionCreated ||
		got[1].Action != rules.ActionCreated {
		t.Fatalf("agents outcomes = %v, want two creations", got)
	}

	data, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if string(data) != rules.CanonicalAgents {
		t.Error("created AGENTS.md does not equal the canonical")
	}

	data, _ = os.ReadFile(filepath.Join(dir, "CLAUDE.md"))
	if string(data) != limen.CanonicalClaudeSeed {
		t.Errorf("seeded CLAUDE.md = %q, want the import line", data)
	}

	// Drifted AGENTS.md -> overwritten exactly; a project-owned CLAUDE.md -> untouched.
	drifted := writeRepo(t, map[string]string{
		"AGENTS.md": rules.CanonicalAgents + "\n- my own rule\n",
		"CLAUDE.md": "@AGENTS.md\n\n## Mine\n",
	})

	got := outcomesFor(rules.Fix(t.Context(), drifted, bootstrapOpts()), "agents")
	if len(got) != 2 || got[0].Action != rules.ActionOverwrote || got[1].Action != rules.ActionNone {
		t.Fatalf("agents outcomes = %v, want overwrote + none", got)
	}

	data, _ = os.ReadFile(filepath.Join(drifted, "AGENTS.md"))
	if string(data) != rules.CanonicalAgents {
		t.Errorf("AGENTS.md was not reset to the canonical exactly:\n%s", data)
	}

	data, _ = os.ReadFile(filepath.Join(drifted, "CLAUDE.md"))
	if string(data) != "@AGENTS.md\n\n## Mine\n" {
		t.Errorf("a project-owned CLAUDE.md was touched:\n%s", data)
	}

	if f := findingByRule(rules.Check(drifted, rules.DefaultPolicy()), "agents"); !f.OK() {
		t.Errorf("agents should pass after fix: %s", f.Message)
	}
}

func TestFixGitattributes(t *testing.T) {
	t.Parallel()

	// Missing .gitattributes -> created from the canonical (unconditional rule).
	dir := writeRepo(t, nil)

	o := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "gitattributes")
	if o.Action != rules.ActionCreated {
		t.Fatalf("gitattributes action = %s, want created", o.Action)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".gitattributes"))
	if string(data) != rules.CanonicalGitattributes {
		t.Error("created .gitattributes does not equal the canonical")
	}

	// Drifted -> overwritten to the canonical exactly (content-pinned: a local
	// addition would reintroduce git's line-ending conversion).
	drifted := writeRepo(t, map[string]string{
		".gitattributes": rules.CanonicalGitattributes + "\n*.md text\n",
	})
	if o := outcomeFor(
		rules.Fix(t.Context(), drifted, bootstrapOpts()),
		"gitattributes",
	); o.Action != rules.ActionOverwrote {
		t.Fatalf("gitattributes action = %s, want overwrote", o.Action)
	}

	data, _ = os.ReadFile(filepath.Join(drifted, ".gitattributes"))
	if string(data) != rules.CanonicalGitattributes {
		t.Errorf(".gitattributes was not reset to the canonical exactly:\n%s", data)
	}

	if f := findingByRule(rules.Check(drifted, rules.DefaultPolicy()), "gitattributes"); !f.OK() {
		t.Errorf("gitattributes should pass after overwrite: %s", f.Message)
	}
}

func TestFixLychee(t *testing.T) {
	t.Parallel()

	// Missing .limen/lychee.toml -> created from the canonical (unconditional rule).
	dir := writeRepo(t, nil)

	o := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "lychee")
	if o.Action != rules.ActionCreated {
		t.Fatalf("lychee action = %s, want created", o.Action)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".limen", "lychee.toml"))
	if string(data) != rules.CanonicalLychee {
		t.Error("created .limen/lychee.toml does not equal the canonical")
	}

	// Drifted -> overwritten to the canonical exactly (content-pinned: a local
	// addition is not preserved; project exclusions belong in a root lychee.toml).
	drifted := writeRepo(t, map[string]string{
		".limen/lychee.toml": rules.CanonicalLychee + "\ncache = true\n",
	})
	if o := outcomeFor(
		rules.Fix(t.Context(), drifted, bootstrapOpts()),
		"lychee",
	); o.Action != rules.ActionOverwrote {
		t.Fatalf("lychee action = %s, want overwrote", o.Action)
	}

	data, _ = os.ReadFile(filepath.Join(drifted, ".limen", "lychee.toml"))
	if string(data) != rules.CanonicalLychee {
		t.Errorf("lychee config was not reset to the canonical exactly:\n%s", data)
	}

	if f := findingByRule(rules.Check(drifted, rules.DefaultPolicy()), "lychee"); !f.OK() {
		t.Errorf("lychee should pass after overwrite: %s", f.Message)
	}

	// A project's own root .lint-links.toml is never touched.
	own := "exclude = ['https://example\\.internal/']\n"
	withOwn := writeRepo(t, map[string]string{".lint-links.toml": own})
	rules.Fix(t.Context(), withOwn, bootstrapOpts())

	data, _ = os.ReadFile(filepath.Join(withOwn, ".lint-links.toml"))
	if string(data) != own {
		t.Error("fix modified the project's own root .lint-links.toml")
	}
}

func TestFixCreatesMissingShellcheck(t *testing.T) {
	t.Parallel()

	// Shell present, no .limen/.shellcheckrc -> created from the canonical.
	dir := writeRepo(t, map[string]string{"build.sh": "#!/bin/sh\necho hi\n"})

	o := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "shellcheck")
	if o.Action != rules.ActionCreated {
		t.Fatalf("shellcheck action = %s, want created", o.Action)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".limen", ".shellcheckrc"))
	if string(data) != rules.CanonicalShellcheckrc {
		t.Error("created .limen/.shellcheckrc does not equal the canonical")
	}
}

// TestFixWorkflows: the two regimes of the .github surface — pinned pieces
// are overwritten on drift, seeded pieces are created once and never touched,
// and the release workflow follows the goreleaser opt-in.
func TestFixWorkflows(t *testing.T) {
	t.Parallel()

	// Drifted pinned piece -> overwritten to the canonical exactly; existing
	// customized seeded pieces -> untouched.
	dir := writeRepo(t, map[string]string{
		".github/workflows/relock.yaml": "name: tampered\n",
		".github/workflows/ci.yaml":     "name: my-own-ci\n",
	})

	outcomes := rules.Fix(t.Context(), dir, bootstrapOpts())

	for _, o := range outcomes {
		if o.Rule != "workflows" {
			continue
		}

		switch o.Path {
		case ".github/workflows/relock.yaml":
			if o.Action != rules.ActionOverwrote {
				t.Errorf("tampered relock workflow: %s, want overwrote", o.Action)
			}
		case ".github/workflows/ci.yaml":
			if o.Action != rules.ActionNone {
				t.Errorf("existing ci workflow: %s, want none (left untouched)", o.Action)
			}
		case ".github/actions/setup-hermetic/action.yaml", ".github/actions/windows-cache-image/action.yaml",
			".github/actions/cache/action.yaml",
			".github/workflows/limen-verify.yaml",
			".github/workflows/security.yaml", ".github/workflows/caches.yaml", ".github/release.yml", "renovate.json":
			if o.Action != rules.ActionCreated {
				t.Errorf("%s: %s, want created", o.Path, o.Action)
			}
		case ".github/workflows/release.yaml":
			if o.Action != rules.ActionNone {
				t.Errorf("release workflow without goreleaser: %s, want none", o.Action)
			}
		default:
			// Other rule-adjacent paths (project.just seeding): not under test.
		}
	}

	data, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(".github/workflows/relock.yaml")))
	if string(data) != limen.CanonicalWorkflowRelock {
		t.Error("relock workflow was not reset to the canonical")
	}

	custom, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(".github/workflows/ci.yaml")))
	if string(custom) != "name: my-own-ci\n" {
		t.Error("the project's own ci workflow was modified")
	}

	// goreleaser present -> the release workflow is seeded.
	releasing := writeRepo(t, map[string]string{".release-go.yaml": releaseGoHeader + "\nversion: 2\n"})
	for _, o := range rules.Fix(t.Context(), releasing, bootstrapOpts()) {
		if o.Rule == "workflows" && o.Path == ".github/workflows/release.yaml" && o.Action != rules.ActionCreated {
			t.Errorf("release workflow with goreleaser: %s, want created", o.Action)
		}
	}
}

// An edited ci.yaml is the project's own: fix leaves it, says it does not call
// the shared lanes, and stays resolved, so a Renovate branch's converge step
// does not fail on it.
func TestCIEditedLeftAlone(t *testing.T) {
	t.Parallel()

	const own = "name: my-own-ci\n"

	files := compliantFiles()
	files[".github/workflows/ci.yaml"] = own
	root := writeRepo(t, files)

	outcomes := rules.Fix(t.Context(), root, bootstrapOpts())
	if !rules.AllResolved(outcomes) {
		t.Fatalf("an edited ci.yaml must not leave fix unresolved: %+v", outcomesFor(outcomes, "workflows"))
	}

	noted := false

	for _, o := range outcomesFor(outcomes, "workflows") {
		if o.Path == ".github/workflows/ci.yaml" && strings.Contains(o.Message, "limen-verify.yaml") {
			noted = true
		}
	}

	if !noted {
		t.Error("fix should note that the project's ci.yaml does not call limen-verify.yaml")
	}

	if got, _ := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yaml")); string(got) != own {
		t.Error("fix must leave an edited ci.yaml untouched")
	}
}
