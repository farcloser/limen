package rules_test

import (
	"path/filepath"
	"strings"
	"testing"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen"
	"github.com/farcloser/limen/internal/rules"
)

const (
	ruleTools         = "tools"
	projectManifest   = ".hermetic/hermetic.toml"
	projectLock       = ".hermetic/hermetic.lock"
	canonicalManifest = ".limen/hermetic.toml"
	canonicalLock     = ".limen/hermetic.lock"
)

// TestToolsRule: the canonical set and its lock are held byte for byte; the
// project's manifest must exist, include the canonical set and pin limen; its
// lock must exist. Each failure names what is missing.
func TestToolsRule(t *testing.T) {
	t.Parallel()

	check := func(files map[string]string) rules.Finding {
		return findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), ruleTools)
	}

	if f := check(compliantFiles()); !f.OK() {
		t.Fatalf("the compliant set should pass: %s", f.Message)
	}

	for _, pinned := range []string{canonicalManifest, canonicalLock} {
		files := compliantFiles()
		files[pinned] += "# an edit\n"

		if f := check(files); f.OK() || f.Path != pinned {
			t.Errorf("an edited %s should fail on it, got: %+v", pinned, f)
		}

		delete(files, pinned)

		if f := check(files); f.OK() {
			t.Errorf("a missing %s should fail", pinned)
		}
	}

	files := compliantFiles()
	delete(files, projectManifest)

	if f := check(files); f.OK() || !strings.Contains(f.Message, projectManifest) {
		t.Errorf("a missing manifest should fail naming it, got: %+v", f)
	}

	files = compliantFiles()
	delete(files, projectLock)

	if f := check(files); f.OK() || !strings.Contains(f.Message, "hermetic lock") {
		t.Errorf("a missing lock should fail naming the command that writes it, got: %+v", f)
	}

	// The include is the table and its path together: a path under another
	// table, a commented include, another file's include are not it.
	const include = "[[include]]\npath = \".limen/hermetic.toml\"\n"
	if !strings.Contains(limen.CanonicalProjectTools, include) {
		t.Fatal("the canonical manifest no longer spells the include as this test does")
	}

	for name, replacement := range map[string]string{
		"no include":           "",
		"a commented include":  "# [[include]]\n# path = \".limen/hermetic.toml\"\n",
		"another file":         "[[include]]\npath = \".limen/other.toml\"\n",
		"the path elsewhere":   "[tools.other]\npath = \".limen/hermetic.toml\"\n",
		"an include left open": "[[include]]\n",
	} {
		files = compliantFiles()
		files[projectManifest] = strings.Replace(limen.CanonicalProjectTools, include, replacement, 1)

		if f := check(files); f.OK() || !strings.Contains(f.Message, "does not include the canonical tool set") {
			t.Errorf("%s: should fail for the include, got: %+v", name, f)
		}
	}

	for name, manifest := range map[string]string{
		"no limen table":          strings.Replace(limen.CanonicalProjectTools, "[tools.limen]\n", "[tools.nemil]\n", 1),
		"limen without a version": dropLimenVersion(t, limen.CanonicalProjectTools),
	} {
		files = compliantFiles()
		files[projectManifest] = manifest

		if f := check(files); f.OK() || !strings.Contains(f.Message, "does not pin limen") {
			t.Errorf("%s: should fail for the limen pin, got: %+v", name, f)
		}
	}
}

// dropLimenVersion removes the version line of the manifest's limen table.
func dropLimenVersion(t *testing.T, manifest string) string {
	t.Helper()

	head, table, found := strings.Cut(manifest, "[tools.limen]\n")
	if !found {
		t.Fatal("no [tools.limen] table")
	}

	lines := strings.Split(table, "\n")
	for index, line := range lines {
		if strings.HasPrefix(line, "[") {
			break
		}

		if strings.HasPrefix(line, `version = "`) {
			return head + "[tools.limen]\n" + strings.Join(append(lines[:index:index], lines[index+1:]...), "\n")
		}
	}

	t.Fatal("the limen table has no version line to drop")

	return ""
}

