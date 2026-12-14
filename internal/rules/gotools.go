package rules

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The gotools rule: every repository declares the Go-built tools the shared
// recipes run as `tool` directives in .limen/tools/go.mod, a module of its own, so
// each is compiled by the repository's pinned toolchain (see book/tooling.md,
// "Go-built tools are go.mod tools"). These were aqua go_install packages
// once; aqua builds such a package one time per tool version, with whichever
// project's pinned go ran it first, and then shares the binary across
// projects — nothing pins the compiler behind the binary that runs, and an
// analyzer that embeds Go's source loader cannot even read a module newer
// than the go that built it. The tool directive is the only pin that makes
// that impossible.
//
// The directives live in .limen/tools/go.mod, limen's module, so the tools'
// dependency graphs never reach the project's. Four tools are required
// everywhere (git-validation, godolint, dot, yamlfmt: the lint and fix recipes
// of every repository run them); a repository whose root carries a go.mod adds
// the Go-source analyzers and the test runner. The project's own go.mod is the project's: a tool
// directive there is none of this rule's business.
const (
	ruleGoTools    = "gotools"
	goModFile      = "go.mod"
	goSumFile      = "go.sum"
	goToolsDir     = ".limen/tools"
	goToolsModFile = goToolsDir + slash + goModFile

	// goToolsModulePath is the tools module's path element: the directory is
	// dotted so `./...` skips it and a project's own tools/ is its own, and a
	// module path element may not begin with a dot, so the two differ.
	goToolsModulePath = "tools"

	// go.mod directive keywords, as they open a line.
	toolDirective   = "tool "
	moduleDirective = "module "

	// The go subcommand that moves a tool directive, and its flag.
	goGetVerb  = "get"
	goToolFlag = "-tool"

	// Module-relative paths always join with a slash, whatever the platform.
	slash = "/"

	// The go directive seeded when neither a root go.mod nor an aqua golang/go
	// pin says otherwise: the first release with tool directives.
	fallbackGoDirective = "go 1.24"
)

// goToolsEverywhere are the tool packages every repository must declare, in
// the order the message lists them: the shared recipes run them regardless
// of language.
//
//nolint:gochecknoglobals // immutable baseline data.
var goToolsEverywhere = []string{
	"github.com/forkcloser/git-validation/cmd/git-validation",
	"github.com/forkcloser/godolint/cmd/godolint",
	"github.com/forkcloser/dot/cmd/dot",
	"github.com/forkcloser/yamlfmt/cmd/yamlfmt",
}

// goSourceAnalyzers are the tool packages a Go module must declare on top:
// the analyzers that load the project's source.
//
//nolint:gochecknoglobals // immutable baseline data.
var goSourceAnalyzers = []string{
	"golang.org/x/tools/cmd/deadcode",
	"golang.org/x/vuln/cmd/govulncheck",
	"github.com/forkcloser/go-licenses/cmd/go-licenses",
}

// goTestTools are the tool packages a Go module declares for its test lanes.
//
//nolint:gochecknoglobals // immutable baseline data.
var goTestTools = []string{
	"gotest.tools/gotestsum",
}

// isolatedGoTools are the tools a Go module declares each in a module of its
// own, .limen/tools/<name>/go.mod, keyed by the name the tool builds as. A tool
// goes here when its dependency graph must stay its upstream's exactly:
// minimal version selection across the shared .limen/tools/go.mod would lift the
// analyzers golangci-lint bundles past the versions upstream tested, which
// upstream states is unsupported, and a module of its own resolves to
// upstream's go.mod and nothing else. Built here by the pinned toolchain
// like every other directive, so it can never skew from the Go it analyzes.
//
//nolint:gochecknoglobals // immutable baseline data.
var isolatedGoTools = map[string]string{
	"golangci-lint": "github.com/golangci/golangci-lint/v2/cmd/golangci-lint",
	// NilAway: no tagged release, pinned by pseudo-version, under active
	// development with breaking changes announced; its graph stays its own.
	"nilaway": "go.uber.org/nilaway/cmd/nilaway",
}

// goToolsAquaRetired are the aqua packages the tool directives replaced: a
// manifest still pinning one carries an upstream-built binary beside the
// one the toolchain builds, and the aqua rule retires it.
//
//nolint:gochecknoglobals // immutable baseline data.
var goToolsAquaRetired = []string{
	"golangci/golangci-lint",
	"gotestyourself/gotestsum",
	"forkcloser/yamlfmt",
}

