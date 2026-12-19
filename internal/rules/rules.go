// Package rules verifies a repository against Farcloser's mandatory-files
// policy: every repository must carry a recognized LICENSE, an .editorconfig, a
// .gitignore, a .gitattributes, a README, a .justfile, and an aqua manifest
// pinning its tooling.
// The policy is documented in book/mandatory-files.md and book/tooling.md.
package rules

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/farcloser/limen"
	"github.com/farcloser/limen/internal/license"
)

// Well-known file names the rules act on, shared between check and fix.
const (
	gitDirName      = ".git"
	justfileName    = ".justfile"
	carriageReturn  = "\r"
	readmeFileName  = "README.md"
	licenseFileName = "LICENSE"
	ruleAqua        = "aqua"

	// The project's pins live in .hermetic/, where hermetic's own walk finds
	// them (aqua's finder never looks there: only hermetic resolves them); a
	// local registry path inside them is relative to .hermetic/. The
	// manifest and the policy carry hermetic's names; the checksums keep
	// aqua's, the library writing that file beside the config under a fixed
	// name.
	aquaDir           = ".hermetic"
	aquaManifestFile  = aquaDir + "/hermetic.yaml"
	aquaChecksumsFile = aquaDir + "/aqua-checksums.json"
	aquaPolicyFile    = aquaDir + "/policy.yaml"

	// The canonical tool set, content-pinned, which the manifest imports, and
	// the local registry beside it; hermetic's names, like the project's.
	aquaPackagesFile = ".limen/hermetic.yaml"
	aquaRegistryFile = ".limen/hermetic-registry.yaml"

	// The .github surface (see book/mandatory-files.md): the first two are
	// content-pinned limen machinery, the rest are seeded once and then the
	// project's own.
	pathWorkflowChecksum = ".github/workflows/update-aqua-checksum.yaml"
	pathActionSetupAqua  = ".github/actions/setup-hermetic/action.yaml"
	pathActionWinCache   = ".github/actions/windows-cache-image/action.yaml"
	pathActionCache      = ".github/actions/cache/action.yaml"
	pathWorkflowCI       = ".github/workflows/ci.yaml"
	pathWorkflowVerify   = ".github/workflows/limen-verify.yaml"
	pathWorkflowSecurity = ".github/workflows/security.yaml"
	pathWorkflowCaches   = ".github/workflows/caches.yaml"
	pathWorkflowRelease  = ".github/workflows/release.yaml"
	pathRenovate         = "renovate.json"
)

// matchesCanonicalMsg suffixes the OK message of every content-pinned rule.
const matchesCanonicalMsg = " matches the canonical baseline"

// CanonicalEditorconfig is the exact .editorconfig every repository must carry,
// byte for byte — the rule is content-pinned, so extra sections or edited
// values are not allowed (the canonical is comprehensive; see checkEditorconfig).
// It is this repo's own .editorconfig, embedded; editing that file updates the
// rule.
//
// Each file type uses the indentation its own tooling treats as canonical, so
// the config never fights the formatter: tabs for Go (gofmt) and Makefiles,
// four spaces for .justfiles (just --fmt) and Rust (rustfmt, 100-col), two
// spaces for the data formats (jq/prettier/yamllint) and the JS/TS, CSS, and
// HTML families (Prettier/Biome). The [*] fallback (two-space) applies to
// everything without a section of its own. Sections only ever match files that
// are present, so a repository carries the full baseline harmlessly even when
// it uses none of a given language.
var CanonicalEditorconfig = limen.CanonicalEditorconfig //nolint:gochecknoglobals // immutable alias of embedded canonical data.

// CanonicalGitattributes is the exact .gitattributes every repository must
// carry verbatim: `* -text` turns off git's line-ending conversion entirely,
// so the working tree is byte-identical on every platform (a Windows checkout
// with core.autocrlf=true otherwise rewrites text files to CRLF and every
// format checker fails). LF is enforced by the pinned .editorconfig and the
// format linters, not by git magic. Vendored diffs are exempt from git's
// whitespace check, which is not a line-ending rule. It is this repo's own
// .gitattributes, embedded — the rule is content-pinned, so extras are not
// allowed.
var CanonicalGitattributes = limen.CanonicalGitattributes //nolint:gochecknoglobals // immutable alias of embedded canonical data.

