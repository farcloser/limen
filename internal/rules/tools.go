package rules

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/farcloser/limen"
)

// The tools rule: a repository's tools are hermetic's (book/tooling.md).
//
// Two manifests, each with the lock hermetic resolved it to. The canonical
// set, .limen/hermetic.toml and .limen/hermetic.lock, is limen's and
// content-pinned: it moves with limen's releases and no project edits it. The
// project's own, .hermetic/hermetic.toml and .hermetic/hermetic.lock, includes
// the canonical set and pins limen, and is otherwise the project's: its tools,
// its versions, its lock, which only hermetic writes. Whether a lock still
// matches its manifest, and whether what it names is what was published, are
// hermetic's to judge, each time it runs anything.
const (
	ruleTools = "tools"

	toolsDir          = ".hermetic"
	toolsManifestFile = toolsDir + "/hermetic.toml"
	toolsLockFile     = toolsDir + "/hermetic.lock"

	canonicalToolsFile     = ".limen/hermetic.toml"
	canonicalToolsLockFile = ".limen/hermetic.lock"

	// What the project's manifest must say, as hermetic writes each: the
	// include of the canonical set, and the table that pins limen.
	toolsIncludeHeader = "[[include]]"
	toolsIncludeLine   = `path = "` + canonicalToolsFile + `"`
	toolsIncludeFrozen = "frozen = true"
	toolsLimenHeader   = "[tools.limen]"
	toolsGoHeader      = "[tools.go]"
	toolsVersionKey    = "version"

	// The line of limen's own manifest below which the tools are limen's
	// alone: a seeded manifest ends before it.
	toolsOwnMarker = "# limen's own, below: a repository's seeded manifest ends above this line."
)

// checkTools verifies the four files and the two things the project's manifest
// must say.
func checkTools(root string) Finding {
	for _, pinned := range []struct{ path, content string }{
		{canonicalToolsFile, limen.CanonicalTools},
		{canonicalToolsLockFile, limen.CanonicalToolsLock},
	} {
		if f := checkPinned(root, ruleTools, pinned.path, pinned.content); f != nil {
			return *f
		}
	}

	data, err := readRepoFile(root, toolsManifestFile)
	if err != nil {
		return fail(
			ruleTools,
			"",
			"no "+toolsManifestFile+" (the project's tools are pinned in it; limen fix seeds one)",
		)
	}

	if missing := toolsManifestLacks(string(data)); missing != "" {
		return fail(ruleTools, toolsManifestFile, toolsManifestFile+" "+missing)
	}

	if !exists(filepath.Join(root, filepath.FromSlash(toolsLockFile))) {
		return fail(ruleTools, toolsManifestFile, toolsLockFile+" is missing (run `hermetic lock` and commit it)")
	}

	return Finding{
		Rule:    ruleTools,
		Status:  StatusOK,
		Path:    toolsManifestFile,
		Message: toolsManifestFile + " includes the canonical tool set and pins limen; both locks are committed",
	}
}

// toolsManifestLacks says what the project's manifest is missing, or "".
func toolsManifestLacks(manifest string) string {
	tables := tomlTables(manifest)

	included := false

	for _, table := range tables {
		if table.header == toolsIncludeHeader && containsLine(table.body, toolsIncludeLine) {
			included = true
		}
	}

	switch {
	case !included:
		return "does not include the canonical tool set: it needs\n" + toolsIncludeHeader + "\n" + toolsIncludeLine
	case toolsLimenVersion(manifest) == "":
		return "does not pin limen: it needs a " + toolsLimenHeader + " table with a version (`hermetic add farcloser/limen`)"
	}

	return ""
}

// toolsLimenVersion is the version the manifest pins limen at, or "".
func toolsLimenVersion(manifest string) string {
	for _, table := range tomlTables(manifest) {
		if table.header != toolsLimenHeader {
			continue
		}

		for raw := range strings.SplitSeq(table.body, "\n") {
			if value, found := tomlString(raw, toolsVersionKey); found {
				return value
			}
		}
	}

	return ""
}

// tomlTable is one table of a manifest: its header line, and the lines under
// it up to the next header.
type tomlTable struct {
	header string
	body   string
}

// tomlTables splits a manifest into its tables, by header line. It reads the
// shape hermetic writes and a person keeps: a header alone on its line, one
// key to a line. Anything else TOML allows (a dotted key reaching into a
// table, an inline table for a whole tool) is not found here, and the rule
// then says what it did not find.
func tomlTables(manifest string) []tomlTable {
	var (
		tables []tomlTable
		body   []string
	)

	header := ""

	flush := func() {
		tables = append(tables, tomlTable{header: header, body: strings.Join(body, "\n")})
		body = nil
	}

	for raw := range strings.SplitSeq(manifest, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, carriageReturn))
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			flush()

			header = line

			continue
		}

		body = append(body, line)
	}

	flush()

	return tables
}

// tomlString reads `key = "value"` off one line: the value, and whether the
// line sets that key to a basic string.
func tomlString(line, key string) (string, bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(line), key)
	if !found {
		return "", false
	}

	rest, found = strings.CutPrefix(strings.TrimSpace(rest), "=")
	if !found {
		return "", false
	}

	rest, found = strings.CutPrefix(strings.TrimSpace(rest), `"`)
	if !found {
		return "", false
	}

	value, _, found := strings.Cut(rest, `"`)

	return value, found
}