// aquaGoPin finds the golang/go pin of an aqua manifest (`golang/go@go1.N.M`,
// one-line form, which the aqua rule enforces) and captures its version.
var aquaGoPin = regexp.MustCompile(
	`(?m)^\s*-\s*name:\s*['"]?golang/go@go(\S+?)['"]?\s*(#.*)?$`,
)

// ToolPins are the module versions limen's own tools modules require, read
// from their go.mod files: what fix seeds a missing tool directive at, so a
// seeded tool is the version this limen release was tested with, and the
// floor of a tool a repository already declares, since the recipes of this
// release are proven with these versions and no older. Every requirement is
// kept, not the tools' alone: a module fix writes is left with none older
// than limen's own carries (raiseToPins). Each tools module resolves on its
// own, so an isolated tool's versions are kept apart from the shared
// module's. The zero value is a development build's: it pins nothing, fix
// refuses to seed, and no floor is judged.
type ToolPins struct {
	shared   map[string]string
	isolated map[string]map[string]string
}

// NewToolPins parses .limen/tools/go.mod (shared) and each .limen/tools/<name>/go.mod
// (isolated, keyed by name) into the versions they require.
func NewToolPins(shared string, isolated map[string]string) ToolPins {
	pins := ToolPins{shared: goModRequires(shared), isolated: map[string]map[string]string{}}
	for name, gomod := range isolated {
		pins.isolated[name] = goModRequires(gomod)
	}

	return pins
}

// version is the version pinned for pkg in the shared tools module, or "".
func (p ToolPins) version(pkg string) string { return moduleVersion(p.shared, pkg) }

// isolatedVersion is the version pinned for pkg in tool name's own module,
// or "".
func (p ToolPins) isolatedVersion(name, pkg string) string {
	return moduleVersion(p.isolated[name], pkg)
}

// moduleVersion finds the module that provides pkg — the longest required
// module path that is pkg or a prefix of it at a path boundary — and returns
// its version, or "".
func moduleVersion(requires map[string]string, pkg string) string {
	best, version := "", ""

	for module, v := range requires {
		if (pkg == module || strings.HasPrefix(pkg, module+slash)) && len(module) > len(best) {
			best, version = module, v
		}
	}

	return version
}

// goModRequires parses the require directives of a go.mod, one-line and
// block form, comments stripped: module path to version.
func goModRequires(gomod string) map[string]string {
	requires := map[string]string{}
	inBlock := false

	for raw := range strings.SplitSeq(gomod, "\n") {
		line := raw
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}

		fields := strings.Fields(line)

		switch {
		case len(fields) == 0:
			continue
		case inBlock && fields[0] == ")":
			inBlock = false
		case inBlock && len(fields) == 2:
			requires[fields[0]] = fields[1]
		case fields[0] == "require" && len(fields) == 2 && fields[1] == "(":
			inBlock = true
		case fields[0] == "require" && len(fields) == 3:
			requires[fields[1]] = fields[2]
		default:
			// any other directive
		}
	}

	return requires
}

// requiredGoTools lists the tool packages a repository must declare: the
// everywhere set, plus the analyzers and the test runner when the root
// carries a go.mod (rootMod is its text, nil when there is none). The aqua rule's retired set is built
// from these same tables (retiredCanonicalPkgs): one doctrine, two rules
// enforcing its two halves from one source.
func requiredGoTools(rootMod []byte) []string {
	if rootMod == nil {
		return slices.Clone(goToolsEverywhere)
	}

	return slices.Concat(goToolsEverywhere, goSourceAnalyzers, goTestTools)
}

// rootGoMod reads the project's go.mod: its text, or nil when the repository
// is not a Go module.
func rootGoMod(root string) []byte {
	rootMod, err := readRepoFile(root, goModFile)
	if err != nil {
		return nil
	}

	return rootMod
}