// CanonicalAgents is the exact AGENTS.md every repository must carry verbatim:
// the working agreement for a coding agent (book/agents.md), identical
// everywhere so the same rules load whichever repository an agent starts in.
// It is this repo's own AGENTS.md, embedded — content-pinned, so a project's
// own notes for the agent go in CLAUDE.md, below its import line.
var CanonicalAgents = limen.CanonicalAgents //nolint:gochecknoglobals // immutable alias of embedded canonical data.

// CanonicalShellcheckrc is the exact .limen/.shellcheckrc a repository must carry
// verbatim (when the repo ships shell). It is this repo's .limen/.shellcheckrc,
// embedded — the rule is content-pinned, so extras are not allowed.
var CanonicalShellcheckrc = limen.CanonicalShellcheckrc //nolint:gochecknoglobals // immutable alias of embedded canonical data.

// CanonicalYamlfmt is the exact .limen/.yamlfmt a repository must carry verbatim
// (when the repo ships YAML). It is this repo's .limen/.yamlfmt, embedded — the
// rule is content-pinned, so extras are not allowed.
var CanonicalYamlfmt = limen.CanonicalYamlfmt //nolint:gochecknoglobals // immutable alias of embedded canonical data.

// CanonicalLintGo is the exact .limen/lint-go.yaml a Go module must carry
// verbatim: the Go lint baseline limen-lint-go renders with the project's
// root .lint-go.yaml. Content-pinned, so extras are not allowed; a project's
// carve-outs go in the overlay.
var CanonicalLintGo = limen.CanonicalLintGo //nolint:gochecknoglobals // immutable alias of embedded canonical data.

// CanonicalLychee is the exact .limen/lychee.toml a repository must carry
// verbatim: the canonical lychee (link checker) configuration. It is this
// repo's .limen/lychee.toml, embedded — the rule is content-pinned, so extras
// are not allowed; a project's own exclusions go in a root .lint-links.toml, which
// is not checked.
var CanonicalLychee = limen.CanonicalLycheeToml //nolint:gochecknoglobals // immutable alias of embedded canonical data.

// CanonicalJustfileImport is the one line every repository's root .justfile
// must carry: the import that mounts the shared baseline. The rest of the
// root .justfile is the project's own.
const CanonicalJustfileImport = "import '.limen/just/main.just'"

// CanonicalAquaPolicy, CanonicalAquaRegistry and CanonicalAquaPackages are the
// canonical policy (.hermetic/policy.yaml), local registry
// (.limen/hermetic-registry.yaml) and tool set (.limen/hermetic.yaml) every repository
// must carry verbatim. Unlike aqua.yaml (the project's manifest, which imports
// the tool set) they are content-pinned. They are this repo's own files,
// embedded.
var (
	CanonicalAquaPolicy   = limen.CanonicalAquaPolicy   //nolint:gochecknoglobals // immutable alias of embedded canonical data.
	CanonicalAquaRegistry = limen.CanonicalAquaRegistry //nolint:gochecknoglobals // immutable alias of embedded canonical data.
	CanonicalAquaPackages = limen.CanonicalAquaPackages //nolint:gochecknoglobals // immutable alias of embedded canonical data.
)

// Status is the outcome of evaluating a single rule.
type Status string

// The two possible outcomes of a rule.
const (
	StatusOK   Status = "ok"
	StatusFail Status = "fail"
)

