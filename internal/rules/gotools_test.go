package rules_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/farcloser/limen/internal/rules"
)

// The fake go (see TestMain and installGoStub): `go get -tool a@v1
// b@v2` appends the directives, each with its version in a comment, to the go.mod in the working directory,
// and the one requirement every tool is given here, at the version its
// upstream asks for (stubDep, stubDepUpstream), unless the module already
// has it, and a line of go.sum; `go get m@v` records that requirement, or
// fails once where the working directory holds stubFailsTheRaise, which it
// removes; `go mod tidy` and anything else succeed silently.

const (
	stubDep         = "example.com/upstream/dep"
	stubDepUpstream = "v1.0.0"
	// stubFailsTheRaise names the file that makes the fake go fail a plain
	// `go get` once, in the module that holds it.
	stubFailsTheRaise = ".the-raise-fails-once"
)

const goModBare = "module example.com/proj\n\ngo 1.26\n"

// The tool packages the rule requires: everywhere, and the analyzers on top
// of a Go module. Literal here on purpose — the names are what the findings
// carry and what a repository declares, the contract as seen from outside.
var (
	toolsEverywhere = []string{ //nolint:gochecknoglobals // immutable fixture data.
		"github.com/forkcloser/git-validation/cmd/git-validation",
		"github.com/forkcloser/godolint/cmd/godolint",
		"github.com/forkcloser/dot/cmd/dot",
		"github.com/forkcloser/yamlfmt/cmd/yamlfmt",
	}
	sourceAnalyzers = []string{ //nolint:gochecknoglobals // immutable fixture data.
		"golang.org/x/tools/cmd/deadcode",
		"golang.org/x/vuln/cmd/govulncheck",
		"github.com/forkcloser/go-licenses/cmd/go-licenses",
		"gotest.tools/gotestsum",
	}
)

// goModToolsEverywhere is a tools module of a repository without a root
// go.mod: the everywhere set, nothing more — what the compliant fixture
// carries.
const goModToolsEverywhere = `module tools

go 1.26

tool (
	github.com/forkcloser/git-validation/cmd/git-validation
	github.com/forkcloser/godolint/cmd/godolint
	github.com/forkcloser/dot/cmd/dot
	github.com/forkcloser/yamlfmt/cmd/yamlfmt
)
`

// goModWithTools declares every required tool, in the block form Go writes,
// plus an unrelated tool and a comment — the parser must see through both.
const goModWithTools = `module example.com/proj

go 1.26

tool (
	github.com/forkcloser/go-licenses/cmd/go-licenses // the license scanner
	golang.org/x/tools/cmd/deadcode
	golang.org/x/vuln/cmd/govulncheck
	github.com/forkcloser/git-validation/cmd/git-validation
	github.com/forkcloser/godolint/cmd/godolint
	github.com/forkcloser/dot/cmd/dot
	github.com/forkcloser/yamlfmt/cmd/yamlfmt
	gotest.tools/gotestsum
	example.com/other/cmd/thing
)

require golang.org/x/tools v0.49.0 // indirect
`

// goModGolangci is the isolated module a Go repository carries for
// golangci-lint: one directive, its own graph.
const goModGolangci = `module example.com/proj/tools/golangci-lint

go 1.26

tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint
`

// goModNilaway is the other isolated module a Go repository carries.
const goModNilaway = `module example.com/proj/tools/nilaway

go 1.26

tool go.uber.org/nilaway/cmd/nilaway
`

func runGoStub() int {
	args := os.Args[1:]
	if len(args) < 2 || args[0] != "get" {
		return 0 // `go mod tidy` and anything else: succeed silently
	}

	var lines []string

	if args[1] == "-tool" {
		for _, arg := range args[2:] {
			pkg, version, _ := strings.Cut(arg, "@")

			// The version rides along as a comment, which the directive parser
			// ignores, so a test can tell what fix seeded; and as the requirement
			// go would record, on the package's own path, which reads as the
			// module that provides it and wins over an earlier line.
			lines = append(lines, "tool "+pkg+" // @"+version, "require "+pkg+" "+version)
		}

		if gomod, _ := os.ReadFile("go.mod"); len(lines) > 0 && !strings.Contains(string(gomod), stubDep+" ") {
			lines = append(lines, "require "+stubDep+" "+stubDepUpstream+" // indirect")
		}

		if len(lines) > 0 {
			if err := os.WriteFile("go.sum", []byte("the fake go's sums\n"), 0o600); err != nil {
				return 1
			}
		}
	} else {
		if os.Remove(stubFailsTheRaise) == nil {
			return 1
		}

		for _, arg := range args[1:] {
			module, version, _ := strings.Cut(arg, "@")

			lines = append(lines, "require "+module+" "+version+" // indirect")
		}
	}

	if len(lines) == 0 {
		return 0
	}

	file, err := os.OpenFile("go.mod", os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}

	defer func() { _ = file.Close() }()

	if _, err := file.WriteString("\n" + strings.Join(lines, "\n") + "\n"); err != nil {
		return 1
	}

	return 0
}