// checkGoTools evaluates the rule.
func checkGoTools(root string, pins ToolPins) Finding {
	rootMod := rootGoMod(root)
	required := requiredGoTools(rootMod)

	toolsMod, err := readRepoFile(root, goToolsModFile)
	if err != nil {
		return fail(
			ruleGoTools,
			goToolsModFile,
			goToolsModFile+": missing; "+missingGoModToolsMessage(required),
		)
	}

	missing := missingGoModTools(string(toolsMod), required)
	if len(missing) > 0 {
		return fail(ruleGoTools, goToolsModFile, goToolsModFile+": "+missingGoModToolsMessage(missing))
	}

	if rootMod != nil {
		if missing := missingIsolatedGoTools(root); len(missing) > 0 {
			return fail(ruleGoTools, isolatedGoModFile(missing[0]), isolatedGoToolsMessage(missing))
		}
	}

	if behind := behindGoTools(root, rootMod, string(toolsMod), pins); len(behind) > 0 {
		return fail(ruleGoTools, behind[0].file, behindGoToolsMessage(behind))
	}

	return Finding{
		Rule:    ruleGoTools,
		Status:  StatusOK,
		Path:    goToolsModFile,
		Message: goToolsPassMessage,
	}
}

// A toolBehind is a Go-built tool a repository declares at a version older
// than this limen's own: the recipes of this release were proven with want,
// and nothing says they work with have.
type toolBehind struct {
	// file is the go.mod that declares it; isolated is the tool's name when
	// that is a module of its own, empty for the shared tools module.
	file, isolated string
	pkg            string
	have, want     string
}

// behindGoTools lists the required tools the repository declares below this
// limen's pins: in the shared tools module, then, for a Go module, in each
// isolated tool's own. A tool ahead of the pin is the project's choice and
// is left alone; one whose version either side cannot name is not judged.
func behindGoTools(root string, rootMod []byte, toolsMod string, pins ToolPins) []toolBehind {
	var behind []toolBehind

	requires := goModRequires(toolsMod)

	for _, pkg := range requiredGoTools(rootMod) {
		have, want := moduleVersion(requires, pkg), pins.version(pkg)
		if moduleVersionOlder(have, want) {
			behind = append(behind, toolBehind{file: goToolsModFile, pkg: pkg, have: have, want: want})
		}
	}

	if rootMod == nil {
		return behind
	}

	names := make([]string, 0, len(isolatedGoTools))
	for name := range isolatedGoTools {
		names = append(names, name)
	}

	slices.Sort(names)

	for _, name := range names {
		gomod, err := readRepoFile(root, isolatedGoModFile(name))
		if err != nil {
			continue
		}

		pkg := isolatedGoTools[name]

		have, want := moduleVersion(goModRequires(string(gomod)), pkg), pins.isolatedVersion(name, pkg)
		if moduleVersionOlder(have, want) {
			behind = append(
				behind,
				toolBehind{file: isolatedGoModFile(name), isolated: name, pkg: pkg, have: have, want: want},
			)
		}
	}

	return behind
}

// behindGoToolsMessage names each tool below its floor with both versions.
func behindGoToolsMessage(behind []toolBehind) string {
	parts := make([]string, 0, len(behind))
	for _, tool := range behind {
		parts = append(parts, tool.file+" has "+tool.pkg+" at "+tool.have+", older than "+tool.want)
	}

	return strings.Join(parts, listSeparator) +
		" — the recipes of this limen were proven with its own versions of the tools and no older; limen fix raises them"
}

// isolatedGoModFile is the go.mod of an isolated tool's module.
func isolatedGoModFile(name string) string {
	return goToolsDir + slash + name + slash + goModFile
}

// missingIsolatedGoTools names the isolated tools whose module is absent or
// lacks its directive, sorted.
func missingIsolatedGoTools(root string) []string {
	var missing []string

	for name, pkg := range isolatedGoTools {
		gomod, err := readRepoFile(root, isolatedGoModFile(name))
		if err != nil || !goModToolDirectives(string(gomod))[pkg] {
			missing = append(missing, name)
		}
	}

	slices.Sort(missing)

	return missing
}

// isolatedGoToolsMessage names each missing isolated tool with its module.
func isolatedGoToolsMessage(missing []string) string {
	pairs := make([]string, 0, len(missing))
	for _, name := range missing {
		pairs = append(pairs, isolatedGoModFile(name)+" lacks 'tool "+isolatedGoTools[name]+"'")
	}

	return strings.Join(pairs, listSeparator) +
		" — each is built by the pinned toolchain from a module of its own (limen fix creates it)"
}

// listSeparator joins package lists in messages.
const listSeparator = ", "