// Finding is the result of one rule against one repository.
type Finding struct {
	Rule    string `json:"rule"`
	Status  Status `json:"status"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

// OK reports whether the finding is a pass.
func (f Finding) OK() bool { return f.Status == StatusOK }

// Policy is the configurable part of the mandatory-files rule.
type Policy struct {
	// AllowedLicenses is the set of license IDs a repository's LICENSE may be.
	AllowedLicenses []license.ID
	// Repository is the repository's own "owner/name", resolved by the caller
	// from the origin remote: renovate.json extends the shared configuration
	// by that name. Empty means unknown, and the renovate rule then does not
	// enforce the reference.
	Repository string
	// ToolPins are the versions this limen's own tools modules require, the
	// floor of the Go-built tools: a repository's copy of one is never older
	// than the version this limen's recipes were tested with. The zero value,
	// a development build's, pins nothing and the floor is not judged.
	ToolPins ToolPins
}

// DefaultPolicy returns the policy described in book/mandatory-files.md: the
// allowed software licenses (MIT, Apache-2.0, GPL-2.0-only, AGPL-3.0-only, BSD-3-Clause
// and the Unlicense for inherited code, Closed-source) and content licenses
// (CC-BY-SA-4.0, CC-BY-ND-4.0). limen enforces membership in this set; which
// license to choose for a given repository is guidance in the book, not a
// machine-checkable rule. BSD-3-Clause and the Unlicense are acceptance-only:
// forks of such upstreams cannot relicense, so the check passes them, but
// bootstrap never offers them for new code (see license.CanGenerate).
func DefaultPolicy() Policy {
	return Policy{
		AllowedLicenses: []license.ID{
			license.MIT,
			license.Apache20,
			license.GPL20,
			license.AGPL30,
			license.BSD3,
			license.Unlicense,
			license.Closed,
			license.CCBYSA40,
			license.CCBYND40,
		},
	}
}

// Check evaluates every applicable rule against the repository rooted at root
// and returns the findings in a stable order. The mandatory rules always
// produce a finding; per-language rules (such as shellcheck) only produce one
// when their language is present in the tree.
func Check(root string, policy Policy) []Finding {
	findings := []Finding{
		checkGit(root),
		checkReadme(root),
		checkLicense(root, policy),
		checkEditorconfig(root),
		checkGitignore(root),
		checkTracked(root),
		checkGitattributes(root),
		checkAgents(root),
		checkJustfile(root),
		checkAqua(root),
		checkLychee(root),
		checkWorkflows(root, policy),
		checkRenovate(root, policy),
		checkSecrets(root),
		checkShellcheck(root),
	}

	findings = append(findings, checkGoTools(root, policy.ToolPins), checkBareTools(root))

	if f, ok := checkLintGo(root); ok {
		findings = append(findings, f)
	}

	if f, ok := checkYamlfmt(root); ok {
		findings = append(findings, f)
	}

	if f, ok := checkPins(root); ok {
		findings = append(findings, f)
	}

	if f, ok := checkRepository(root); ok {
		findings = append(findings, f)
	}

	return findings
}

// AllOK reports whether every finding passed.
func AllOK(findings []Finding) bool {
	for _, f := range findings {
		if !f.OK() {
			return false
		}
	}

	return true
}

func checkGit(root string) Finding {
	const rule = "git"
	// .git is a directory in a normal clone and a file ("gitdir: …") in a
	// worktree or submodule; either means the project root is a git repository.
	if _, err := os.Stat(filepath.Join(root, gitDirName)); err != nil {
		return fail(rule, "", "not a git repository (no .git in project root)")
	}

	return Finding{Rule: rule, Status: StatusOK, Path: ".git", Message: "git repository"}
}

func checkReadme(root string) Finding {
	const rule = "readme"

	name, ok := findFirstFold(root, readmeFileName, "README", "README.txt")
	if !ok {
		return fail(rule, "", "no README found (expected README.md)")
	}

	msg := "README present"
	if name != readmeFileName {
		msg = fmt.Sprintf("README present as %s (README.md is the canonical name)", name)
	}

	return Finding{Rule: rule, Status: StatusOK, Path: name, Message: msg}
}

// checkEditorconfig content-pins the .editorconfig: it must equal the canonical
// baseline exactly (no extra sections or edited values). The canonical is
// comprehensive — it already covers every language we work in — so an exact match
// keeps editor behavior identical across every repo.
func checkEditorconfig(root string) Finding {
	const (
		rule = "editorconfig"
		name = ".editorconfig"
	)

	data, err := readRepoFile(root, name)
	if err != nil {
		return fail(rule, "", "no .editorconfig found")
	}

	if string(data) != CanonicalEditorconfig {
		return fail(rule, name, name+" does not match the canonical baseline (it is content-pinned; do not modify it)")
	}

	return Finding{Rule: rule, Status: StatusOK, Path: name, Message: ".editorconfig matches the canonical baseline"}
}

// checkPinned returns a failing Finding when the file at relPath (under root) is
// missing or differs from canonical byte for byte, or nil when it matches. It is
// the shared helper for content-pinned files that are not their own rule.
func checkPinned(root, rule, relPath, canonical string) *Finding {
	data, err := readRepoFile(root, relPath)
	if err != nil {
		f := fail(rule, "", relPath+" is missing")

		return &f
	}

	if string(data) != canonical {
		f := fail(rule, relPath, relPath+" does not match the canonical baseline (content-pinned; do not modify it)")

		return &f
	}

	return nil
}

// checkGitignore requires a .gitignore carrying the required patterns
// (gitignoreRequired). The rest of its contents are the repository's own:
// the canonical file is only a seed (see remediateGitignore).
func checkGitignore(root string) Finding {
	const (
		rule = "gitignore"
		name = ".gitignore"
	)

	data, err := readRepoFile(root, name)
	if err != nil {
		return fail(rule, "", "no .gitignore found")
	}

	if missing := missingGitignorePatterns(string(data)); len(missing) > 0 {
		return fail(rule, name, ".gitignore lacks required pattern(s): "+strings.Join(missing, ", ")+
			" (limen fix appends them; see book/mandatory-files.md)")
	}

	return Finding{Rule: rule, Status: StatusOK, Path: name, Message: ".gitignore carries the required patterns"}
}

// gitignoreRequired are the patterns every .gitignore carries: what the
// recipes and the working sessions write inside a checkout, which must never be
// committed. The rest of the canonical file is a seed, the project's to keep
// or drop.
//
//nolint:gochecknoglobals // immutable table.
var gitignoreRequired = []string{"/.build", "/_scratch", ".claude", ".idea"}

// missingGitignorePatterns lists the required patterns the file does not
// carry. Spellings are compared normalized (normalizeIgnorePattern), so
// `.idea`, `.idea/`, `/.idea` and `**/.idea` all count.
func missingGitignorePatterns(content string) []string {
	// Git applies the last line that matches: a later `!pattern` un-ignores
	// what an earlier line ignored, and a pattern after it ignores it again.
	ignored := map[string]bool{}

	for line := range strings.SplitSeq(content, "\n") {
		if pattern, negated := normalizeIgnorePattern(line); pattern != "" {
			ignored[pattern] = !negated
		}
	}

	var missing []string

	for _, required := range gitignoreRequired {
		if pattern, _ := normalizeIgnorePattern(required); !ignored[pattern] {
			missing = append(missing, required)
		}
	}

	return missing
}

// normalizeIgnorePattern drops what does not change whether the checkout-root
// path is ignored: surrounding space, a leading `/` or `**/`, a trailing `/`,
// and reports a leading `!` as a negation. A comment normalizes to "".
func normalizeIgnorePattern(line string) (pattern string, negated bool) {
	pattern = strings.TrimSpace(line)
	if strings.HasPrefix(pattern, "#") {
		return "", false
	}

	pattern, negated = strings.CutPrefix(pattern, "!")
	pattern = strings.TrimPrefix(pattern, "**/")
	pattern = strings.TrimPrefix(pattern, "/")

	return strings.TrimSuffix(pattern, "/"), negated
}

// strayJustModules lists the *.just files directly under .limen/just/ that
// are not canonical modules, in directory order: a module an earlier limen
// shipped and has since renamed or dropped (v0.0.1's _lib.just, lib.just
// since), which the fixer seeds under its new name and the old copy outlives.
// The directory is limen's alone, so a file there is never the project's.
func strayJustModules(root string) []string {
	entries, err := os.ReadDir(filepath.Join(root, ".limen", "just"))
	if err != nil {
		return nil
	}

	canonical := map[string]bool{}
	for _, mod := range limen.JustModules() {
		canonical[mod.Path] = true
	}

	var stray []string

	for _, entry := range entries {
		path := ".limen/just/" + entry.Name()
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".just") && !canonical[path] {
			stray = append(stray, path)
		}
	}

	return stray
}

// strayJustModulesMessage names them, and who removes them.
func strayJustModulesMessage(stray []string) string {
	return strings.Join(stray, ", ") + ": not a canonical module (left by an earlier limen; limen fix removes it)"
}

// checkJustfile verifies the task runner in its two regimes: the root
// .justfile is the PROJECT's own — a shim that must carry the canonical
// import line (mounting the shared baseline) and is otherwise never judged —
// while every *.just file under .limen/just/ is a shared module that must
// match the embedded canonical exactly.
func checkJustfile(root string) Finding {
	const rule = "justfile"

	name := justfileName

	data, err := readRepoFile(root, name)
	if err != nil {
		return fail(rule, "", "no "+name+" found")
	}

	if !containsLine(string(data), CanonicalJustfileImport) {
		return fail(
			rule,
			name,
			name+" must carry the shared-baseline import ("+CanonicalJustfileImport+") — the rest of the file is the project's own (limen fix adds it)",
		)
	}

	if !definesSecurityRecipe(string(data)) {
		return fail(
			rule,
			name,
			name+" defines no `security` recipe, and the security workflow runs `just security` (limen fix appends `"+
				securityRecipeLine+"`)",
		)
	}

	for _, mod := range limen.JustModules() {
		mdata, err := readRepoFile(root, mod.Path)
		if err != nil {
			return fail(rule, mod.Path, "no "+mod.Path+" found (a shared just module)")
		}

		if string(mdata) != mod.Content {
			return fail(rule, mod.Path, mod.Path+" does not match the canonical baseline")
		}
	}

	if stray := strayJustModules(root); len(stray) > 0 {
		return fail(rule, stray[0], strayJustModulesMessage(stray))
	}

	return Finding{
		Rule:    rule,
		Status:  StatusOK,
		Path:    name,
		Message: ".justfile carries the shared-baseline import; the shared just modules match the canonical baseline",
	}
}