// TestGoModToolDirectives: the directive forms a .limen/tools/go.mod may carry —
// block with comments and an unrelated tool, one-line, and a require block
// that is not a tool block — judged through the rule.
func TestGoModToolDirectives(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		gomod string
		ok    bool
	}{
		{name: "block form with comments and an unrelated tool", gomod: goModWithTools, ok: true},
		{
			name: "one-line form",
			gomod: "module tools\n\ngo 1.26\n\n" +
				"tool github.com/forkcloser/git-validation/cmd/git-validation // trailing\n" +
				"tool   github.com/forkcloser/godolint/cmd/godolint\n" +
				"tool github.com/forkcloser/dot/cmd/dot\n" +
				"tool github.com/forkcloser/yamlfmt/cmd/yamlfmt\n",
			ok: true,
		},
		{
			name:  "require block is not a tool block",
			gomod: "module tools\n\ngo 1.26\n\nrequire (\n\tgithub.com/vbatts/git-validation v1.2.2\n)\n",
			ok:    false,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			files := compliantFiles()
			files[".limen/tools/go.mod"] = testCase.gomod

			f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gotools")
			if f.OK() != testCase.ok {
				t.Errorf("ok = %v, want %v: %s", f.OK(), testCase.ok, f.Message)
			}
		})
	}
}

// TestGoToolsEverywhere: a repository without go.mod must still declare the
// everywhere set — and only that: the analyzers are not asked of it.
func TestGoToolsEverywhere(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	if f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gotools"); !f.OK() {
		t.Fatalf("the compliant fixture should pass: %s", f.Message)
	}

	delete(files, ".limen/tools/go.mod")

	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gotools")
	if f.OK() {
		t.Fatal("a repository without .limen/tools/go.mod should fail")
	}

	for _, pkg := range toolsEverywhere {
		if !strings.Contains(f.Message, pkg) {
			t.Errorf("message did not name %s: %s", pkg, f.Message)
		}
	}

	for _, pkg := range sourceAnalyzers {
		if strings.Contains(f.Message, pkg) {
			t.Errorf("message asks a non-Go repository for the analyzer %s: %s", pkg, f.Message)
		}
	}
}

func TestGoToolsRequiresDirectives(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files["go.mod"] = goModBare

	// The everywhere set alone is not enough once the root carries a go.mod.
	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gotools")
	if f.OK() {
		t.Fatal("a Go module whose .limen/tools/go.mod lacks the analyzers should fail")
	}

	for _, pkg := range sourceAnalyzers {
		if !strings.Contains(f.Message, pkg) {
			t.Errorf("message did not name %s: %s", pkg, f.Message)
		}
	}

	delete(files, ".limen/tools/go.mod")

	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gotools")
	if f.OK() {
		t.Fatal("a Go module without .limen/tools/go.mod should fail")
	}

	for _, pkg := range slices.Concat(toolsEverywhere, sourceAnalyzers) {
		if !strings.Contains(f.Message, pkg) {
			t.Errorf("message did not name %s: %s", pkg, f.Message)
		}
	}

	// A complete .limen/tools/go.mod is not enough in a Go module: golangci-lint
	// lives in a module of its own, and the check names that module.
	files[".limen/tools/go.mod"] = goModWithTools

	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gotools")
	if f.OK() || f.Path != ".limen/tools/golangci-lint/go.mod" ||
		!strings.Contains(f.Message, "github.com/golangci/golangci-lint/v2/cmd/golangci-lint") {
		t.Fatalf("a Go module without .limen/tools/golangci-lint/go.mod should fail naming it, got: %+v", f)
	}

	files[".limen/tools/golangci-lint/go.mod"] = goModGolangci

	// NilAway is the other isolated module; the check names each in turn.
	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gotools")
	if f.OK() || f.Path != ".limen/tools/nilaway/go.mod" ||
		!strings.Contains(f.Message, "go.uber.org/nilaway/cmd/nilaway") {
		t.Fatalf("a Go module without .limen/tools/nilaway/go.mod should fail naming it, got: %+v", f)
	}

	files[".limen/tools/nilaway/go.mod"] = goModNilaway
	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "gotools")

	if !f.OK() {
		t.Fatalf("a .limen/tools/go.mod declaring every tool, with the isolated modules, should pass: %s", f.Message)
	}

	// The project's own go.mod is the project's: its tool directives, the
	// baseline's included, are no finding, and fix leaves the file alone.
	// A rule once moved them into .limen/tools/go.mod, which split a
	// generator pinned to a runtime require into two pins.
	files["go.mod"] = goModWithTools
	dir := writeRepo(t, files)

	if f = findingByRule(rules.Check(dir, rules.DefaultPolicy()), "gotools"); !f.OK() {
		t.Fatalf("tool directives in the project's go.mod are the project's, got: %s", f.Message)
	}

	rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: limenToolPins()})

	rootMod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	if string(rootMod) != goModWithTools {
		t.Errorf("fix rewrote the project's go.mod:\n%s", rootMod)
	}
}

