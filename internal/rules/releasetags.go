package rules

import (
	"regexp"
	"slices"
	"strings"
)

// The keys of a goreleaser build the tags check reads.
const (
	keyGoos      = "goos"
	keyTargets   = "targets"
	keyOverrides = "overrides"
	systemLinux  = "linux"
)

// linuxOnlyTag matches a line that names netgo or osusergo, the build tags a
// release gives its Linux targets alone. With cgo off they change nothing on
// Linux; on macOS and Windows a Go program built without cgo still asks the
// system's resolver, and on macOS its user database, and the two tags are
// what take that away.
var linuxOnlyTag = regexp.MustCompile(`\b(netgo|osusergo)\b`)

// plainWord is a system or a target written as itself: no template, no
// anchor, no alias.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_.]+$`)

// plainKey is a key written as itself: unquoted, its colon against it.
var plainKey = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// indirection matches a line that reads as one whose value is given to, or
// taken from, another place of the file: an anchor or an alias, as the YAML
// library goreleaser reads with scans one (where a value may start, a name
// of letters, digits, `_` and `-`, then a blank or an indicator), or a merge
// key. It matches text too, which the reader does not tell from a value: a
// `&word` in a description, a `*word` in a block of text.
var indirection = regexp.MustCompile(`(^|[\s\[,{:])[&*][A-Za-z0-9_-]+([\s?:,\]}%@\x60]|$)|<<\s*:`)

// misplacedTag is what checkReleaseTags found: the line that names netgo or
// osusergo off a Linux target and, when the file has one, the line that
// reads as an indirection and left nothing read as Linux's. Both trimmed;
// the zero value when the tags are where they belong.
type misplacedTag struct {
	line     string
	indirect string
}

// checkReleaseTags fails a release configuration that names netgo or
// osusergo anywhere but on a Linux target; nil when it does not.
func checkReleaseTags(root, rule string) *Finding {
	found := misplacedLinuxTag(root)
	if found.line == "" {
		return nil
	}

	f := fail(rule, releaseGoFile, releaseTagsMessage(found))

	return &f
}

// remediateReleaseTags reports the same: the builds are the project's to
// write.
func remediateReleaseTags(root, rule string) Outcome {
	found := misplacedLinuxTag(root)
	if found.line == "" {
		return Outcome{
			Rule:    rule,
			Action:  ActionNone,
			Message: "netgo and osusergo are named on Linux targets alone, or not at all",
		}
	}

	return Outcome{Rule: rule, Action: ActionAdvisory, Path: releaseGoFile, Message: releaseTagsMessage(found)}
}

func releaseTagsMessage(found misplacedTag) string {
	remedy := "Name them in a build whose targets are all Linux, or in an entry of a build's `" + keyOverrides +
		"` with `goos: linux` and its goarch, which repeats the build's own tags: an override's tags replace them"

	if found.indirect != "" {
		return releaseGoFile + " names netgo or osusergo (`" + found.line + "`) and has a line that reads as an " +
			"anchor, an alias or a merge key (`" + found.indirect + "`): while that line stands nothing in the " +
			"file is read as a Linux target's, since a build can then take another's tags on a line that names " +
			"none. Write that line another way. " + remedy
	}

	return releaseGoFile + " names netgo or osusergo off a Linux target (`" + found.line + "`): on macOS and " +
		"Windows a Go program built without cgo still asks the system's resolver, and the tags take that away. " +
		remedy
}

// span is lines[lo:hi] of the release configuration.
type span struct{ lo, hi int }