// securityRecipeLine is the root .justfile's `security` recipe as the seed
// writes it: the shared scans, which a project extends with its own.
const securityRecipeLine = "security: do::security::default"

// securityRecipe matches a root .justfile line defining a `security` recipe,
// with or without parameters or dependencies, and not a `security :=`
// assignment.
var securityRecipe = regexp.MustCompile(`^security(\s[^:=]*)?:([^=]|$)`)

// definesSecurityRecipe reports whether a root .justfile defines `security`.
func definesSecurityRecipe(justfile string) bool {
	for raw := range strings.SplitSeq(justfile, "\n") {
		if securityRecipe.MatchString(strings.TrimSuffix(raw, carriageReturn)) {
			return true
		}
	}

	return false
}

// containsLine reports whether any line of text, trimmed, equals want.
func containsLine(text, want string) bool {
	for raw := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(strings.TrimSuffix(raw, carriageReturn)) == want {
			return true
		}
	}

	return false
}

// checkAqua verifies that a repository pins its build/CI tooling through aqua
// the way book/tooling.md prescribes. aqua.yaml is subset-pinned: its checksum
// section must equal the canonical baseline exactly, its registries section
// likewise except the standard registry ref (project-owned — Renovate bumps it
// per repo — but always an exact pin), and its packages must include at least
// every canonical package by name; versions and extra per-project packages are
// the project's. The generated aqua-checksums.json must be committed alongside,
// and the aqua policy and local registry are content-pinned exactly.
func checkAqua(root string) Finding {
	const rule = "aqua"

	name := aquaManifestFile

	data, err := readRepoFile(root, name)
	if err != nil {
		return fail(rule, "", "no "+name+" found (project tooling must be pinned in it, resolved by hermetic)")
	}

	manifest, parsed := parseAquaManifest(string(data))
	if !parsed {
		return fail(
			rule,
			name,
			name+" could not be parsed (checksum/registries/packages must be block-style top-level sections; see book/tooling.md)",
		)
	}

	if f := checkAquaManifest(name, manifest); f != nil {
		return *f
	}

	if !exists(filepath.Join(root, filepath.FromSlash(aquaChecksumsFile))) {
		return fail(rule, name, aquaChecksumsFile+" is missing (run `hermetic update-checksum` and commit it)")
	}

	if f := checkPinned(root, rule, aquaPolicyFile, CanonicalAquaPolicy); f != nil {
		return *f
	}

	if f := checkPinned(root, rule, aquaRegistryFile, CanonicalAquaRegistry); f != nil {
		return *f
	}

	if f := checkPinned(root, rule, aquaPackagesFile, CanonicalAquaPackages); f != nil {
		return *f
	}

	return Finding{
		Rule:    rule,
		Status:  StatusOK,
		Path:    name,
		Message: name + " carries the canonical baseline with checksum enforcement; policy, registry, and checksums committed",
	}
}