func TestAquaRejectsRetiredPackage(t *testing.T) {
	t.Parallel()

	files := compliantFiles()

	// A Go-built tool pinned as a package: the tools module declares it now,
	// and the message says the entry is retired and names it.
	files[".hermetic/hermetic.yaml"] = canonicalAquaWith(t, "packages:\n",
		"packages:\n  - name: github.com/forkcloser/git-validation/cmd/git-validation@v0.1.1\n    registry: local\n")

	f := findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "aqua")
	if f.OK() {
		t.Fatal("a retired canonical package should fail")
	}

	if !strings.Contains(f.Message, "retired") ||
		!strings.Contains(f.Message, "github.com/forkcloser/git-validation/cmd/git-validation") {
		t.Errorf("message did not explain the retirement: %s", f.Message)
	}

	// The prebuilt golangci-lint is retired the same way: an isolated module
	// builds it now, and a manifest still pinning the binary fails.
	files[".hermetic/hermetic.yaml"] = canonicalAquaWith(t, "packages:\n",
		"packages:\n  - name: golangci/golangci-lint@v2.0.0\n")

	f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "aqua")
	if f.OK() || !strings.Contains(f.Message, "golangci/golangci-lint") {
		t.Fatalf("a manifest pinning the prebuilt golangci-lint should fail naming it, got: %+v", f)
	}

	// So are the prebuilt Go tools the tool directives replaced.
	for _, pin := range []string{"gotestyourself/gotestsum@v1.0.0", "forkcloser/yamlfmt@v0.1.0"} {
		files[".hermetic/hermetic.yaml"] = canonicalAquaWith(t, "packages:\n", "packages:\n  - name: "+pin+"\n")

		name, _, _ := strings.Cut(pin, "@")

		f = findingByRule(rules.Check(writeRepo(t, files), rules.DefaultPolicy()), "aqua")
		if f.OK() || !strings.Contains(f.Message, name) {
			t.Errorf("a manifest pinning the prebuilt %s should fail naming it, got: %+v", name, f)
		}
	}
}

// TestFixLeavesRetiredPackages: a retired pin is the project's entry, so fix
// leaves the manifest untouched and ends advisory, naming the entry to delete.
func TestFixLeavesRetiredPackages(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files[".hermetic/hermetic.yaml"] = canonicalAquaWith(t, "packages:\n",
		"packages:\n  - name: golang.org/x/vuln/cmd/govulncheck@v1.7.0\n    registry: local\n")
	dir := writeRepo(t, files)

	var advisory *rules.Outcome

	for _, o := range rules.Fix(t.Context(), dir, bootstrapOpts()) {
		if o.Rule == "aqua" && o.Action == rules.ActionAdvisory {
			advisory = &o
		}
	}

	if advisory == nil || !strings.Contains(advisory.Message, "golang.org/x/vuln/cmd/govulncheck") ||
		!strings.Contains(advisory.Message, "by hand") {
		t.Fatalf("fix should end advisory, naming the retired entry to delete by hand, got: %+v", advisory)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".hermetic", "hermetic.yaml"))
	if string(data) != files[".hermetic/hermetic.yaml"] {
		t.Errorf("fix edited the manifest:\n%s", data)
	}
}

func TestFixGoToolsNoOpWhenComplete(t *testing.T) {
	t.Parallel()

	outcome := outcomeFor(
		rules.Fix(
			t.Context(),
			writeRepo(t, compliantFiles()),
			rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: limenToolPins()},
		),
		"gotools",
	)
	if outcome.Action != rules.ActionNone ||
		outcome.Message != ".limen/tools/go.mod declares the Go-built tools as tool directives" {
		t.Fatalf("got %s (%s), want a no-op", outcome.Action, outcome.Message)
	}
}

// TestFixGoToolsSeedsWithoutGoMod: a repository without a root go.mod gets a
// bare `tools` module at the aqua-pinned go, the everywhere set added through
// `go get -tool` (the fake go), and the rule then passes.
func TestFixGoToolsSeedsWithoutGoMod(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	delete(files, ".limen/tools/go.mod")
	dir := writeRepo(t, files)

	outcome := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: limenToolPins()}),
		"gotools",
	)
	if outcome.Action != rules.ActionMerged || !strings.Contains(outcome.Message, "created "+".limen/tools/go.mod") {
		t.Fatalf("got %s (%s), want merged with the module created", outcome.Action, outcome.Message)
	}

	toolsMod, err := os.ReadFile(filepath.Join(dir, ".limen", "tools", "go.mod"))
	if err != nil {
		t.Fatalf(".limen/tools/go.mod not created: %v", err)
	}

	goDirective := "go " + canonicalGoVersion(t)

	if !strings.Contains(string(toolsMod), "\nmodule "+"tools"+"\n") ||
		!strings.Contains(string(toolsMod), "\n"+goDirective+"\n") {
		t.Errorf(
			".limen/tools/go.mod lacks the bare module path or the aqua-pinned go directive (%s):\n%s",
			goDirective,
			toolsMod,
		)
	}

	for _, pkg := range sourceAnalyzers {
		if strings.Contains(string(toolsMod), pkg) {
			t.Errorf("fix added the analyzer %s to a repository without go.mod", pkg)
		}
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "gotools"); !f.OK() {
		t.Fatalf("rule does not pass after fix: %s", f.Message)
	}
}