// goGetThenTidy runs one `go get` in the tools module, raises what that left
// below limen's own module (pinned, see raiseToPins), then `go mod tidy`,
// and returns the first failure's output, or "" when all succeeded.
//
// All three or none: on a failure the module's go.mod and go.sum are put
// back as they were before the first of them, and the failure says so, or
// says that they could not be. The first step alone leaves a module that declares its
// tools at limen's versions, which is all the check and a later fix look
// for, so a raise that failed once would never be tried again.
func goGetThenTidy(ctx context.Context, toolsRoot string, getArgs []string, pinned map[string]string) string {
	putBack := moduleAsItIs(toolsRoot)

	out := runGo(ctx, toolsRoot, getArgs...)
	if out == "" {
		out = raiseToPins(ctx, toolsRoot, pinned)
	}

	if out == "" {
		out = runGo(ctx, toolsRoot, "mod", "tidy")
	}

	if out == "" {
		return ""
	}

	if err := putBack(); err != nil {
		return out + "; and the module could not be put back as it was: " + err.Error()
	}

	return out + "; nothing of that step is kept"
}

// moduleAsItIs reads the go.mod and go.sum of the tools module at toolsRoot
// and returns what puts them back: the content each had, and no file where
// there was none. A file that could not be read is left as it is found.
func moduleAsItIs(toolsRoot string) func() error {
	type kept struct {
		path    string
		content []byte
		there   bool
	}

	var files []kept

	for _, name := range []string{goModFile, goSumFile} {
		content, err := readRepoFile(toolsRoot, name)
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			files = append(files, kept{path: filepath.Join(toolsRoot, name), content: content, there: err == nil})
		}
	}

	return func() error {
		var failed []error

		for _, file := range files {
			if file.there {
				failed = append(failed, os.WriteFile(file.path, file.content, filePermissions))

				continue
			}

			if err := os.Remove(file.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failed = append(failed, err)
			}
		}

		return errors.Join(failed...)
	}
}

// raiseToPins moves every requirement of the tools module at toolsRoot that
// limen's own module (pinned) carries at a newer version up to limen's, in
// one `go get`: "" when there was nothing to raise or the raise succeeded,
// the failure otherwise. `go get -tool` resolves a tool's requirements to
// the minimum its upstream asks for, and limen's module may be past that, on
// a security fix; without this a seeded module starts behind the one the
// release ran. A requirement limen's module does not carry, or carries no
// newer, is left as it is: nothing is added and nothing lowered.
func raiseToPins(ctx context.Context, toolsRoot string, pinned map[string]string) string {
	gomod, err := readRepoFile(toolsRoot, goModFile)
	if err != nil {
		return "could not read " + goModFile + " after go get: " + err.Error()
	}

	var specs []string

	for module, have := range goModRequires(string(gomod)) {
		if want := pinned[module]; moduleVersionOlder(have, want) {
			specs = append(specs, module+"@"+want)
		}
	}

	if len(specs) == 0 {
		return ""
	}

	slices.Sort(specs)

	return runGo(ctx, toolsRoot, append([]string{goGetVerb}, specs...)...)
}

// goToolsPassMessage is the check and fix wording for a complete module.
const goToolsPassMessage = goToolsModFile + " declares the Go-built tools as tool directives"

// missingGoModTools returns the required tool packages the go.mod text does
// not declare, in required order.
func missingGoModTools(gomod string, required []string) []string {
	declared := goModToolDirectives(gomod)

	var missing []string

	for _, pkg := range required {
		if !declared[pkg] {
			missing = append(missing, pkg)
		}
	}

	return missing
}

// goModToolDirectives parses the tool directives out of a go.mod: both the
// one-line form (`tool pkg`) and the block form (`tool (` … `)`), comments
// stripped. Only the directive shape matters; versions live in the require
// block and are the project's own (Renovate bumps them).
func goModToolDirectives(gomod string) map[string]bool {
	tools := map[string]bool{}
	inBlock := false

	for raw := range strings.SplitSeq(gomod, "\n") {
		line := raw
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}

		line = strings.TrimSpace(line)

		switch {
		case line == "":
			continue
		case inBlock && line == ")":
			inBlock = false
		case inBlock:
			tools[line] = true
		case line == "tool (":
			inBlock = true
		case strings.HasPrefix(line, toolDirective):
			tools[strings.TrimSpace(strings.TrimPrefix(line, toolDirective))] = true
		default:
			// any other directive: not a tool line
		}
	}

	return tools
}