// readAquaManifest reads the project's manifest, .hermetic/hermetic.yaml.
func readAquaManifest(root string) ([]byte, error) {
	return readRepoFile(root, aquaManifestFile)
}

// readAquaPins reads every pin the repository's aqua setup declares: its
// manifest and the canonical tool set the manifest imports. A rule looking
// for a package (golang/go, the verifiers) must search both — the canonical
// ones are in the import.
func readAquaPins(root string) []byte {
	manifest, _ := readAquaManifest(root)
	imported, _ := readRepoFile(root, aquaPackagesFile)

	return append(append(manifest, '\n'), imported...)
}

// checkGitattributes content-pins .gitattributes (see CanonicalGitattributes:
// `* -text`, no line-ending magic anywhere). It is unconditional: the failure
// it prevents is a platform property, not a language one — any repository
// checked out on Windows with core.autocrlf=true drifts to CRLF and fails
// its format checkers.
func checkGitattributes(root string) Finding {
	const (
		rule = "gitattributes"
		name = ".gitattributes"
	)
	if f := checkPinned(root, rule, name, CanonicalGitattributes); f != nil {
		return *f
	}

	return Finding{Rule: rule, Status: StatusOK, Path: name, Message: name + matchesCanonicalMsg}
}

// checkAgents verifies the agent surface in its two regimes: AGENTS.md is
// content-pinned (the working agreement is the same in every repository —
// see CanonicalAgents), and CLAUDE.md need only exist (seeded as the one-line
// import Claude Code needs to read AGENTS.md at all; the content is the
// project's own after that: repo-specific notes for the agent go below the
// import). Unconditional: every repository is somewhere an agent may work.
func checkAgents(root string) Finding {
	const (
		rule       = "agents"
		agentsName = "AGENTS.md"
		claudeName = "CLAUDE.md"
	)

	if f := checkPinned(root, rule, agentsName, CanonicalAgents); f != nil {
		return *f
	}

	if _, err := readRepoFile(root, claudeName); err != nil {
		return fail(
			rule,
			"",
			claudeName+" is missing (the import that makes Claude Code read AGENTS.md; limen fix seeds it)",
		)
	}

	return Finding{
		Rule:    rule,
		Status:  StatusOK,
		Path:    agentsName,
		Message: agentsName + matchesCanonicalMsg + "; " + claudeName + " present",
	}
}