// TestFixGoToolsAddsDirectives: in a Go module, fix adds every missing
// directive through `go get -tool` (the fake go) and the rule then passes.
func TestFixGoToolsAddsDirectives(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files["go.mod"] = goModBare
	delete(files, ".limen/tools/go.mod")
	dir := writeRepo(t, files)

	outcome := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: limenToolPins()}),
		"gotools",
	)
	if outcome.Action != rules.ActionMerged {
		t.Fatalf("got %s (%s), want merged", outcome.Action, outcome.Message)
	}

	toolsMod, err := os.ReadFile(filepath.Join(dir, ".limen", "tools", "go.mod"))
	if err != nil {
		t.Fatalf(".limen/tools/go.mod not created: %v", err)
	}

	if !strings.Contains(string(toolsMod), "module example.com/proj/tools") ||
		!strings.Contains(string(toolsMod), "go 1.26") {
		t.Errorf(".limen/tools/go.mod lacks the derived module path or go directive:\n%s", toolsMod)
	}

	// The isolated module is seeded too, with its own derived path and the
	// one directive the fake go appended.
	isolated, err := os.ReadFile(filepath.Join(dir, ".limen", "tools", "golangci-lint", "go.mod"))
	if err != nil {
		t.Fatalf(".limen/tools/golangci-lint/go.mod not created: %v", err)
	}

	if !strings.Contains(string(isolated), "module example.com/proj/tools/golangci-lint") ||
		!strings.Contains(string(isolated), "tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint") {
		t.Errorf(".limen/tools/golangci-lint/go.mod lacks its module path or directive:\n%s", isolated)
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "gotools"); !f.OK() {
		t.Fatalf("rule does not pass after fix: %s", f.Message)
	}

	if again := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: limenToolPins()}),
		"gotools",
	); again.Action != rules.ActionNone {
		t.Fatalf("second fix not a no-op: %s (%s)", again.Action, again.Message)
	}
}

// limenRequire is the version limen's own go.mod at path (relative to the
// repository root) requires for module.
func limenRequire(t *testing.T, path, module string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("reading limen's %s: %v", path, err)
	}

	m := regexp.MustCompile(`(?m)^[ \t]*(?:require[ \t]+)?` + regexp.QuoteMeta(module) + `[ \t]+(v\S+)`).
		FindSubmatch(data)
	if m == nil {
		t.Fatalf("limen's %s requires no %s", path, module)
	}

	return string(m[1])
}

// TestFixGoToolsSeedsAtLimenPins: a missing directive is seeded at the
// version limen's own tools modules require (the module that provides the
// package, the isolated tool from its own module), never at @latest.
func TestFixGoToolsSeedsAtLimenPins(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files["go.mod"] = goModBare
	delete(files, ".limen/tools/go.mod")
	delete(files, ".limen/tools/golangci-lint/go.mod")
	dir := writeRepo(t, files)

	outcome := outcomeFor(rules.Fix(t.Context(), dir, bootstrapOpts()), "gotools")
	if outcome.Action != rules.ActionMerged {
		t.Fatalf("got %s (%s), want merged", outcome.Action, outcome.Message)
	}

	toolsMod, _ := os.ReadFile(filepath.Join(dir, ".limen", "tools", "go.mod"))

	for pkg, module := range map[string]string{
		"github.com/forkcloser/git-validation/cmd/git-validation": "github.com/forkcloser/git-validation",
		"golang.org/x/tools/cmd/deadcode":                         "golang.org/x/tools",
		"golang.org/x/vuln/cmd/govulncheck":                       "golang.org/x/vuln",
		"github.com/forkcloser/go-licenses/cmd/go-licenses":       "github.com/forkcloser/go-licenses",
	} {
		want := "tool " + pkg + " // @" + limenRequire(t, ".limen/tools/go.mod", module)
		if !strings.Contains(string(toolsMod), want) {
			t.Errorf(".limen/tools/go.mod lacks %q:\n%s", want, toolsMod)
		}
	}

	if strings.Contains(string(toolsMod), "@latest") {
		t.Errorf("a directive was seeded at @latest:\n%s", toolsMod)
	}

	isolated, _ := os.ReadFile(filepath.Join(dir, ".limen", "tools", "golangci-lint", "go.mod"))

	want := "tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint // @" +
		limenRequire(t, ".limen/tools/golangci-lint/go.mod", "github.com/golangci/golangci-lint/v2")
	if !strings.Contains(string(isolated), want) {
		t.Errorf(".limen/tools/golangci-lint/go.mod lacks %q:\n%s", want, isolated)
	}
}

// TestFixGoToolsDevBuildRefusesToSeed: without pins — a development build,
// whose tools go.mod files were never embedded — fix ends as an advisory
// naming the reason instead of guessing a version.
func TestFixGoToolsDevBuildRefusesToSeed(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	delete(files, ".limen/tools/go.mod")
	dir := writeRepo(t, files)

	outcome := outcomeFor(rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()}), "gotools")
	if outcome.Action != rules.ActionAdvisory || !strings.Contains(outcome.Message, "development build") {
		t.Fatalf("got %s (%s), want the development-build advisory", outcome.Action, outcome.Message)
	}

	if toolsMod, _ := os.ReadFile(
		filepath.Join(dir, ".limen", "tools", "go.mod"),
	); strings.Contains(
		string(toolsMod),
		"\ntool ",
	) {
		t.Errorf("a directive was seeded without pins:\n%s", toolsMod)
	}
}

