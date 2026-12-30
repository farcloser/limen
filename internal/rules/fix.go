package rules

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen"
	"github.com/farcloser/limen/internal/license"
)

// Action is what a rule's remediation did (or could not do).
type Action string

const (
	// ActionNone means the rule already passed; nothing was written.
	ActionNone Action = "none"
	// ActionCreated means a missing file was written from the embedded canonical.
	ActionCreated Action = "created"
	// ActionOverwrote means a content-pinned-exact file had drifted and was
	// replaced with the canonical (safe: the whole file is defined by limen).
	ActionOverwrote Action = "overwrote"
	// ActionMerged means missing baseline bits were added to a subset-pinned file
	// while the repository's own additions were preserved.
	ActionMerged Action = "merged"
	// ActionAdvisory means the rule fails but cannot be auto-fixed safely; a human
	// must act. The message says what to do.
	ActionAdvisory Action = "advisory"
	// ActionDeleted is a file the baseline retired, removed.
	ActionDeleted Action = "deleted"
	// ActionFailed means remediation was attempted but errored (e.g. a write or
	// `git init` failed). The message carries the error.
	ActionFailed Action = "failed"
)

// resolved reports whether the action left the rule compliant. Advisory and
// failed do not; the rest do.
func (a Action) resolved() bool {
	return a == ActionNone || a == ActionCreated || a == ActionOverwrote || a == ActionMerged || a == ActionDeleted
}