// checkLychee content-pins .limen/lychee.toml: the shared link-checker
// configuration is identical everywhere; a project's own exclusions live in
// its root .lint-links.toml, which is never judged.
func checkLychee(root string) Finding {
	const (
		rule = "lychee"
		name = ".limen/lychee.toml"
	)
	if f := checkPinned(root, rule, name, CanonicalLychee); f != nil {
		return *f
	}

	return Finding{Rule: rule, Status: StatusOK, Path: name, Message: name + matchesCanonicalMsg}
}

// checkWorkflows verifies the .github surface in its two regimes: the
// checksum-update workflow, the composite actions, the shared CI lanes, the
// security and caches workflows and the release-notes configuration are
// content-pinned (limen machinery — the write-capable workflow's hardening
// must never drift), while the CI workflow and the renovate config need only
// exist (limen fix seeds the canonical ones; their content is the project's
// own after that). The release workflow is required exactly when the
// repository carries a goreleaser config — releasing is opt-in.
func checkWorkflows(root string, policy Policy) Finding {
	const rule = "workflows"

	for _, pinned := range []struct{ path, content string }{
		{pathActionSetupAqua, limen.CanonicalActionSetupAqua},
		{pathActionWinCache, limen.CanonicalActionWindowsCacheImage},
		{pathActionCache, limen.CanonicalActionCache},
		{pathReleaseNotes, limen.CanonicalReleaseNotes},
	} {
		if f := checkPinned(root, rule, pinned.path, pinned.content); f != nil {
			return *f
		}
	}

	if f := checkCallers(root, rule, policy.Repository); f != nil {
		return *f
	}

	for _, seeded := range []string{pathWorkflowCI, pathRenovate} {
		if !exists(filepath.Join(root, filepath.FromSlash(seeded))) {
			return fail(
				rule,
				"",
				"no "+seeded+" (limen fix seeds the canonical one; the content is the project's afterwards)",
			)
		}
	}

	if ciCallsLocalVerify(root, policy.Repository) {
		return fail(
			rule,
			pathWorkflowCI,
			pathWorkflowCI+" calls "+localUses(reusableVerify)+", which only "+limenRepository+
				" carries: the shared lanes are "+limenRepository+"/"+reusablePath(reusableVerify)+"@<commit> (limen fix rewrites the line)",
		)
	}

	if f := checkReleaseGo(root, rule); f != nil {
		return *f
	}

	if f := checkReleasedCommands(root, rule); f != nil {
		return *f
	}

	if exists(filepath.Join(root, releaseGoFile)) &&
		!exists(filepath.Join(root, filepath.FromSlash(pathWorkflowRelease))) {
		return fail(
			rule,
			"",
			releaseGoFile+" is present but "+pathWorkflowRelease+" is missing (limen fix seeds it)",
		)
	}

	return Finding{
		Rule:    rule,
		Status:  StatusOK,
		Path:    pathWorkflowCI,
		Message: "workflows present; the canonical pieces match the baseline",
	}
}