// TestFixGoToolsSeedsIsolatedBesideCompleteTools: a Go module whose
// .limen/tools/go.mod already declares every tool, but which carries neither
// isolated module — every repository on a limen from before the isolated
// modules — gets both seeded, and the rule then passes.
func TestFixGoToolsSeedsIsolatedBesideCompleteTools(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files["go.mod"] = goModBare
	files[".limen/tools/go.mod"] = goModWithTools
	dir := writeRepo(t, files)

	outcome := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: limenToolPins()}),
		"gotools",
	)
	if outcome.Action != rules.ActionMerged {
		t.Fatalf("got %s (%s), want merged", outcome.Action, outcome.Message)
	}

	for _, module := range []string{"golangci-lint", "nilaway"} {
		if _, err := os.Stat(filepath.Join(dir, ".limen", "tools", module, "go.mod")); err != nil {
			t.Errorf(".limen/tools/%s/go.mod not created: %v", module, err)
		}
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "gotools"); !f.OK() {
		t.Fatalf("rule does not pass after fix: %s", f.Message)
	}
}

// TestFixGoToolsAdvisoryWithoutGo: no usable go → advisory that says to run
// fix again, go.mod untouched.
func TestFixGoToolsAdvisoryWithoutGo(t *testing.T) { // Serial by design: t.Setenv forbids t.Parallel.
	t.Setenv("PATH", t.TempDir()) // nothing on it: no go

	files := compliantFiles()
	files["go.mod"] = goModBare
	dir := writeRepo(t, files)

	outcome := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: limenToolPins()}),
		"gotools",
	)
	if outcome.Action != rules.ActionAdvisory {
		t.Fatalf("got %s (%s), want advisory", outcome.Action, outcome.Message)
	}

	if !strings.Contains(outcome.Message, "run limen fix again") {
		t.Errorf("advisory does not say what to do: %s", outcome.Message)
	}

	data, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	if string(data) != goModBare {
		t.Errorf("go.mod was modified despite the failure:\n%s", data)
	}
}

// TestAquaGoDirective: the go directive of a seeded .limen/tools/go.mod comes from
// the repository's own golang/go pin.
func TestAquaGoDirective(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	delete(files, ".limen/tools/go.mod")
	dir := writeRepo(t, files)

	rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: limenToolPins()})

	toolsMod, err := os.ReadFile(filepath.Join(dir, ".limen", "tools", "go.mod"))
	if err != nil {
		t.Fatalf(".limen/tools/go.mod not created: %v", err)
	}

	if want := "go " + canonicalGoVersion(t); !strings.Contains(string(toolsMod), "\n"+want+"\n") {
		t.Errorf(".limen/tools/go.mod lacks %q:\n%s", want, toolsMod)
	}
}

// canonicalGoVersion is the golang/go version limen's own aqua.yaml pins (the
// seed), read from the manifest itself so a Renovate bump never breaks the test.
func canonicalGoVersion(t *testing.T) string {
	t.Helper()

	_, version := canonicalPin(t, "golang/go")

	return strings.TrimPrefix(version, "go")
}

// floorPins are this limen's tool versions as a test names them: godolint in
// the shared tools module, golangci-lint in its own.
func floorPins(godolint, golangci string) rules.ToolPins {
	return rules.NewToolPins(
		"module tools\n\nrequire (\n\tgithub.com/forkcloser/godolint "+godolint+"\n)\n",
		map[string]string{
			"golangci-lint": "module tools/golangci-lint\n\nrequire github.com/golangci/golangci-lint/v2 " + golangci + "\n",
		},
	)
}

// TestGoToolsBelowThisLimenFail: a tool the repository declares at a version
// older than this limen's own fails the check, naming the file, the tool and
// both versions; fix raises it with `go get -tool pkg@version` (the fake go)
// and the check then passes. A development build, which pins nothing, judges
// no floor.
func TestGoToolsBelowThisLimenFail(t *testing.T) {
	t.Parallel()

	const godolint = "github.com/forkcloser/godolint/cmd/godolint"

	policy := rules.DefaultPolicy()
	policy.ToolPins = floorPins("v0.5.1", "v2.15.0")

	files := compliantFiles()
	files[".limen/tools/go.mod"] = goModToolsEverywhere + "\nrequire github.com/forkcloser/godolint v0.4.0\n"
	dir := writeRepo(t, files)

	f := findingByRule(rules.Check(dir, policy), "gotools")
	if f.OK() || f.Path != ".limen/tools/go.mod" {
		t.Fatalf("a tool below this limen's version should fail on the tools module, got: %+v", f)
	}

	for _, want := range []string{godolint, "v0.4.0", "v0.5.1"} {
		if !strings.Contains(f.Message, want) {
			t.Errorf("the finding does not say %q: %s", want, f.Message)
		}
	}

	if f := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "gotools"); !f.OK() {
		t.Errorf("a build that pins nothing judged a floor: %s", f.Message)
	}

	outcome := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: policy, ToolPins: policy.ToolPins}),
		"gotools",
	)
	if outcome.Action != rules.ActionMerged ||
		!strings.Contains(outcome.Message, "raised to this limen's pins: "+godolint+"@v0.5.1") {
		t.Fatalf("got %s (%s), want merged with the tool raised to the pin", outcome.Action, outcome.Message)
	}

	if f := findingByRule(rules.Check(dir, policy), "gotools"); !f.OK() {
		t.Fatalf("the rule does not pass after fix: %s", f.Message)
	}

	outcome = outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: policy, ToolPins: policy.ToolPins}),
		"gotools",
	)
	if outcome.Action != rules.ActionNone {
		t.Errorf("a second fix did %s (%s), want nothing", outcome.Action, outcome.Message)
	}
}