// limenVersion is the version a manifest pins limen at, as the file says it.
func limenVersion(t *testing.T, manifest string) string {
	t.Helper()

	_, table, found := strings.Cut(manifest, "[tools.limen]\n")
	if !found {
		t.Fatal("no [tools.limen] table")
	}

	for line := range strings.SplitSeq(table, "\n") {
		if version, isVersion := strings.CutPrefix(line, `version = "`); isVersion {
			return strings.TrimSuffix(version, `"`)
		}
	}

	t.Fatal("the limen table has no version")

	return ""
}

// seedOf is what a repository is seeded with by a limen at version: limen's
// own manifest down to the tools that are limen's alone, with the canonical
// set included frozen and limen at that version. Built here by replacing the
// text, as a reader would, so that it says what the seed is and not how fix
// makes it.
func seedOf(t *testing.T, version string) string {
	t.Helper()

	const (
		include = "[[include]]\npath = \".limen/hermetic.toml\"\n"
		own     = "\n# limen's own, below: a repository's seeded manifest ends above this line.\n"
	)

	if !strings.Contains(limen.CanonicalProjectTools, include) {
		t.Fatal("limen's manifest no longer includes the canonical set as this test reads it")
	}

	shared, limens, found := strings.Cut(limen.CanonicalProjectTools, own)
	if !found || !strings.Contains(limens, "[tools.rustup]") || strings.Contains(shared, "[tools.rustup]") {
		t.Fatal("limen's manifest no longer keeps its own tools below the line this test reads")
	}

	seed := strings.Replace(shared, include, include+"frozen = true\n", 1)

	return strings.Replace(
		seed,
		`version = "`+limenVersion(t, limen.CanonicalProjectTools)+`"`,
		`version = "`+version+`"`,
		1,
	)
}

func toolsOutcomes(outcomes []rules.Outcome) []rules.Outcome {
	var mine []rules.Outcome

	for _, outcome := range outcomes {
		if outcome.Rule == ruleTools {
			mine = append(mine, outcome)
		}
	}

	return mine
}

// TestFixSeedsTheManifestAndHasItLocked: on an empty tree, a release seeds the
// manifest with limen at its own version, written without the tag's v, and
// every other line as the canonical one; hermetic writes the lock, for that
// tree; and the rule then passes.
func TestFixSeedsTheManifestAndHasItLocked(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	opts := bootstrapOpts()
	opts.SelfVersion = "v9.8.7"

	outcomes := rules.Fix(t.Context(), dir, opts)
	for _, outcome := range toolsOutcomes(outcomes) {
		if !resolved(outcome.Action) {
			t.Errorf("unresolved: %+v", outcome)
		}
	}

	manifest, err := xos.ReadFile(filepath.Join(dir, filepath.FromSlash(projectManifest)))
	if err != nil {
		t.Fatalf("no manifest seeded: %v", err)
	}

	if got := limenVersion(t, string(manifest)); got != "9.8.7" {
		t.Errorf("limen is pinned at %q, want the running 9.8.7", got)
	}

	if want := seedOf(t, "9.8.7"); string(manifest) != want {
		t.Errorf("the seed is not the canonical manifest with limen at 9.8.7 and no program of the host:\n%s", manifest)
	}

	lock, err := xos.ReadFile(filepath.Join(dir, filepath.FromSlash(projectLock)))
	if err != nil || string(lock) != stubLock {
		t.Errorf("the lock is not what hermetic wrote for this tree: %q, %v", lock, err)
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), ruleTools); !f.OK() {
		t.Errorf("the rule should pass after fix: %s", f.Message)
	}
}