// releaseGoFile is the project's goreleaser configuration, named for its
// lane like .lint-go.yaml; the release recipes pass it with --config. Away
// from goreleaser's default name, an editor finds the schema only through the
// header on its first line.
const (
	releaseGoFile   = ".release-go.yaml"
	releaseGoHeader = "# yaml-language-server: $schema=https://goreleaser.com/static/schema.json"
)

// checkReleaseGo fails a .release-go.yaml without its schema header or one of
// the canonical `changelog:`, `sboms:` and `signs:` sections; nil when none
// applies (releasing is opt-in).
func checkReleaseGo(root, rule string) *Finding {
	data, err := readRepoFile(root, releaseGoFile)
	if err != nil {
		return nil
	}

	if first, _, _ := strings.Cut(string(data), "\n"); strings.TrimSuffix(first, carriageReturn) != releaseGoHeader {
		f := fail(rule, releaseGoFile, releaseGoFile+" must open with `"+releaseGoHeader+
			"`: without goreleaser's own filename, the editor finds the schema only through it (limen fix adds it)")

		return &f
	}

	if why, drifted := changelogDrift(string(data)); drifted {
		f := fail(rule, releaseGoFile, releaseGoFile+" "+why+": a release's notes are GitHub's, from the titles "+
			"of the pull requests it merged (limen fix sets it)")

		return &f
	}

	if why, drifted := sbomsDrift(string(data)); drifted {
		f := fail(rule, releaseGoFile, releaseGoFile+" "+why+": every release carries an SBOM per archive, "+
			"by the toolset's syft, listed in checksums.txt and attested with the archives (limen fix sets it)")

		return &f
	}

	if why, drifted := signsDrift(string(data)); drifted {
		f := fail(rule, releaseGoFile, releaseGoFile+" "+why+": checksums.txt is signed keyless by "+
			"`just do release-sign`, with no key and nothing else in its place (limen fix sets it)")

		return &f
	}

	return nil
}

// checkShellcheck requires .limen/.shellcheckrc in every repository, matching
// the canonical baseline exactly, so the linter's configuration is identical
// everywhere.
//
// Deliberately unconditional, unlike the YAML twin below. Gating it on "does
// this repo currently contain shell" made the file appear the day someone
// added a first script — by which point `lint shell` had already been warning
// `unable to read --rcfile .limen/.shellcheckrc`, which reads like a broken
// setup rather than a rule that does not apply yet. Projects grow shell; a
// baseline config that is simply always there is one less thing to explain,
// and an unused config file costs nothing.
func checkShellcheck(root string) Finding {
	const (
		rule = "shellcheck"
		name = ".limen/.shellcheckrc"
	)

	data, err := readRepoFile(root, name)
	if err != nil {
		return fail(rule, "", name+" is missing")
	}

	if string(data) != CanonicalShellcheckrc {
		return fail(
			rule,
			name,
			name+" does not match the canonical baseline (it is content-pinned; do not modify it)",
		)
	}

	return Finding{
		Rule:    rule,
		Status:  StatusOK,
		Path:    name,
		Message: name + matchesCanonicalMsg,
	}
}

// skippedDirs is every directory name the per-language source walkers prune:
// .git, vendored dependencies, and the generated/build output the canonical
// .gitignore excludes — a generated file must not be what triggers a
// per-language rule. Name-based (any depth): a superset of the gitignore's
// root-anchored entries, deliberately.
func skippedDirs() map[string]bool {
	return map[string]bool{
		gitDirName:     true,
		"node_modules": true,
		"vendor":       true,
		".build":       true,
		"tmp":          true,
		"target":       true,
		".svelte-kit":  true,
		".vite":        true,
		"_scratch":     true,
		".idea":        true,
		".vscode":      true,
	}
}

// checkYamlfmt is a per-language rule: a project that contains YAML must carry a
// .limen/.yamlfmt that matches the canonical baseline exactly, so YAML formatting
// is identical everywhere. It returns ok=false when the project contains no YAML,
// so the caller omits the finding entirely rather than reporting a rule that does
// not apply.
func checkYamlfmt(root string) (Finding, bool) {
	const (
		rule = "yamlfmt"
		name = ".limen/.yamlfmt"
	)

	yaml, found := findYAMLSource(root)
	if !found {
		return Finding{}, false
	}

	data, err := readRepoFile(root, name)
	if err != nil {
		return fail(rule, "", "YAML files present (e.g. "+yaml+") but no "+name), true
	}

	if string(data) != CanonicalYamlfmt {
		return fail(
			rule,
			name,
			name+" does not match the canonical baseline (it is content-pinned; do not modify it)",
		), true
	}

	return Finding{
		Rule:    rule,
		Status:  StatusOK,
		Path:    name,
		Message: "YAML files present and " + name + matchesCanonicalMsg,
	}, true
}