// TestGoToolsFloorOrder: the floor is this limen's version by the order Go
// gives module versions. Older fails; the same version, a newer one, and a
// version either side cannot read as one, pass.
func TestGoToolsFloorOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		have, pin string
		behind    bool
	}{
		{"v0.4.0", "v0.5.1", true},
		{"v0.5.1", "v0.5.1", false},
		{"v0.6.0", "v0.5.1", false},
		{"v0.9.0", "v0.10.0", true},
		{"v0.10.0", "v0.9.0", false},
		{"v1.0.0", "v0.99.99", false},
		// Pseudo-versions order by their timestamp, and one comes before the
		// release it leads to.
		{"v0.0.0-20260101000000-aaaaaaaaaaaa", "v0.0.0-20260201000000-bbbbbbbbbbbb", true},
		{"v0.0.0-20260201000000-bbbbbbbbbbbb", "v0.0.0-20260101000000-aaaaaaaaaaaa", false},
		{"v1.2.3-0.20260101000000-aaaaaaaaaaaa", "v1.2.3", true},
		{"v1.2.3", "v1.2.3-rc.1", false},
		{"v1.2.3-rc.1", "v1.2.3", true},
		{"v1.2.3-rc.2", "v1.2.3-rc.10", true},
		{"v1.2.3-rc.10", "v1.2.3-rc.2", false},
		{"v1.2.3-rc", "v1.2.3-rc.1", true},
		{"v1.2.3-1", "v1.2.3-rc", true},
		// Build metadata does not order.
		{"v2.0.0+incompatible", "v2.0.0", false},
		{"v1.9.0+incompatible", "v2.0.0", true},
		// Not a version: not judged.
		{"v1.2", "v1.3.0", false},
		{"1.2.0", "v1.3.0", false},
		{"v1.2.x", "v1.3.0", false},
		{"v1.2.0-", "v1.3.0", false},
		{"v1.2.0", "latest", false},
	}

	for _, tc := range tests {
		t.Run(tc.have+" against "+tc.pin, func(t *testing.T) {
			t.Parallel()

			policy := rules.DefaultPolicy()
			policy.ToolPins = floorPins(tc.pin, "v2.15.0")

			files := compliantFiles()
			files[".limen/tools/go.mod"] = goModToolsEverywhere + "\nrequire github.com/forkcloser/godolint " + tc.have + "\n"

			f := findingByRule(rules.Check(writeRepo(t, files), policy), "gotools")
			if f.OK() == tc.behind {
				t.Errorf(
					"%s against this limen's %s: ok=%v, want behind=%v (%s)",
					tc.have,
					tc.pin,
					f.OK(),
					tc.behind,
					f.Message,
				)
			}
		})
	}
}

// TestGoToolsIsolatedBelowThisLimen: a tool in a module of its own is held to
// this limen's version of it there, and fix raises it in that module.
func TestGoToolsIsolatedBelowThisLimen(t *testing.T) {
	t.Parallel()

	const (
		modFile = ".limen/tools/golangci-lint/go.mod"
		pkg     = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"
	)

	policy := rules.DefaultPolicy()
	policy.ToolPins = floorPins("v0.5.1", "v2.15.0")

	files := compliantFiles()
	files["go.mod"] = goModBare
	files[".limen/tools/go.mod"] = goModWithTools
	files[modFile] = goModGolangci + "\nrequire github.com/golangci/golangci-lint/v2 v2.14.0\n"
	files[".limen/tools/nilaway/go.mod"] = goModNilaway
	dir := writeRepo(t, files)

	f := findingByRule(rules.Check(dir, policy), "gotools")
	if f.OK() || f.Path != modFile || !strings.Contains(f.Message, "v2.14.0") ||
		!strings.Contains(f.Message, "v2.15.0") {
		t.Fatalf(
			"an isolated tool below this limen's version should fail on its module with both versions, got: %+v",
			f,
		)
	}

	outcome := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: policy, ToolPins: policy.ToolPins}),
		"gotools",
	)
	if outcome.Action != rules.ActionMerged ||
		!strings.Contains(outcome.Message, "raised "+pkg+" in "+modFile+" from v2.14.0 to v2.15.0") {
		t.Fatalf("got %s (%s), want merged with the tool raised in its module", outcome.Action, outcome.Message)
	}

	if f := findingByRule(rules.Check(dir, policy), "gotools"); !f.OK() {
		t.Fatalf("the rule does not pass after fix: %s", f.Message)
	}
}

// requirementOf is the version the go.mod at path, under dir, requires for
// module: the last line that names it, as the fake go appends, or "".
func requirementOf(t *testing.T, dir, path, module string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}

	all := regexp.MustCompile(`(?m)^[ \t]*(?:require[ \t]+)?`+regexp.QuoteMeta(module)+`[ \t]+(v\S+)`).
		FindAllSubmatch(data, -1)
	if len(all) == 0 {
		return ""
	}

	return string(all[len(all)-1][1])
}