// missingGoModToolsMessage is the check failure wording; the fix advisory
// appends what it tried.
func missingGoModToolsMessage(missing []string) string {
	return "missing tool directive(s) for " + strings.Join(missing, ", ") +
		" (see book/tooling.md, \"Go-built tools are go.mod tools\")"
}

// remediateGoTools makes .limen/tools/go.mod carry the required tools: it writes a bare
// .limen/tools/go.mod when there is none (module path <root>/tools and the root's
// go directive in a Go repository; `tools` and the aqua-pinned go elsewhere),
// adds the missing directives there with `go get -tool` at the versions this
// limen's own tools modules pin (pins; never @latest, which would make the
// seeded version depend on the day fix ran), raises any other requirement
// that left older than limen's own, and runs `go mod tidy`. The
// root go.mod is never read for directives, let alone rewritten. Renovate
// bumps the seeded versions from there. A development build carries no pins
// and ends as an advisory instead of seeding. The go steps need the pinned go
// on PATH and the network: when either is unavailable the module is left as
// it was and the rule ends as an advisory, to run fix again.
func remediateGoTools(ctx context.Context, root string, pins ToolPins) Outcome {
	rootMod := rootGoMod(root)

	var done []string

	created, seedAdvisory := ensureGoToolsModule(root, rootMod)
	if seedAdvisory != nil {
		return *seedAdvisory
	}

	if created != "" {
		done = append(done, created)
	}

	toolsRoot := filepath.Join(root, goToolsDir)

	toolsMod, err := readRepoFile(root, goToolsModFile)
	if err != nil {
		return goToolsAdvisory(goToolsModFile, "could not read "+goToolsModFile+": "+err.Error())
	}

	missing := missingGoModTools(string(toolsMod), requiredGoTools(rootMod))

	// The isolated modules count toward "nothing to do": a complete
	// .limen/tools/go.mod says nothing about them.
	var isolated []string
	if rootMod != nil {
		isolated = missingIsolatedGoTools(root)
	}

	behind := behindGoTools(root, rootMod, string(toolsMod), pins)

	if len(missing) == 0 && len(isolated) == 0 && len(behind) == 0 && len(done) == 0 {
		return Outcome{
			Rule:    ruleGoTools,
			Action:  ActionNone,
			Path:    goToolsModFile,
			Message: goToolsPassMessage,
		}
	}

	if len(missing) > 0 {
		step, advisory := addPinnedGoTools(ctx, toolsRoot, pins, missing)
		if advisory != nil {
			return *advisory
		}

		done = append(done, step)
	}

	steps, advisory := seedIsolatedGoTools(ctx, root, rootMod, pins)
	if advisory != nil {
		return *advisory
	}

	raised, advisory := raiseGoTools(ctx, root, rootMod, behind, pins)
	if advisory != nil {
		return *advisory
	}

	return Outcome{
		Rule:    ruleGoTools,
		Action:  ActionMerged,
		Path:    goToolsModFile,
		Message: strings.Join(slices.Concat(done, steps, raised), "; "),
	}
}

// raiseGoTools moves each tool below its floor up to this limen's pin: one
// `go get -tool` for those of the shared module, one in each isolated
// module. It never lowers a version: behind holds only what is older.
func raiseGoTools(
	ctx context.Context,
	root string,
	rootMod []byte,
	behind []toolBehind,
	pins ToolPins,
) ([]string, *Outcome) {
	var (
		done   []string
		shared []toolBehind
	)

	for _, tool := range behind {
		if tool.isolated == "" {
			shared = append(shared, tool)

			continue
		}

		if outcome := remediateIsolatedGoTool(ctx, root, rootMod, tool.isolated, pins); outcome != nil {
			return nil, outcome
		}

		done = append(done, "raised "+tool.pkg+" in "+tool.file+" from "+tool.have+" to "+tool.want)
	}

	if len(shared) == 0 {
		return done, nil
	}

	specs := make([]string, 0, len(shared))
	for _, tool := range shared {
		specs = append(specs, tool.pkg+"@"+tool.want)
	}

	step, advisory := goToolsGet(
		ctx,
		filepath.Join(root, goToolsDir),
		specs,
		pins.shared,
		behindGoToolsMessage(shared),
		"raised to this limen's pins: ",
		" (go -C "+goToolsDir+" get -tool, then go -C "+goToolsDir+" mod tidy)",
	)
	if advisory != nil {
		return nil, advisory
	}

	return append(done, step), nil
}