// findYAMLSource walks the tree below root and returns the path (relative to
// root) of the first YAML file it finds, skipping .git, vendored, and
// generated directories (skippedDirs). A YAML file is any *.yaml or *.yml.
func findYAMLSource(root string) (string, bool) {
	skip := skippedDirs()

	var found string

	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // unreadable entries are simply skipped
		}

		if entry.IsDir() {
			if path != root && skip[entry.Name()] {
				return filepath.SkipDir
			}

			return nil
		}

		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".yaml", ".yml":
			if rel, e := filepath.Rel(root, path); e == nil {
				found = rel
			} else {
				found = entry.Name()
			}

			return filepath.SkipAll
		}

		return nil
	})

	return found, found != ""
}

func checkLicense(root string, policy Policy) Finding {
	const rule = "license"

	name, ok := findFirstFold(root, licenseFileName, "LICENSE.md", "LICENSE.txt", "COPYING")
	if !ok {
		return fail(rule, "", "no LICENSE found")
	}

	data, err := readRepoFile(root, name)
	if err != nil {
		return fail(rule, name, fmt.Sprintf("could not read LICENSE: %v", err))
	}

	licenseID := license.Identify(string(data))
	if licenseID == license.Unknown {
		return fail(rule, name, "LICENSE is not a recognized license (allowed: "+joinIDs(policy.AllowedLicenses)+")")
	}

	if !allowed(licenseID, policy.AllowedLicenses) {
		return fail(
			rule,
			name,
			fmt.Sprintf("license %s is not allowed (allowed: %s)", licenseID, joinIDs(policy.AllowedLicenses)),
		)
	}

	return Finding{Rule: rule, Status: StatusOK, Path: name, Message: "license " + string(licenseID)}
}

func allowed(id license.ID, set []license.ID) bool {
	return slices.Contains(set, id)
}

func joinIDs(ids []license.ID) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = string(id)
	}

	return strings.Join(names, ", ")
}

// readRepoFile reads a file under the repository being checked or fixed. The
// path is always root plus a rule-known relative name; examining files inside
// a caller-designated repository is this tool's entire purpose, so the taint
// gosec's G304 sees is the contract, not a flaw. The raw os error already
// carries the failing path, so it travels unwrapped.
func readRepoFile(root, relPath string) ([]byte, error) {
	// #nosec G304 -- See doc comment.
	return os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath))) //nolint:wrapcheck // See doc comment.
}

// findFirst returns the first of names that exists directly under root.
func findFirst(root string, names ...string) (string, bool) {
	for _, name := range names {
		if exists(filepath.Join(root, name)) {
			return name, true
		}
	}

	return "", false
}

// findFirstFold is findFirst matched case-insensitively, returning the name as
// it is on disk. Only for files whose readers do not care about case (a
// README, a LICENSE) — never for one a tool looks up by exact name (aqua.yaml,
// .release-go.yaml), where a folded match would pass a file the tool ignores.
// The on-disk name comes from the directory listing, not from a Stat of the
// wanted name: on a case-insensitive filesystem that Stat succeeds for
// readme.md too and would report README.md. The exact spelling wins when a
// case-sensitive filesystem holds both.
func findFirstFold(root string, names ...string) (string, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", false
	}

	for _, name := range names {
		if found := foldMatch(root, entries, name); found != "" {
			return found, true
		}
	}

	return "", false
}

// foldMatch is the entry that is a file and spells name, the exact spelling
// preferred over a case-insensitive one; "" when none does.
func foldMatch(root string, entries []fs.DirEntry, name string) string {
	found := ""

	for _, entry := range entries {
		if !strings.EqualFold(entry.Name(), name) || !exists(filepath.Join(root, entry.Name())) {
			continue
		}

		if entry.Name() == name {
			return name
		}

		if found == "" {
			found = entry.Name()
		}
	}

	return found
}

func exists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}

	return !info.IsDir()
}

func fail(rule, path, msg string) Finding {
	return Finding{Rule: rule, Status: StatusFail, Path: path, Message: msg}
}