// limenPinsRequiring are the pins a release of this tree embeds, limen's own
// modules also requiring stubDep: at shared in .limen/tools/go.mod, at
// nilaway in .limen/tools/nilaway/go.mod, and not at all in golangci-lint's.
func limenPinsRequiring(t *testing.T, shared, nilaway string) rules.ToolPins {
	t.Helper()

	read := func(path string) string {
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
		if err != nil {
			t.Fatalf("reading limen's %s: %v", path, err)
		}

		return string(data)
	}

	return rules.NewToolPins(
		read(".limen/tools/go.mod")+"\nrequire "+stubDep+" "+shared+" // indirect\n",
		map[string]string{
			"golangci-lint": read(".limen/tools/golangci-lint/go.mod"),
			"nilaway": read(
				".limen/tools/nilaway/go.mod",
			) + "\nrequire " + stubDep + " " + nilaway + " // indirect\n",
		},
	)
}

// TestFixGoToolsSeedCarriesLimenRequirements: a tools module fix creates has
// no requirement older than limen's own module of the same name carries.
// The tool's upstream asks for less (the fake go resolves stubDep to
// stubDepUpstream), and limen's module is past it: on a security fix, say.
// Each module is held to its own: golangci-lint's, where limen's module does
// not carry the requirement, keeps what its upstream asks for.
func TestFixGoToolsSeedCarriesLimenRequirements(t *testing.T) {
	t.Parallel()

	files := compliantFiles()
	files["go.mod"] = goModBare
	delete(files, ".limen/tools/go.mod")
	dir := writeRepo(t, files)

	pins := limenPinsRequiring(t, "v1.0.1", "v1.0.2")

	outcome := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy(), ToolPins: pins}),
		"gotools",
	)
	if outcome.Action != rules.ActionMerged {
		t.Fatalf("got %s (%s), want merged", outcome.Action, outcome.Message)
	}

	for path, want := range map[string]string{
		".limen/tools/go.mod":               "v1.0.1",
		".limen/tools/nilaway/go.mod":       "v1.0.2",
		".limen/tools/golangci-lint/go.mod": stubDepUpstream,
	} {
		if got := requirementOf(t, dir, path, stubDep); got != want {
			t.Errorf("%s requires %s at %s, want %s", path, stubDep, got, want)
		}
	}
}

// TestFixGoToolsRaisesRequirementsOnly: when fix raises a tool, a
// requirement older than limen's own module carries is raised with it; one
// already past limen's is left where the project has it, and one limen's
// module carries and this module does not is not added.
func TestFixGoToolsRaisesRequirementsOnly(t *testing.T) {
	t.Parallel()

	const unused = "example.com/limen/only"

	policy := rules.DefaultPolicy()
	policy.ToolPins = rules.NewToolPins(
		"module tools\n\nrequire (\n\tgithub.com/forkcloser/godolint v0.5.1\n\t"+
			stubDep+" v1.0.2 // indirect\n\t"+unused+" v3.0.0 // indirect\n)\n",
		nil,
	)

	for have, want := range map[string]string{"v1.0.0": "v1.0.2", "v1.0.2": "v1.0.2", "v1.5.0": "v1.5.0"} {
		t.Run(have, func(t *testing.T) {
			t.Parallel()

			files := compliantFiles()
			files[".limen/tools/go.mod"] = goModToolsEverywhere +
				"\nrequire github.com/forkcloser/godolint v0.4.0\nrequire " + stubDep + " " + have + " // indirect\n"
			dir := writeRepo(t, files)

			outcome := outcomeFor(
				rules.Fix(t.Context(), dir, rules.FixOptions{Policy: policy, ToolPins: policy.ToolPins}),
				"gotools",
			)
			if outcome.Action != rules.ActionMerged {
				t.Fatalf("got %s (%s), want merged", outcome.Action, outcome.Message)
			}

			if got := requirementOf(t, dir, ".limen/tools/go.mod", stubDep); got != want {
				t.Errorf("%s was at %s and is at %s, want %s", stubDep, have, got, want)
			}

			if got := requirementOf(t, dir, ".limen/tools/go.mod", unused); got != "" {
				t.Errorf("fix added %s at %s: the module did not require it", unused, got)
			}
		})
	}
}

// TestGoToolsFloorIsTheToolsOnly: a module whose tools are at this limen's
// versions passes with a requirement older than limen's own module carries,
// and fix leaves it alone: past the seed, a requirement moves with the
// repository's own alerts.
func TestGoToolsFloorIsTheToolsOnly(t *testing.T) {
	t.Parallel()

	policy := rules.DefaultPolicy()
	policy.ToolPins = rules.NewToolPins(
		"module tools\n\nrequire (\n\tgithub.com/forkcloser/godolint v0.5.1\n\t"+stubDep+" v1.0.2 // indirect\n)\n",
		nil,
	)

	const gomod = goModToolsEverywhere +
		"\nrequire github.com/forkcloser/godolint v0.5.1\nrequire " + stubDep + " v1.0.0 // indirect\n"

	files := compliantFiles()
	files[".limen/tools/go.mod"] = gomod
	dir := writeRepo(t, files)

	if f := findingByRule(rules.Check(dir, policy), "gotools"); !f.OK() {
		t.Fatalf("a requirement that is no tool was held to a floor: %s", f.Message)
	}

	outcome := outcomeFor(
		rules.Fix(t.Context(), dir, rules.FixOptions{Policy: policy, ToolPins: policy.ToolPins}),
		"gotools",
	)
	if outcome.Action != rules.ActionNone {
		t.Fatalf("got %s (%s), want nothing done", outcome.Action, outcome.Message)
	}

	if data, _ := os.ReadFile(filepath.Join(dir, ".limen", "tools", "go.mod")); string(data) != gomod {
		t.Errorf("fix rewrote a module it had no cause to touch:\n%s", data)
	}
}