// misplacedLinuxTag is the first line of the release configuration that
// names netgo or osusergo off a Linux target; the zero value when none does.
//
// It reads no list of tags: goreleaser takes them as a list, a string, a
// `-tags` among the flags or a GOFLAGS of the environment, in more spellings
// than a reader without a parser sees. A line that names one is the finding
// wherever it is, but in a build whose targets are all Linux or in an
// override for Linux.
//
// A file with a line that reads as an anchor, an alias or a merge key has no
// such place: what a build holds is then another's to take, on a line that
// names no tag.
func misplacedLinuxTag(root string) misplacedTag {
	data, err := readRepoFile(root, releaseGoFile)
	if err != nil {
		return misplacedTag{}
	}

	lines := yamlLines(data)
	if len(lines) == 0 {
		return misplacedTag{}
	}

	var indirect string

	onLinux := make([]bool, len(lines))

	if at := slices.IndexFunc(lines, func(line string) bool {
		return indirection.MatchString(yamlUncomment(line))
	}); at >= 0 {
		indirect = strings.TrimSpace(lines[at])
	} else {
		onLinux = linuxLines(lines)
	}

	for i, line := range lines {
		if !onLinux[i] && linuxOnlyTag.MatchString(yamlUncomment(line)) {
			return misplacedTag{line: strings.TrimSpace(line), indirect: indirect}
		}
	}

	return misplacedTag{}
}

// linuxLines marks the lines of the release configuration that only a Linux
// target takes: those of a build whose targets are all Linux, and those of
// an override whose `goos` is linux.
//
// Each is granted only to what is read in full, so that what the reader does
// not follow is a finding and not a pass: a build or an override in another
// form than a block item of plain keys, a list of systems that is not plain
// words, a name outside every build.
//
// This reads lines, not YAML, and holds for a file written to be read. Not
// followed, and not a finding: a tag that the file does not spell (an escape
// inside a quoted string, a template, a file it includes), a quoted string
// that runs over lines, and a ` #` inside a string, taken for a comment's.
func linuxLines(lines []string) []bool {
	onLinux := make([]bool, len(lines))

	for _, item := range itemSpans(lines, blockSpan(lines, 0, keyBuilds)) {
		build := itemMapping(lines, item)

		if targetsLinuxAlone(build) {
			grant(onLinux, item)

			continue
		}

		for _, at := range itemSpans(lines, blockSpan(build, item.lo, keyOverrides)) {
			override := itemMapping(lines, at)
			if plainKeys(override) && yamlScalar(override, keyGoos) == systemLinux {
				grant(onLinux, at)
			}
		}
	}

	return onLinux
}

// plainKeys reports whether every key of a mapping is a plain one. A quoted
// key, or one with a space before its colon, is a key goreleaser reads and
// this reader does not find.
func plainKeys(mapping []string) bool {
	depth := yamlShallowest(mapping)

	for _, line := range mapping {
		trimmed := strings.TrimSpace(line)
		if yamlIndent(line) != depth || strings.HasPrefix(trimmed, "-") {
			continue
		}

		if name, _, found := strings.Cut(trimmed, ":"); !found || !plainKey.MatchString(name) {
			return false
		}
	}

	return true
}

func grant(onLinux []bool, s span) {
	for i := s.lo; i < s.hi; i++ {
		onLinux[i] = true
	}
}

// blockSpan is where the lines nested under the first `key:` at the
// shallowest indentation of mapping are, mapping starting at line first of
// the file; the key's own line is not among them. Empty when the mapping has
// no such key.
func blockSpan(mapping []string, first int, key string) span {
	depth := yamlShallowest(mapping)

	for i, line := range mapping {
		if yamlIndent(line) != depth {
			continue
		}

		if name, _, found := strings.Cut(strings.TrimSpace(line), ":"); !found || name != key {
			continue
		}

		end := i + 1
		for end < len(mapping) && yamlNested(mapping[end], depth) {
			end++
		}

		return span{first + i + 1, first + end}
	}

	return span{}
}

// yamlNested reports whether line belongs to the key at depth above it: a
// deeper line, or a list item at the key's own indentation, which YAML
// allows.
func yamlNested(line string, depth int) bool {
	indent := yamlIndent(line)

	return indent > depth || (indent == depth && strings.HasPrefix(strings.TrimSpace(line), "- "))
}