// remediateTools writes the canonical set and its lock, seeds the project's
// manifest where there is none, with limen pinned at the running version, and
// has hermetic write the project's lock where there is none. It rewrites
// neither a manifest nor a lock the project has: what either lacks is said.
func remediateTools(ctx context.Context, root, selfVersion string) []Outcome {
	out := []Outcome{
		pinExact(root, ruleTools, canonicalToolsFile, limen.CanonicalTools),
		pinExact(root, ruleTools, canonicalToolsLockFile, limen.CanonicalToolsLock),
	}

	if !exists(filepath.Join(root, filepath.FromSlash(toolsManifestFile))) {
		seed, message := seededToolsManifest(selfVersion)
		if err := writeFile(root, toolsManifestFile, seed); err != nil {
			return append(out, failed(ruleTools, toolsManifestFile, err))
		}

		out = append(out, Outcome{Rule: ruleTools, Action: ActionCreated, Path: toolsManifestFile, Message: message})
	}

	if !exists(filepath.Join(root, filepath.FromSlash(toolsLockFile))) {
		var said bytes.Buffer

		if err := Hermetic(ctx, root, &said, "lock"); err != nil {
			return append(out, Outcome{
				Rule: ruleTools, Action: ActionAdvisory, Path: toolsLockFile,
				Message: fmt.Sprintf("could not write %s (%v: %s) — run `hermetic lock` and commit it",
					toolsLockFile, err, lastLine(said.String())),
			})
		}

		out = append(out, Outcome{
			Rule: ruleTools, Action: ActionCreated, Path: toolsLockFile,
			Message: "wrote " + toolsLockFile + " (hermetic lock)",
		})
	}

	if f := checkTools(root); !f.OK() {
		out = append(out, Outcome{Rule: ruleTools, Action: ActionAdvisory, Path: f.Path, Message: f.Message})
	}

	return out
}

// hermeticProjectEnv names the project hermetic works on. It is set for every
// command run here: limen itself may run sealed, as another project's tool,
// and hermetic would then take that project for the one to work on.
const hermeticProjectEnv = "HERMETIC_PROJECT"

// Hermetic runs one hermetic command on the project at root, what it prints
// going to progress.
func Hermetic(ctx context.Context, root string, progress io.Writer, args ...string) error {
	cmd, err := hermeticCommand(ctx, root, args...)
	if err != nil {
		return err
	}

	cmd.Stdout = progress
	cmd.Stderr = progress

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("hermetic %s failed: %w", strings.Join(args, " "), err)
	}

	return nil
}

// hermeticCommand is one hermetic command on the project at root, to be run
// there unless the caller names another directory.
func hermeticCommand(ctx context.Context, root string, args ...string) (*exec.Cmd, error) {
	project, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", root, err)
	}

	// hermetic on the PATH wherever limen runs; the callers' arguments are
	// fixed lists, plus baseline package paths.
	cmd := exec.CommandContext(ctx, "hermetic", args...) // #nosec G204 -- see above.
	cmd.Dir = project
	cmd.Env = append(os.Environ(), hermeticProjectEnv+"="+project)

	return cmd, nil
}

// lastLine is the last line of what a command printed that says anything:
// where hermetic puts the error.
func lastLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")

	return strings.TrimSpace(lines[len(lines)-1])
}

// seededToolsManifest is the manifest a repository without one starts from:
// limen's own down to the tools that are limen's alone, with the canonical
// set included frozen, since it is limen's to resolve and no other
// repository's, and with limen pinned at the running version when it is a
// release. A development build has no release to pin and keeps the version
// limen's own tree pins.
func seededToolsManifest(selfVersion string) (seed, message string) {
	// The manifest says a version as hermetic reads it, without the tag's v.
	pinned := strings.TrimPrefix(selfVersion, "v")

	var kept []string

	table := ""

	shared, _, _ := strings.Cut(limen.CanonicalProjectTools, toolsOwnMarker+"\n")
	shared = strings.TrimRight(shared, "\n") + "\n"

	for raw := range strings.SplitSeq(shared, "\n") {
		line := strings.TrimSpace(raw)

		if strings.HasPrefix(line, "[") {
			table = line
		}

		if _, isVersion := tomlString(line, toolsVersionKey); isVersion && table == toolsLimenHeader && pinned != "" {
			raw = toolsVersionKey + ` = "` + pinned + `"`
		}

		kept = append(kept, raw)

		if table == toolsIncludeHeader && line == toolsIncludeLine {
			kept = append(kept, toolsIncludeFrozen)
		}
	}

	seed = strings.Join(kept, "\n")

	message = "wrote " + toolsManifestFile
	if pinned != "" {
		message += " (limen pinned at the running " + selfVersion + ")"
	}

	return seed, message
}

// readToolPins reads every pin the repository declares: its own manifest and
// the canonical set it includes. A rule looking for one tool searches both.
func readToolPins(root string) string {
	manifest, _ := readRepoFile(root, toolsManifestFile)
	canonical, _ := readRepoFile(root, canonicalToolsFile)

	return string(manifest) + "\n" + string(canonical)
}