// ensureGoToolsModule writes a bare .limen/tools/go.mod when there is none:
// the step done ("" when the module was there), or the advisory when the
// write failed.
func ensureGoToolsModule(root string, rootMod []byte) (string, *Outcome) {
	if _, err := readRepoFile(root, goToolsModFile); err == nil {
		return "", nil
	}

	seed := bareToolsGoMod(string(rootMod), aquaGoDirective(root))
	if err := writeFile(root, goToolsModFile, seed); err != nil {
		advisory := goToolsAdvisory(goToolsModFile, "could not write "+goToolsModFile+": "+err.Error())

		return "", &advisory
	}

	return "created " + goToolsModFile, nil
}

// seedIsolatedGoTools seeds every isolated tool module a Go repository lacks
// (none is asked of a repository without a root go.mod): the steps done, or
// the advisory that stopped it.
func seedIsolatedGoTools(ctx context.Context, root string, rootMod []byte, pins ToolPins) ([]string, *Outcome) {
	if rootMod == nil {
		return nil, nil
	}

	var done []string

	for _, name := range missingIsolatedGoTools(root) {
		if outcome := remediateIsolatedGoTool(ctx, root, rootMod, name, pins); outcome != nil {
			return nil, outcome
		}

		done = append(done, "created "+isolatedGoModFile(name)+" with 'tool "+isolatedGoTools[name]+
			"' (go get -tool, then go mod tidy, in that module)")
	}

	return done, nil
}

// goToolsGet moves the tool directives in the tools module to specs
// (`pkg@version` adds or moves one), raises its other requirements to
// pinned, limen's own, then tidies. The
// step done reads prefix, the specs, suffix; when a go step fails the
// advisory carries failure (the check's wording) and what go said.
func goToolsGet(
	ctx context.Context,
	toolsRoot string,
	specs []string,
	pinned map[string]string,
	failure, prefix, suffix string,
) (string, *Outcome) {
	getArgs := append([]string{goGetVerb, goToolFlag}, specs...)

	if out := goGetThenTidy(ctx, toolsRoot, getArgs, pinned); out != "" {
		advisory := goToolsAdvisory(goToolsModFile, failure+"; "+out)

		return "", &advisory
	}

	return prefix + strings.Join(specs, listSeparator) + suffix, nil
}

// addPinnedGoTools adds the missing directives to the tools module at the
// versions pins carry for them, then tidies: the step done, or the advisory
// when pins carry nothing for one of them or a go step failed.
func addPinnedGoTools(ctx context.Context, toolsRoot string, pins ToolPins, missing []string) (string, *Outcome) {
	specs, unpinned := pinnedSpecs(pins, missing)
	if unpinned != "" {
		advisory := unpinnedGoToolAdvisory(goToolsModFile, missingGoModToolsMessage(missing), unpinned)

		return "", &advisory
	}

	return goToolsGet(
		ctx,
		toolsRoot,
		specs,
		pins.shared,
		missingGoModToolsMessage(missing),
		"added tool directive(s) for ",
		" at this limen's pins (go -C "+goToolsDir+" get -tool, then go -C "+goToolsDir+" mod tidy)",
	)
}

// pinnedSpecs are pkgs as `go get` specs at the versions pins carry for them;
// unpinned names the first package pins carry nothing for, and specs is then
// nil.
func pinnedSpecs(pins ToolPins, pkgs []string) (specs []string, unpinned string) {
	for _, pkg := range pkgs {
		version := pins.version(pkg)
		if version == "" {
			return nil, pkg
		}

		specs = append(specs, pkg+"@"+version)
	}

	return specs, ""
}

// unpinnedGoToolAdvisory is the outcome when this limen pins no version for
// pkg: a development build, whose tools go.mod files were never embedded.
// Seeding at @latest instead would make the version depend on the day fix ran.
func unpinnedGoToolAdvisory(path, failure, pkg string) Outcome {
	return Outcome{
		Rule:   ruleGoTools,
		Action: ActionAdvisory,
		Path:   path,
		Message: failure + "; this limen pins no version for " + pkg +
			" (a development build embeds no tool pins): run a released limen, or add the directive by hand" +
			" at the version limen's own tools module requires",
	}
}