// Outcome is the result of remediating one rule (or, for the .justfile rule, one
// file of a multi-file rule).
type Outcome struct {
	Rule    string `json:"rule"`
	Action  Action `json:"action"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

// FixOptions parameterizes remediation. Policy is the same policy Check uses.
// License, Holder, and Year are consulted only when a LICENSE must be created —
// i.e. by bootstrap; fix leaves License empty and so never writes a LICENSE.
// Declaration is bootstrap's as well.
type FixOptions struct {
	License license.ID // empty for fix; bootstrap's chosen license
	Holder  string     // copyright holder for a generated LICENSE
	Policy  Policy
	Year    int // copyright year for a generated LICENSE
	// SelfVersion is the exact release version (vX.Y.Z[-pre]) of the running
	// limen, or empty for dev builds. A manifest fix seeds pins limen at it:
	// a repository is coherent only when the limen that wrote its canonical
	// files is the limen it pins.
	SelfVersion string
	// SelfRevision is the commit of the running limen's release, from its
	// build information, or empty for dev builds: the reference a seeded
	// workflow caller carries to the reusable workflows of that release.
	SelfRevision string
	// RenovateBranch is set when fix runs on a branch Renovate owns (the
	// relock workflow), where the run's token may not write a workflow file:
	// a drifted caller is left as it is and check names what it needs.
	RenovateBranch bool
	// ToolPins are the versions limen's own tools modules require (see
	// ToolPins); a missing tool directive is seeded at them. Zero for a
	// development build, which then refuses to seed one.
	ToolPins ToolPins
	// Declaration is what bootstrap was told the repository is, written as
	// its .repository.yaml. Zero for fix, which never writes one.
	Declaration Declaration
}

// Fix remediates the repository rooted at root and returns one outcome per rule
// (the .justfile rule may contribute several). It is the single engine behind
// both `limen fix` (an existing repo) and `limen bootstrap` (an empty one): the
// only difference is that bootstrap sets up the directory and passes a License,
// so on an empty tree every rule takes its "create" path. The rule order matches
// Check.
func Fix(ctx context.Context, root string, opts FixOptions) []Outcome {
	var outcomes []Outcome

	add := func(entries ...Outcome) { outcomes = append(outcomes, entries...) }

	add(remediateGit(ctx, root))
	add(remediateReadme(root, opts.Policy.Repository))
	add(remediateLicense(root, opts))
	add(remediateEditorconfig(root))
	add(remediateGitignore(root))
	add(remediateTracked(ctx, root))
	add(remediateGitattributes(root))
	add(remediateAgents(root)...)
	add(remediateJustfile(root)...)
	add(remediateTools(ctx, root, opts.SelfVersion)...)
	add(remediateGoTools(ctx, root, opts.ToolPins))
	add(remediateBareTools(root))
	add(remediateLintGo(root)...)
	add(remediateWorkflows(root, opts)...)
	add(remediateRenovate(root, opts)...)
	add(remediateSecrets(root))

	add(remediateShellcheck(root))
	add(remediateRepository(root, opts.Declaration))

	if o, ok := remediateYamlfmt(root); ok {
		add(o)
	}

	return outcomes
}

// AllResolved reports whether every outcome left its rule compliant (no advisory
// or failure remains).
func AllResolved(outcomes []Outcome) bool {
	for _, o := range outcomes {
		if !o.Action.resolved() {
			return false
		}
	}

	return true
}

func remediateGit(ctx context.Context, root string) Outcome {
	const rule = "git"
	if _, err := os.Stat(filepath.Join(root, gitDirName)); err == nil {
		return Outcome{Rule: rule, Action: ActionNone, Path: gitDirName, Message: "already a git repository"}
	}

	// The rules API carries no context; Background is the honest choice.
	cmd := exec.CommandContext(ctx, "git", "init")

	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return Outcome{
			Rule:    rule,
			Action:  ActionFailed,
			Message: fmt.Sprintf("git init failed: %v: %s", err, strings.TrimSpace(string(out))),
		}
	}

	return Outcome{Rule: rule, Action: ActionCreated, Path: gitDirName, Message: "git init"}
}

// remediateReadme scaffolds a README titled with the repository's name when
// it is known ("owner/name"), and with the directory's otherwise: a worktree's
// directory is named after its branch, not after the project.
func remediateReadme(root, repository string) Outcome {
	const rule = "readme"
	if checkReadme(root).OK() {
		return Outcome{Rule: rule, Action: ActionNone, Message: "README present"}
	}

	name := filepath.Base(root)
	if abs, err := filepath.Abs(root); err == nil {
		name = filepath.Base(abs)
	}

	if _, project, known := strings.Cut(repository, "/"); known && project != "" {
		name = project
	}

	body := fmt.Sprintf("# %s\n\nTODO: describe this project.\n", name)
	if err := writeFile(root, readmeFileName, body); err != nil {
		return failed(rule, readmeFileName, err)
	}

	return Outcome{Rule: rule, Action: ActionCreated, Path: readmeFileName, Message: "scaffolded README.md"}
}

func remediateLicense(root string, opts FixOptions) Outcome {
	const rule = "license"

	finding := checkLicense(root, opts.Policy)
	if finding.OK() {
		return Outcome{Rule: rule, Action: ActionNone, Path: finding.Path, Message: finding.Message}
	}
	// Present but not allowed/recognized: we cannot relicense on someone's behalf.
	if finding.Path != "" {
		return Outcome{
			Rule:    rule,
			Action:  ActionAdvisory,
			Path:    finding.Path,
			Message: finding.Message + " (replace it with an allowed license)",
		}
	}
	// Missing. fix (no License chosen) never invents a LICENSE; bootstrap writes
	// the chosen one when limen can generate it.
	if opts.License == "" {
		return Outcome{
			Rule:    rule,
			Action:  ActionAdvisory,
			Message: "no LICENSE — add one of the allowed licenses (see book/mandatory-files.md)",
		}
	}

	text, ok := license.Notice(opts.License, opts.Year, opts.Holder)
	if !ok {
		return Outcome{
			Rule:   rule,
			Action: ActionAdvisory,
			Message: fmt.Sprintf(
				"cannot generate a %s LICENSE — add its text manually (see book/mandatory-files.md)",
				opts.License,
			),
		}
	}

	if err := writeFile(root, licenseFileName, text); err != nil {
		return failed(rule, licenseFileName, err)
	}

	return Outcome{
		Rule:    rule,
		Action:  ActionCreated,
		Path:    licenseFileName,
		Message: "wrote " + string(opts.License) + " LICENSE",
	}
}

// remediateEditorconfig content-pins the .editorconfig exactly: created if
// missing, overwritten if it drifted. The canonical is comprehensive, so a repo
// never needs its own additions.
func remediateEditorconfig(root string) Outcome {
	return pinExact(root, "editorconfig", ".editorconfig", CanonicalEditorconfig)
}

// remediateGitignore seeds the canonical .gitignore when a repository has
// none, and appends to an existing one the required patterns it lacks (see
// gitignoreRequired); the rest of an existing file is the project's own.
func remediateGitignore(root string) Outcome {
	const (
		rule = "gitignore"
		name = ".gitignore"
	)

	if data, err := readRepoFile(root, name); err == nil {
		missing := missingGitignorePatterns(string(data))
		if len(missing) == 0 {
			return Outcome{
				Rule:    rule,
				Action:  ActionNone,
				Path:    name,
				Message: ".gitignore carries the required patterns",
			}
		}

		// Appended, never rewritten: everything else in the file is the
		// project's own, comments and order included.
		content := string(data)
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}

		content += "\n# Required by limen (book/mandatory-files.md, \".gitignore\").\n" +
			strings.Join(missing, "\n") + "\n"

		if err := writeFile(root, name, content); err != nil {
			return failed(rule, name, err)
		}

		return Outcome{
			Rule: rule, Action: ActionMerged, Path: name,
			Message: "appended required pattern(s): " + strings.Join(missing, ", "),
		}
	}

	if err := writeFile(root, name, limen.CanonicalGitignore); err != nil {
		return failed(rule, name, err)
	}

	return Outcome{Rule: rule, Action: ActionCreated, Path: name, Message: "wrote canonical .gitignore"}
}

// justfileSeed is the root .justfile a fresh repository starts from: the
// canonical import plus guidance — the file is the project's own from then
// on. The seed must end in a newline (just --fmt rejects a file without one —
// `just do lint just` runs that check on every just file, this one included)
// and its examples must parse when uncommented: a dependency names a recipe
// (do::lint::default), never a bare module path.
const justfileSeed = "# This file is the project's own.\n" +
	"# Add recipes leveraging provided `do` ready-made recipes, or create your own.\n" +
	"# The import must be kept: it mounts every shared limen task under `just do ...`.\n" +
	CanonicalJustfileImport + "\n" +
	"\n" +
	"# The FIRST recipe defined here becomes `just`'s default.\n" +
	"lint: do::lint::default\n" +
	"fix: do::fix::default\n" +
	"test:\n" +
	securityRecipeLine + "\n"

// remediateJustfile handles the task runner's two regimes: the root .justfile
// is the project's own — seeded when missing, and when present only ever
// MERGED (the canonical import line is appended if absent; nothing is
// overwritten) — while every shared just module is content-pinned exactly.
// It returns one outcome per file so `fix` reports each precisely.
func remediateJustfile(root string) []Outcome {
	const rule = "justfile"

	var out []Outcome

	out = append(out, remediateRootJustfile(root, rule))
	for _, mod := range limen.JustModules() {
		out = append(out, pinExact(root, rule, mod.Path, mod.Content))
	}

	// A stray module is removed, not left for a manual sweep: .limen/just/ is
	// limen's alone, so the file is one an earlier limen wrote.
	for _, stray := range strayJustModules(root) {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(stray))); err != nil {
			out = append(out, failed(rule, stray, err))

			continue
		}

		out = append(out, Outcome{
			Rule: rule, Action: ActionMerged, Path: stray,
			Message: "removed " + stray + ", not a canonical module (left by an earlier limen)",
		})
	}

	return out
}

// remediateRootJustfile seeds a missing root .justfile, appends to one that
// lacks them the canonical import and the `security` recipe the security
// workflow runs, and otherwise leaves the file alone — it is the project's own.
func remediateRootJustfile(root, rule string) Outcome {
	name := justfileName

	var done []string

	if !exists(filepath.Join(root, name)) {
		if err := writeFile(root, name, justfileSeed); err != nil {
			return failed(rule, name, err)
		}

		return Outcome{
			Rule:    rule,
			Action:  ActionCreated,
			Path:    name,
			Message: "seeded the root " + name + " (the content is the project's own from here)",
		}
	}

	data, err := readRepoFile(root, name)
	if err != nil {
		return failed(rule, name, err)
	}

	content := string(data)

	if !containsLine(content, CanonicalJustfileImport) {
		content = ensureTrailingNewline(content) +
			"\n# --- added by limen fix: the shared-baseline import ---\n" + CanonicalJustfileImport + "\n"
		done = append(done, "appended the shared-baseline import ("+CanonicalJustfileImport+")")
	}

	// Unconditional, never read off security.yaml: fix may pin that file
	// after this, over a former copy that ran another command.
	if !definesSecurityRecipe(content) {
		content = ensureTrailingNewline(content) +
			"\n# --- added by limen fix: the recipe the security workflow runs ---\n" + securityRecipeLine + "\n"
		done = append(done, "appended the recipe the security workflow runs ("+securityRecipeLine+")")
	}

	if len(done) == 0 {
		return Outcome{
			Rule:    rule,
			Action:  ActionNone,
			Path:    name,
			Message: name + " carries the shared-baseline import (the rest is the project's own)",
		}
	}

	if err := writeFile(root, name, content); err != nil {
		return failed(rule, name, err)
	}

	return Outcome{
		Rule:    rule,
		Action:  ActionMerged,
		Path:    name,
		Message: strings.Join(done, "; "),
	}
}

// seedIfMissing writes the canonical content when the file is absent and never
// touches an existing one: the file is the project's own after the seed.
func seedIfMissing(root, rule, relPath, content, createdMessage string) Outcome {
	if exists(filepath.Join(root, filepath.FromSlash(relPath))) {
		return Outcome{
			Rule:    rule,
			Action:  ActionNone,
			Path:    relPath,
			Message: relPath + " present (left untouched)",
		}
	}

	if e := writeFile(root, relPath, content); e != nil {
		return failed(rule, relPath, e)
	}

	return Outcome{
		Rule:    rule,
		Action:  ActionCreated,
		Path:    relPath,
		Message: createdMessage,
	}
}

// remediateCI seeds ci.yaml when it is missing. One that is there is the
// project's own: its call of the shared lanes is moved when it is by their
// local path (moveVerifyCall) and the file is otherwise left, with a note
// when it does not call them yet. That note is never an advisory: the relock
// workflow runs fix on every Renovate branch, and an unresolved outcome would
// fail every bump until a hand edit. What fix would write is one on such a
// branch, where it may not be written (leftForHand).
func remediateCI(root, rule string, opts FixOptions) Outcome {
	repository := opts.Policy.Repository

	if !callsLocally(repository) && opts.SelfRevision == "" &&
		!exists(filepath.Join(root, filepath.FromSlash(pathWorkflowCI))) {
		return Outcome{
			Rule:    rule,
			Action:  ActionAdvisory,
			Path:    pathWorkflowCI,
			Message: pathWorkflowCI + ": " + devBuildCallerNotice,
		}
	}

	if opts.RenovateBranch && !exists(filepath.Join(root, filepath.FromSlash(pathWorkflowCI))) {
		return leftForHand(rule, pathWorkflowCI, "is missing")
	}

	outcome := seedIfMissing(
		root,
		rule,
		pathWorkflowCI,
		CanonicalCIFor(repository, opts.SelfRevision, opts.SelfVersion),
		"seeded the canonical CI workflow (the content is the project's own from here)",
	)
	if outcome.Action != ActionNone {
		return outcome
	}

	// The one line of the project's file that is limen's: the call to the
	// shared lanes, which moved from a local copy to limen's repository.
	if ciCallsLocalVerify(root, repository) {
		return moveVerifyCall(root, rule, opts)
	}

	// #nosec G304 -- a fixed path under the caller-designated repository.
	data, err := xos.ReadFile(filepath.Join(root, filepath.FromSlash(pathWorkflowCI)))
	if err == nil && usesIn(string(data), reusableVerify) == "" {
		outcome.Message = pathWorkflowCI + " is the project's own and does not call " + reusableVerify +
			" yet: realign it by hand (book/mandatory-files.md)"
	}

	return outcome
}

// moveVerifyCall rewrites a ci.yaml's call of the shared lanes by their local
// path into one at limen's commit, the rest of the project's file untouched.
func moveVerifyCall(root, rule string, opts FixOptions) Outcome {
	if opts.SelfRevision == "" {
		return Outcome{
			Rule:    rule,
			Action:  ActionAdvisory,
			Path:    pathWorkflowCI,
			Message: pathWorkflowCI + ": " + devBuildCallerNotice,
		}
	}

	if opts.RenovateBranch {
		return leftForHand(rule, pathWorkflowCI, "calls "+localUses(reusableVerify))
	}

	data, err := readRepoFile(root, pathWorkflowCI)
	if err != nil {
		return failed(rule, pathWorkflowCI, err)
	}

	rewritten := withUses(
		string(data),
		reusableVerify,
		remoteUses(reusableVerify, opts.SelfRevision, opts.SelfVersion),
	)
	if e := writeFile(root, pathWorkflowCI, rewritten); e != nil {
		return failed(rule, pathWorkflowCI, e)
	}

	return Outcome{
		Rule:    rule,
		Action:  ActionMerged,
		Path:    pathWorkflowCI,
		Message: pathWorkflowCI + ": the shared lanes are called at " + limenRepository + " " + opts.SelfRevision + " now",
	}
}

// remediateWorkflows brings the .github surface up to the baseline in its two
// regimes (see checkWorkflows): the checksum-update workflow and the
// composite actions, the shared CI lanes, the security and caches workflows
// and the release-notes configuration are content-pinned exactly; the CI
// workflow and the renovate config are seeded once and never overwritten; the
// release workflow is seeded only where a goreleaser config makes it
// applicable.
func remediateWorkflows(root string, opts FixOptions) []Outcome {
	const rule = "workflows"

	out := []Outcome{
		pinExact(root, rule, pathActionSetupHermetic, limen.CanonicalActionSetupHermetic),
		pinExact(root, rule, pathActionWinCache, limen.CanonicalActionWindowsCacheImage),
		pinExact(root, rule, pathActionCache, limen.CanonicalActionCache),
		pinExact(root, rule, pathReleaseNotes, limen.CanonicalReleaseNotes),
	}

	for _, item := range callersOf(root) {
		out = append(out, remediateCaller(root, rule, item, opts))
	}

	if strayVerify(root, opts.Policy.Repository) {
		if opts.RenovateBranch {
			out = append(
				out,
				leftForHand(rule, reusablePath(reusableVerify), "is a copy of the shared lanes, which nothing calls"),
			)
		} else {
			out = append(out, removeStrayVerify(root, rule))
		}
	}

	out = append(out,
		remediateCI(root, rule, opts),
		seedIfMissing(root, rule, pathRenovate, renovateSeed,
			"seeded the canonical renovate config (the content is the project's own from here)"),
		remediateReleaseGo(root, rule),
		remediateReleasedCommands(root, rule),
		remediateReleaseTags(root, rule),
	)

	_, onLane := releaseLane(root)

	switch {
	case onLane:
		// The caller above is the release workflow; nothing to seed.
	case opts.RenovateBranch && !exists(filepath.Join(root, filepath.FromSlash(pathWorkflowRelease))) &&
		exists(filepath.Join(root, releaseGoFile)):
		out = append(out, leftForHand(rule, pathWorkflowRelease, "is missing"))
	case exists(filepath.Join(root, releaseGoFile)):
		out = append(out, seedIfMissing(root, rule, pathWorkflowRelease, limen.CanonicalWorkflowRelease,
			"seeded the canonical release workflow (the content is the project's own from here)"))
	default:
		out = append(out, Outcome{
			Rule:    rule,
			Action:  ActionNone,
			Path:    pathWorkflowRelease,
			Message: "not applicable: no " + releaseGoFile + " (releasing is opt-in)",
		})
	}

	return out
}

// remediateReleaseGo gives .release-go.yaml its schema header and the
// canonical `changelog:`, `sboms:` and `signs:` sections; the content is otherwise the
// project's, untouched.
func remediateReleaseGo(root, rule string) Outcome {
	data, err := readRepoFile(root, releaseGoFile)
	if err != nil {
		return Outcome{
			Rule:    rule,
			Action:  ActionNone,
			Path:    releaseGoFile,
			Message: "not applicable: no " + releaseGoFile,
		}
	}

	content := string(data)
	headed := strings.HasPrefix(content, releaseGoHeader+"\n") || strings.HasPrefix(content, releaseGoHeader+"\r\n")
	_, drifted := changelogDrift(content)
	_, sbomsDrifted := sbomsDrift(content)
	_, signsDrifted := signsDrift(content)

	if headed && !drifted && !sbomsDrifted && !signsDrifted {
		return Outcome{
			Rule:    rule,
			Action:  ActionNone,
			Path:    releaseGoFile,
			Message: releaseGoFile + " carries its schema line and the canonical changelog, sboms and signs sections",
		}
	}

	var done []string

	if !headed {
		content = releaseGoHeader + "\n" + content

		done = append(done, "added the schema line")
	}

	if drifted {
		content = withCanonicalChangelog(content)

		done = append(done, "set the changelog section to `use: github-native`")
	}

	if sbomsDrifted {
		content = withCanonicalSboms(content)

		done = append(done, "set the sboms section to one SBOM per archive")
	}

	if signsDrifted {
		content = withCanonicalSigns(content)

		done = append(done, "set the signs section to `just do release-sign`")
	}

	if err := writeFile(root, releaseGoFile, content); err != nil {
		return failed(rule, releaseGoFile, err)
	}

	return Outcome{
		Rule:    rule,
		Action:  ActionMerged,
		Path:    releaseGoFile,
		Message: releaseGoFile + ": " + strings.Join(done, "; "),
	}
}

// pinExact enforces that the file at relPath equals canonical exactly: create it
// if absent, overwrite it if it drifted, otherwise leave it.
func pinExact(root, rule, relPath, canonical string) Outcome {
	data, err := readRepoFile(root, relPath)
	if err != nil {
		if e := writeFile(root, relPath, canonical); e != nil {
			return failed(rule, relPath, e)
		}

		return Outcome{Rule: rule, Action: ActionCreated, Path: relPath, Message: "wrote canonical " + relPath}
	}

	if string(data) == canonical {
		return Outcome{
			Rule:    rule,
			Action:  ActionNone,
			Path:    relPath,
			Message: relPath + matchesCanonicalMsg,
		}
	}

	if e := writeFile(root, relPath, canonical); e != nil {
		return failed(rule, relPath, e)
	}

	return Outcome{
		Rule:    rule,
		Action:  ActionOverwrote,
		Path:    relPath,
		Message: "reset " + relPath + " to the canonical baseline",
	}
}

// remediateGitattributes content-pins .gitattributes exactly: created if
// missing, overwritten if drifted (safe: the whole file is defined by limen —
// see checkGitattributes for why no local additions are allowed).
func remediateGitattributes(root string) Outcome {
	return pinExact(root, "gitattributes", ".gitattributes", CanonicalGitattributes)
}

// remediateAgents brings the agent surface to the baseline in its two regimes
// (see checkAgents): AGENTS.md content-pinned exactly — created if missing,
// overwritten if drifted — and CLAUDE.md seeded once as the import line,
// then the project's own.
func remediateAgents(root string) []Outcome {
	const rule = "agents"

	return []Outcome{
		pinExact(root, rule, "AGENTS.md", CanonicalAgents),
		seedIfMissing(root, rule, "CLAUDE.md", limen.CanonicalClaudeSeed,
			"seeded CLAUDE.md as the AGENTS.md import (the content is the project's own from here)"),
	}
}

// remediateShellcheck content-pins .limen/.shellcheckrc in every repository —
// created if missing, overwritten if it drifted, exactly like the just modules.
// A local modification is not preserved; the file is entirely limen's.
// Unconditional by design: see checkShellcheck.
func remediateShellcheck(root string) Outcome {
	return pinExact(root, "shellcheck", ".limen/.shellcheckrc", CanonicalShellcheckrc)
}

// remediateYamlfmt is the per-language twin: when the repo ships YAML, the
// config is content-pinned exactly to the canonical.

func remediateYamlfmt(root string) (Outcome, bool) {
	const (
		rule = "yamlfmt"
		name = ".limen/.yamlfmt"
	)

	if _, found := findYAMLSource(root); !found {
		return Outcome{}, false
	}

	return pinExact(root, rule, name, CanonicalYamlfmt), true
}

// Owner-only permissions for everything limen creates — anyone needing wider
// permissions on a checkout loosens them deliberately; the tool never decides
// that for them.
const (
	dirPermissions  = 0o700
	filePermissions = 0o600
)

// writeFile writes content to relPath under root, creating parent directories as
// needed (relPath may be slash-separated, e.g. ".limen/just/tools.just"). The raw os
// errors already carry the failing path; callers fold them into Outcomes.
func writeFile(root, relPath, content string) error {
	full := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), dirPermissions); err != nil {
		return err //nolint:wrapcheck // see doc comment.
	}

	return xos.WriteFile(full, []byte(content), filePermissions) //nolint:wrapcheck // see doc comment.
}

func ensureTrailingNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}

	return s + "\n"
}

func failed(rule, path string, err error) Outcome {
	return Outcome{Rule: rule, Action: ActionFailed, Path: path, Message: err.Error()}
}