// TestFixSeedsTheCanonicalPinFromADevelopmentBuild: no release, no version to
// pin: the seed is the canonical manifest as it is.
func TestFixSeedsTheCanonicalPinFromADevelopmentBuild(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	rules.Fix(t.Context(), dir, bootstrapOpts())

	manifest, err := xos.ReadFile(filepath.Join(dir, filepath.FromSlash(projectManifest)))
	if err != nil || string(manifest) != seedOf(t, limenVersion(t, limen.CanonicalProjectTools)) {
		t.Errorf(
			"a development build should seed the canonical manifest at the version it pins (%v):\n%s",
			err,
			manifest,
		)
	}
}

// TestFixLeavesTheProjectsManifestAndLockAlone: a manifest the project has is
// never rewritten, whatever limen it pins and whatever it lacks, and neither
// is a lock; the canonical pair is reset. What the manifest lacks is said.
func TestFixLeavesTheProjectsManifestAndLockAlone(t *testing.T) {
	t.Parallel()

	const (
		manifest = "schema = 1\n\n[tools.limen]\nversion = \"0.0.1\"\n"
		lock     = "# the project's lock\n"
	)

	files := compliantFiles()
	files[projectManifest] = manifest
	files[projectLock] = lock
	files[canonicalManifest] = "# drifted\n"
	files[canonicalLock] = "# drifted\n"
	dir := writeRepo(t, files)

	opts := bootstrapOpts()
	opts.SelfVersion = "v9.8.7"

	var advisory string

	for _, outcome := range toolsOutcomes(rules.Fix(t.Context(), dir, opts)) {
		if outcome.Action == rules.ActionAdvisory {
			advisory = outcome.Message
		}
	}

	if !strings.Contains(advisory, "does not include the canonical tool set") {
		t.Errorf("the missing include should be said, got: %q", advisory)
	}

	for path, want := range map[string]string{
		projectManifest:   manifest,
		projectLock:       lock,
		canonicalManifest: limen.CanonicalTools,
		canonicalLock:     limen.CanonicalToolsLock,
	} {
		got, err := xos.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil || string(got) != want {
			t.Errorf("%s is not what it should be after fix (%v)", path, err)
		}
	}
}

// TestFixWithoutHermeticSaysTheCommand: where hermetic cannot run, the lock is
// not invented and the outcome names the command that writes it.
func TestFixWithoutHermeticSaysTheCommand(t *testing.T) { // Serial by design: t.Setenv forbids t.Parallel.
	t.Setenv("PATH", t.TempDir()) // nothing on it: no hermetic

	files := compliantFiles()
	delete(files, projectLock)
	dir := writeRepo(t, files)

	var advisory string

	for _, outcome := range toolsOutcomes(rules.Fix(t.Context(), dir, bootstrapOpts())) {
		if outcome.Action == rules.ActionAdvisory {
			advisory = outcome.Message
		}
	}

	if !strings.Contains(advisory, "hermetic lock") {
		t.Errorf("expected an advisory naming `hermetic lock`, got: %q", advisory)
	}

	if fileExists(filepath.Join(dir, filepath.FromSlash(projectLock))) {
		t.Error("no lock should have been written")
	}
}

// TestFixLocksTheTreeItWasGiven: limen itself may run sealed, as another
// project's tool, with HERMETIC_PROJECT naming that project: the lock is the
// one of the tree fix was given, never the caller's.
func TestFixLocksTheTreeItWasGiven(t *testing.T) { // Serial by design: t.Setenv forbids t.Parallel.
	callers := writeRepo(t, map[string]string{projectManifest: limen.CanonicalProjectTools})
	t.Setenv("HERMETIC_PROJECT", callers)

	files := compliantFiles()
	delete(files, projectLock)
	dir := writeRepo(t, files)

	rules.Fix(t.Context(), dir, bootstrapOpts())

	if !fileExists(filepath.Join(dir, filepath.FromSlash(projectLock))) {
		t.Error("the tree fix was given has no lock")
	}

	if fileExists(filepath.Join(callers, filepath.FromSlash(projectLock))) {
		t.Error("the caller's project was locked")
	}
}