// TestFixGoToolsWritesAModuleWholeOrNotAtAll: a raise that fails leaves the
// module as it was, so the rule still fails it and the next fix does the
// whole of it. A module left with its tools declared and its requirements
// at upstream's would pass from then on, and never be raised.
func TestFixGoToolsWritesAModuleWholeOrNotAtAll(t *testing.T) {
	t.Parallel()

	policy := rules.DefaultPolicy()
	policy.ToolPins = limenPinsRequiring(t, "v1.0.1", "v1.0.2")
	opts := rules.FixOptions{Policy: policy, ToolPins: policy.ToolPins}

	const nilaway = ".limen/tools/nilaway/"

	files := compliantFiles()
	files["go.mod"] = goModBare
	files[".limen/tools/go.mod"] = goModWithTools
	files[".limen/tools/golangci-lint/go.mod"] = goModGolangci
	files[nilaway+stubFailsTheRaise] = ""
	dir := writeRepo(t, files)

	outcome := outcomeFor(rules.Fix(t.Context(), dir, opts), "gotools")
	if outcome.Action != rules.ActionAdvisory || !strings.Contains(outcome.Message, "run limen fix again") ||
		!strings.Contains(outcome.Message, "nothing of that step is kept") {
		t.Fatalf(
			"got %s (%s), want the advisory to say nothing is kept and to run fix again",
			outcome.Action,
			outcome.Message,
		)
	}

	seeded, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(nilaway+"go.mod")))
	if strings.Contains(string(seeded), "nilaway/cmd/nilaway") || strings.Contains(string(seeded), stubDep) {
		t.Errorf("the module keeps what the failed write put in it:\n%s", seeded)
	}

	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(nilaway+"go.sum"))); err == nil {
		t.Error("the module keeps the go.sum of the failed write")
	}

	if f := findingByRule(rules.Check(dir, policy), "gotools"); f.OK() {
		t.Fatal("the rule passes a module whose write failed")
	}

	outcome = outcomeFor(rules.Fix(t.Context(), dir, opts), "gotools")
	if outcome.Action != rules.ActionMerged {
		t.Fatalf("the next fix did %s (%s), want merged", outcome.Action, outcome.Message)
	}

	if got := requirementOf(t, dir, nilaway+"go.mod", stubDep); got != "v1.0.2" {
		t.Errorf("after the next fix %s is at %s, want v1.0.2", stubDep, got)
	}

	if f := findingByRule(rules.Check(dir, policy), "gotools"); !f.OK() {
		t.Fatalf("the rule does not pass after fix: %s", f.Message)
	}
}

// TestFixGoToolsPutsBackAModuleItCouldNotRaise: the same for a module that
// was there, its tool below this limen's: a failed raise leaves it byte for
// byte as it was, still failed for the tool, and the next fix raises both.
func TestFixGoToolsPutsBackAModuleItCouldNotRaise(t *testing.T) {
	t.Parallel()

	policy := rules.DefaultPolicy()
	policy.ToolPins = rules.NewToolPins(
		"module tools\n\nrequire (\n\tgithub.com/forkcloser/godolint v0.5.1\n\t"+stubDep+" v1.0.2 // indirect\n)\n",
		nil,
	)
	opts := rules.FixOptions{Policy: policy, ToolPins: policy.ToolPins}

	const (
		gomod = goModToolsEverywhere +
			"\nrequire github.com/forkcloser/godolint v0.4.0\nrequire " + stubDep + " v1.0.0 // indirect\n"
		gosum = "the sums the project had\n"
	)

	files := compliantFiles()
	files[".limen/tools/go.mod"] = gomod
	files[".limen/tools/go.sum"] = gosum
	files[".limen/tools/"+stubFailsTheRaise] = ""
	dir := writeRepo(t, files)

	if outcome := outcomeFor(rules.Fix(t.Context(), dir, opts), "gotools"); outcome.Action != rules.ActionAdvisory {
		t.Fatalf("got %s (%s), want advisory", outcome.Action, outcome.Message)
	}

	for name, want := range map[string]string{"go.mod": gomod, "go.sum": gosum} {
		if got, _ := os.ReadFile(filepath.Join(dir, ".limen", "tools", name)); string(got) != want {
			t.Errorf("%s is not as it was after the failed write:\n%s", name, got)
		}
	}

	if f := findingByRule(rules.Check(dir, policy), "gotools"); f.OK() {
		t.Fatal("the rule passes a module whose tool is still below this limen's")
	}

	if outcome := outcomeFor(rules.Fix(t.Context(), dir, opts), "gotools"); outcome.Action != rules.ActionMerged {
		t.Fatalf("the next fix did %s (%s), want merged", outcome.Action, outcome.Message)
	}

	if got := requirementOf(t, dir, ".limen/tools/go.mod", stubDep); got != "v1.0.2" {
		t.Errorf("after the next fix %s is at %s, want v1.0.2", stubDep, got)
	}
}