// remediateIsolatedGoTool seeds one isolated tool module and pins its
// directive at the version this limen's own module for it requires, with no
// other requirement older than that module's; nil on success, the advisory
// otherwise.
func remediateIsolatedGoTool(ctx context.Context, root string, rootMod []byte, name string, pins ToolPins) *Outcome {
	modFile := isolatedGoModFile(name)
	pkg := isolatedGoTools[name]

	version := pins.isolatedVersion(name, pkg)
	if version == "" {
		advisory := unpinnedGoToolAdvisory(modFile, isolatedGoToolsMessage([]string{name}), pkg)

		return &advisory
	}

	if _, err := readRepoFile(root, modFile); err != nil {
		seed := bareGoMod(string(rootMod), aquaGoDirective(root), goToolsModulePath+slash+name,
			"// "+name+"'s own module: its dependency graph stays exactly its upstream's,\n"+
				"// which a shared tools module could not promise (book/tooling.md).\n")
		if err := writeFile(root, modFile, seed); err != nil {
			advisory := goToolsAdvisory(modFile, "could not write "+modFile+": "+err.Error())

			return &advisory
		}
	}

	getArgs := []string{goGetVerb, goToolFlag, pkg + "@" + version}
	if out := goGetThenTidy(ctx, filepath.Join(root, goToolsDir, name), getArgs, pins.isolated[name]); out != "" {
		advisory := goToolsAdvisory(modFile, isolatedGoToolsMessage([]string{name})+"; "+out)

		return &advisory
	}

	return nil
}

// bareToolsGoMod is the tools module before any directive. In a Go repository
// (rootMod non-empty) the module path is the root's with /tools appended and
// the go directive is the root's, so the tools are built for the same
// language version as the project; elsewhere the module is `tools` and the
// go directive is the caller's (the aqua-pinned go, see aquaGoDirective).
func bareToolsGoMod(rootMod, goDirective string) string {
	return bareGoMod(rootMod, goDirective, goToolsModulePath,
		"// The Go-built tools the shared recipes run, pinned as tool directives\n"+
			"// in a module of their own so their dependency graph never reaches the\n"+
			"// project's go.mod (book/tooling.md).\n")
}

// bareGoMod is a tools module before any directive, opened by the given
// comment, with the module path element(s) pathSuffix (`tools`,
// `tools/<name>`; never the dotted directory, which a module path may not
// carry): the root module's path with pathSuffix appended and the root's go
// directive in a Go repository, else `<pathSuffix's last element>` and the
// caller's go directive.
func bareGoMod(rootMod, goDirective, pathSuffix, comment string) string {
	module, goLine := pathSuffix[strings.LastIndex(pathSuffix, slash)+1:], goDirective

	for raw := range strings.SplitSeq(rootMod, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, moduleDirective):
			module = strings.TrimSpace(strings.TrimPrefix(line, moduleDirective)) + slash + pathSuffix
		case strings.HasPrefix(line, "go "):
			goLine = line
		default:
			// other directives: not part of the seed
		}
	}

	return comment + moduleDirective + module + "\n\n" + goLine + "\n"
}

// aquaGoDirective is the go directive matching the repository's aqua golang/go
// pin — the toolchain that will build the tools, so the seeded module can
// never ask for a newer go than the one on the hermetic PATH. Without a
// manifest or a pin, the fallback.
func aquaGoDirective(root string) string {
	m := aquaGoPin.FindStringSubmatch(string(readAquaPins(root)))
	if m == nil {
		return fallbackGoDirective
	}

	return "go " + m[1]
}

// runGo runs the pinned go with args in dir and returns "" on success, or a
// one-line description of the failure.
func runGo(ctx context.Context, dir string, args ...string) string {
	// The pinned go on the hermetic PATH; args are fixed lists plus baseline
	// package paths.
	cmd := exec.CommandContext(ctx, "go", args...) // #nosec G204 -- see above.
	cmd.Dir = dir

	combined, err := cmd.CombinedOutput()
	if err == nil {
		return ""
	}

	return fmt.Sprintf("`go %s` failed (%v: %s)", strings.Join(args, " "), err, strings.TrimSpace(string(combined)))
}

// goToolsAdvisory is the outcome when a tools module could not be written.
// The remedy is fix again and no command to run by hand: `go get -tool` by
// hand would leave the module without what fix raises after it.
func goToolsAdvisory(path, reason string) Outcome {
	return Outcome{
		Rule:    ruleGoTools,
		Action:  ActionAdvisory,
		Path:    path,
		Message: reason + " — run limen fix again with the pinned go on PATH and the network",
	}
}