// itemSpans splits a block that is a list of mappings into where its items
// are, by yamlItems' rule. Lines before the first item are in none.
func itemSpans(lines []string, block span) []span {
	depth := yamlShallowest(lines[block.lo:block.hi])

	var items []span

	for i := block.lo; i < block.hi; i++ {
		if yamlIndent(lines[i]) != depth || !strings.HasPrefix(strings.TrimSpace(lines[i]), "- ") {
			continue
		}

		if last := len(items) - 1; last >= 0 {
			items[last].hi = i
		}

		items = append(items, span{i, block.hi})
	}

	return items
}

// itemMapping is an item's lines as a mapping of its own: the `- ` of its
// first line turned into indentation, as yamlItems does.
func itemMapping(lines []string, item span) []string {
	mapping := slices.Clone(lines[item.lo:item.hi])
	mapping[0] = strings.Replace(mapping[0], "- ", "  ", 1)

	return mapping
}

// targetsLinuxAlone reports whether a build is read, in full, as one for
// Linux alone: its `targets` when it lists them, which goreleaser takes over
// `goos`, else its `goos`. A build that names neither has goreleaser's
// default, which is darwin, linux and windows.
func targetsLinuxAlone(build []string) bool {
	if !plainKeys(build) {
		return false
	}

	targets := plainList(build, keyTargets)
	systems := plainList(build, keyGoos)

	switch {
	case !targets.whole || !systems.whole:
		return false
	case targets.present:
		return !slices.ContainsFunc(targets.entries, func(target string) bool {
			return !strings.HasPrefix(target, systemLinux+"_")
		})
	case systems.present:
		return !slices.ContainsFunc(systems.entries, func(system string) bool { return system != systemLinux })
	default:
		return false
	}
}

// readList is what the reader found of a list under a key of a mapping:
// whether the mapping has the key, and whether the list was read whole. One
// the mapping does not have is whole, and empty.
type readList struct {
	entries []string
	present bool
	whole   bool
}

// plainList reads the list under `key:` in a mapping: a one-line flow list
// of plain words, or block items of plain words. A key written with a space
// before its colon, a flow list over several lines, a value beside the key
// with lines under it, a template, an anchor or an alias is a list the
// mapping has and the reader did not read whole; so is an empty one.
func plainList(mapping []string, key string) readList {
	depth := yamlShallowest(mapping)

	for i, line := range mapping {
		name, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if yamlIndent(line) != depth || !found || strings.TrimSpace(name) != key {
			continue
		}

		entries, whole := flowWords(strings.TrimSpace(yamlUncomment(value)))
		items, itemsWhole := blockWords(mapping[i+1:], depth)
		whole = whole && itemsWhole && name == key && (len(entries) == 0) != (len(items) == 0)

		return readList{entries: append(entries, items...), present: true, whole: whole}
	}

	return readList{whole: true}
}

// blockWords is the block items nested under a key at depth, and whether
// every line nested there is an item that is a plain word.
func blockWords(below []string, depth int) ([]string, bool) {
	var entries []string

	whole := true

	for _, line := range below {
		if !yamlNested(line, depth) {
			break
		}

		entry, isItem := strings.CutPrefix(strings.TrimSpace(line), "- ")
		entry = yamlUnquote(yamlUncomment(entry))

		if !isItem || !plainWord.MatchString(entry) {
			whole = false
		}

		entries = append(entries, entry)
	}

	return entries, whole
}

// flowWords is the entries of a key's inline value and whether it was read:
// nothing, or a flow list of plain words closed on its line.
func flowWords(value string) ([]string, bool) {
	if value == "" {
		return nil, true
	}

	inner, opened := strings.CutPrefix(value, "[")
	inner, closed := strings.CutSuffix(inner, "]")

	if !opened || !closed {
		return []string{value}, false
	}

	var entries []string

	for entry := range strings.SplitSeq(inner, ",") {
		entry = yamlUnquote(entry)
		if !plainWord.MatchString(entry) {
			return []string{value}, false
		}

		entries = append(entries, entry)
	}

	return entries, true
}
