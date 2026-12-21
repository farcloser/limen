package limen_test

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/farcloser/limen"
)

// presetRule is the part of a packageRule the test reads.
type presetRule struct {
	MatchDepNames     []string `json:"matchDepNames"`
	MinimumReleaseAge string   `json:"minimumReleaseAge"`
	GroupName         string   `json:"groupName"`
	Versioning        string   `json:"versioning"`
}

// matches reads a rule's one matchDepNames entry as Renovate does: a regular
// expression between slashes, negated by a leading bang.
func (r presetRule) matches(t *testing.T, name string) bool {
	t.Helper()

	pattern, negated := strings.CutPrefix(r.MatchDepNames[0], "!")
	if !strings.HasPrefix(pattern, "/") || !strings.HasSuffix(pattern, "/") {
		t.Fatalf("%q is not a regular expression between slashes", r.MatchDepNames[0])
	}

	return regexp.MustCompile(pattern[1:len(pattern)-1]).MatchString(name) != negated
}

// TestRenovatePresetKnowsOurOwnPackages: the shared preset proposes a release
// of one of our organizations as soon as it exists and keeps it out of the
// third-party groups, by the dependency's name. The owner makes a package
// ours, whatever follows it: a Go module at v2 or later carries its major
// version in its path, and a rule that stops at owner/repo takes it for a
// third party's. A Go module published under our import host is ours by the
// host: its path names no organization.
func TestRenovatePresetKnowsOurOwnPackages(t *testing.T) {
	t.Parallel()

	var preset struct {
		PackageRules []presetRule `json:"packageRules"`
	}

	if err := json.Unmarshal([]byte(limen.CanonicalRenovatePreset), &preset); err != nil {
		t.Fatal(err)
	}

	var atOnce, tools, goModules, rebuilds *presetRule

	for i := range preset.PackageRules {
		rule := &preset.PackageRules[i]

		// The four are the rules whose one name is the list of our
		// organizations; others share a release age or a versioning.
		if len(rule.MatchDepNames) != 1 || !strings.Contains(rule.MatchDepNames[0], "forkcloser|") {
			continue
		}

		switch {
		case rule.MinimumReleaseAge == "0 days":
			atOnce = rule
		case rule.GroupName == "tools":
			tools = rule
		case rule.GroupName == "go modules":
			goModules = rule
		case strings.HasPrefix(rule.Versioning, "regex:"):
			rebuilds = rule
		}
	}

	if atOnce == nil || tools == nil || goModules == nil || rebuilds == nil {
		t.Fatalf(
			"the preset lacks one of the four rules that name our organizations: at once %v, tools %v, go modules %v, rebuild tags %v",
			atOnce != nil,
			tools != nil,
			goModules != nil,
			rebuilds != nil,
		)
	}

	for _, name := range []string{
		"forkcloser/curl",
		"corecloser/go-example",
		"github.com/forkcloser/godolint",
		"github.com/forkcloser/go-xz/v2",
		"github.com/corecloser/go-example/v12",
		"github.com/farcloser/example/nested/module",
		"go.farcloser.world/example",
		"go.farcloser.world/example/v2",
		"go.farcloser.world/example/nested/module",
	} {
		if !atOnce.matches(t, name) {
			t.Errorf("%s is one of ours, and its releases wait for the cooldown", name)
		}

		if tools.matches(t, name) {
			t.Errorf("%s is one of ours, and the tools group takes it", name)
		}

		if goModules.matches(t, name) {
			t.Errorf("%s is one of ours, and the go modules group takes it", name)
		}
	}

	for _, name := range []string{
		"cli/cli",
		"github.com/spf13/cobra",
		"github.com/golangci/golangci-lint/v2",
		"forkcloserx/curl",
		"github.com/notfarcloser/example",
		"example.com/forkcloser/example",
		"forkcloser",
		"go.farcloser.world",
		"go.farcloser.worldx/example",
		"go-farcloser.world/example",
		"example.com/go.farcloser.world/example",
		"github.com/go.farcloser.world/example",
	} {
		if atOnce.matches(t, name) {
			t.Errorf("%s is a third party's, and its releases skip the cooldown", name)
		}

		if !tools.matches(t, name) {
			t.Errorf("%s is a third party's, and the tools group leaves it out", name)
		}

		if !goModules.matches(t, name) {
			t.Errorf("%s is a third party's, and the go modules group leaves it out", name)
		}

		if rebuilds.matches(t, name) {
			t.Errorf("%s is a third party's, and its tags are read as our rebuild tags", name)
		}
	}

	for _, name := range []string{"forkcloser/curl", "packcloser/openssh", "corecloser/go-example"} {
		if !rebuilds.matches(t, name) {
			t.Errorf("%s is one of ours, and its rebuild tags are not read", name)
		}
	}
}

// silencedFile is the part of a packageRule the test below reads.
type silencedFile struct {
	MatchFileNames    []string `json:"matchFileNames"`
	MatchRepositories []string `json:"matchRepositories"`
	Enabled           *bool    `json:"enabled"`
}

// takes reads matchFileNames as Renovate does: a file is taken when one of
// the plain patterns matches it and none of the negated ones does. Every
// pattern of the rule is a directory and all below it, the one shape read
// here.
func (r silencedFile) takes(t *testing.T, file string) bool {
	t.Helper()

	taken := false

	for _, pattern := range r.MatchFileNames {
		glob, negated := strings.CutPrefix(pattern, "!")

		directory, below := strings.CutSuffix(glob, "/**")
		if !below || strings.ContainsAny(directory, "*?[{") {
			t.Fatalf("%q is not a directory and all below it", pattern)
		}

		if !strings.HasPrefix(file, directory+"/") {
			continue
		}

		if negated {
			return false
		}

		taken = true
	}

	return taken
}

// TestRenovatePresetLeavesTheToolsModulesAlone: outside limen the preset
// silences the files that are limen's byte for byte. The tools modules stand
// under .limen/ and are the repository's own: silenced with the rest, a tool
// a project adds there is never proposed, and nothing says so.
func TestRenovatePresetLeavesTheToolsModulesAlone(t *testing.T) {
	t.Parallel()

	var preset struct {
		PackageRules []silencedFile `json:"packageRules"`
	}

	if err := json.Unmarshal([]byte(limen.CanonicalRenovatePreset), &preset); err != nil {
		t.Fatal(err)
	}

	var silenced []silencedFile

	for _, rule := range preset.PackageRules {
		if rule.Enabled != nil && !*rule.Enabled && len(rule.MatchRepositories) != 0 {
			silenced = append(silenced, rule)
		}
	}

	if len(silenced) != 1 {
		t.Fatalf("the preset has %d rules that silence files by repository, not one", len(silenced))
	}

	rule := silenced[0]

	for _, file := range []string{
		".limen/hermetic.toml",
		".limen/hermetic.lock",
		".limen/renovate.json",
		".limen/toolsmith/go.mod",
		".limen/just/tools/go.mod",
		".github/actions/cache/action.yaml",
		".github/actions/setup-hermetic/action.yaml",
	} {
		if !rule.takes(t, file) {
			t.Errorf("%s is limen's byte for byte, and Renovate may bump inside it", file)
		}
	}

	for _, file := range []string{
		".limen/tools/go.mod",
		".limen/tools/go.sum",
		".limen/tools/nilaway/go.mod",
		"go.mod",
		"tools/go.mod",
		".hermetic/hermetic.toml",
	} {
		if rule.takes(t, file) {
			t.Errorf("%s is the repository's own, and Renovate is silenced in it", file)
		}
	}
}

// limenRule is the part of a packageRule the test below reads.
type limenRule struct {
	MatchDepNames     []string `json:"matchDepNames"`
	MatchManagers     []string `json:"matchManagers"`
	MatchDatasources  []string `json:"matchDatasources"`
	MatchFileNames    []string `json:"matchFileNames"`
	MinimumReleaseAge string   `json:"minimumReleaseAge"`
	GroupName         string   `json:"groupName"`
	Enabled           *bool    `json:"enabled"`
}

// pinManager is the part of a custom manager the tests below read.
type pinManager struct {
	MatchStrings   []string `json:"matchStrings"`
	Datasource     string   `json:"datasourceTemplate"`
	ExtractVersion string   `json:"extractVersionTemplate"`
}

// read is what a manager reads off one tool of a manifest.
type read struct {
	datasource string
	depName    string
	version    string
	tagPrefix  string
}

// managersRead runs the preset's managers over a manifest, as Renovate does:
// each match string over the whole file. Renovate's named groups are
// JavaScript's, `(?<name>`, which Go spells `(?P<name>`; nothing else in them
// differs between the two.
func managersRead(t *testing.T, managers []pinManager, manifest string) []read {
	t.Helper()

	var reads []read

	for _, manager := range managers {
		if len(manager.MatchStrings) != 1 || !strings.Contains(manager.MatchStrings[0], "version = ") {
			continue
		}

		if manager.ExtractVersion != "^{{{tagPrefix}}}(?<version>.+)$" {
			t.Errorf("a manager of the manifest reads a release's version by %q, not from behind the tag's prefix",
				manager.ExtractVersion)
		}

		pattern, err := regexp.Compile(strings.ReplaceAll(manager.MatchStrings[0], "(?<", "(?P<"))
		if err != nil {
			t.Fatalf("a manager's match string does not compile: %v", err)
		}

		for _, match := range pattern.FindAllStringSubmatch(manifest, -1) {
			reads = append(reads, read{
				datasource: manager.Datasource,
				depName:    match[pattern.SubexpIndex("depName")],
				version:    match[pattern.SubexpIndex("currentValue")],
				tagPrefix:  match[pattern.SubexpIndex("tagPrefix")],
			})
		}
	}

	return reads
}

// TestRenovatePresetReadsEveryToolOfTheManifests: every tool limen's own two
// manifests pin is read by a manager, at the version the manifest says, and
// the ones whose tags are not `v` and the version are read with the prefix
// their manifest gives. A tool no manager reads never moves, and nothing says
// so.
func TestRenovatePresetReadsEveryToolOfTheManifests(t *testing.T) {
	t.Parallel()

	var preset struct {
		CustomManagers []pinManager `json:"customManagers"`
	}

	if err := json.Unmarshal([]byte(limen.CanonicalRenovatePreset), &preset); err != nil {
		t.Fatal(err)
	}

	manifests := limen.CanonicalProjectTools + "\n" + limen.CanonicalTools
	reads := managersRead(t, preset.CustomManagers, manifests)

	// A tool's table, up to the next table: its name, and what it says of
	// where its versions are published.
	header := regexp.MustCompile(`(?m)^\[tools\.([A-Za-z0-9_-]+)\]$`)
	source := regexp.MustCompile(`(?m)^source = "https://github\.com/([^/"]+/[^/"]+)/`)
	tags := regexp.MustCompile(`(?m)^versions = \{ github-tags = "([^"]+)" \}$`)
	version := regexp.MustCompile(`(?m)^version = "([^"]+)"$`)

	headers := header.FindAllStringSubmatchIndex(manifests, -1)
	if len(headers) < 10 {
		t.Fatalf("the manifests name %d tools as this test reads them: it no longer reads them", len(headers))
	}

	for _, at := range headers {
		name := manifests[at[2]:at[3]]

		table := manifests[at[1]:]
		if next := strings.Index(table, "\n["); next >= 0 {
			table = table[:next]
		}

		pinned := version.FindStringSubmatch(table)
		if pinned == nil {
			t.Errorf("%s has no version line", name)

			continue
		}

		var repository string

		switch {
		case tags.MatchString(table):
			repository = tags.FindStringSubmatch(table)[1]
		case source.MatchString(table):
			repository = source.FindStringSubmatch(table)[1]
		default:
			t.Errorf(
				"%s says neither a source on github.com nor whose tags are its versions: nothing can move it",
				name,
			)

			continue
		}

		if !slices.ContainsFunc(reads, func(got read) bool {
			return got.depName == repository && got.version == pinned[1]
		}) {
			t.Errorf("no manager reads %s (%s) at %s", name, repository, pinned[1])
		}
	}

	for _, want := range []read{
		{datasource: "github-tags", depName: "farcloser/limen", tagPrefix: "v"},
		{datasource: "github-tags", depName: "golang/go", tagPrefix: "go"},
		{datasource: "github-releases", depName: "lycheeverse/lychee", tagPrefix: "lychee-v"},
		{datasource: "github-releases", depName: "jqlang/jq", tagPrefix: "jq-"},
		{datasource: "github-releases", depName: "casey/just", tagPrefix: ""},
		{datasource: "github-releases", depName: "packcloser/curl", tagPrefix: "v"},
	} {
		found := false

		for _, got := range reads {
			if got.datasource == want.datasource && got.depName == want.depName && got.tagPrefix == want.tagPrefix {
				found = true
			}
		}

		if !found {
			t.Errorf(
				"no manager reads %s against %s with the tag prefix %q",
				want.depName,
				want.datasource,
				want.tagPrefix,
			)
		}
	}
}

// names reports whether the rule is one for limen alone, by its name.
func (r limenRule) names() bool {
	return len(r.MatchDepNames) == 1 && r.MatchDepNames[0] == "farcloser/limen"
}

// TestRenovatePresetMovesLimenFromOneList: a repository carries limen as a
// hermetic pin and as its callers' `uses:` reference, and the two are
// proposed in one pull request. The reference follows limen's tags; a pin
// read against its releases as well comes apart from it in a run that falls
// between a tag and its release. So the pin is read against the tags alone,
// and the group waits, from the tag, for the release's assets.
func TestRenovatePresetMovesLimenFromOneList(t *testing.T) {
	t.Parallel()

	var preset struct {
		CustomManagers []pinManager `json:"customManagers"`
		PackageRules   []limenRule  `json:"packageRules"`
	}

	if err := json.Unmarshal([]byte(limen.CanonicalRenovatePreset), &preset); err != nil {
		t.Fatal(err)
	}

	// The lists limen's pin is read against: the releases, by the manager of
	// every tool, and the tags, by its own.
	pinLists := map[string]int{}

	for _, got := range managersRead(t, preset.CustomManagers, limen.CanonicalProjectTools) {
		if got.depName == "farcloser/limen" {
			pinLists[got.datasource]++
		}
	}

	if len(pinLists) != 2 || pinLists["github-releases"] != 1 || pinLists["github-tags"] != 1 {
		t.Fatalf("limen's pin is read against %v, not once against the releases and once against the tags", pinLists)
	}

	var (
		atOnce   = -1
		group    = -1
		releases = -1
	)

	for index, rule := range preset.PackageRules {
		switch {
		case rule.MinimumReleaseAge == "0 days" && len(rule.MatchDepNames) == 1 &&
			strings.Contains(rule.MatchDepNames[0], "forkcloser|"):
			atOnce = index
		case rule.names() && rule.GroupName == "limen":
			group = index
		case rule.names() && rule.Enabled != nil && !*rule.Enabled:
			releases = index
		case rule.names():
			t.Errorf("rule %d names limen and is neither its group nor the one that turns a list off", index)
		}
	}

	if atOnce < 0 || group < 0 || releases < 0 {
		t.Fatalf("the preset lacks a rule: own releases at once %d, the limen group %d, limen's releases off %d",
			atOnce, group, releases)
	}

	off := preset.PackageRules[releases]
	if len(off.MatchManagers) != 1 || off.MatchManagers[0] != "custom.regex" ||
		len(off.MatchDatasources) != 1 || off.MatchDatasources[0] != "github-releases" ||
		len(off.MatchFileNames) != 0 {
		t.Errorf(
			"the rule that is off for limen takes managers %v, lists %v and files %v, not the pin read against the releases, wherever it is",
			off.MatchManagers,
			off.MatchDatasources,
			off.MatchFileNames,
		)
	}

	together := preset.PackageRules[group]
	if len(together.MatchManagers) != 0 || len(together.MatchDatasources) != 0 || len(together.MatchFileNames) != 0 {
		t.Errorf("the limen group takes managers %v, lists %v and files %v, not the pin and the callers alike",
			together.MatchManagers, together.MatchDatasources, together.MatchFileNames)
	}

	// Rules merge in order and the last match wins: before the own-releases
	// rule, the group's wait is that rule's none.
	if group < atOnce {
		t.Errorf(
			"the limen group is rule %d, before the own-releases rule %d, whose release age replaces its own",
			group,
			atOnce,
		)
	}

	wait, found := strings.CutSuffix(together.MinimumReleaseAge, " minutes")

	minutes, err := strconv.Atoi(wait)
	if !found || err != nil {
		t.Fatalf("the limen group waits %q, not a number of minutes", together.MinimumReleaseAge)
	}

	// A release's assets are published a couple of minutes after its tag.
	if minutes < 10 || minutes > 60 {
		t.Errorf(
			"the limen group waits %d minutes from the tag: under ten the assets may not be there, over an hour a fix waits for nothing",
			minutes,
		)
	}
}

// takesName reads a rule's matchDepNames as Renovate does: an entry is a
// name or a regular expression between slashes, a leading bang negates it,
// and a name is taken when one of the positive entries matches it and none
// of the negated ones does.
func (r limenRule) takesName(t *testing.T, name string) bool {
	t.Helper()

	taken := false

	for _, entry := range r.MatchDepNames {
		pattern, negated := strings.CutPrefix(entry, "!")

		matched := pattern == name
		if strings.HasPrefix(pattern, "/") && strings.HasSuffix(pattern, "/") {
			matched = regexp.MustCompile(pattern[1 : len(pattern)-1]).MatchString(name)
		}

		switch {
		case matched && negated:
			return false
		case matched:
			taken = true
		}
	}

	return taken
}

// off reports whether the rule turns proposals off.
func (r limenRule) off() bool {
	return r.Enabled != nil && !*r.Enabled
}

// TestRenovatePresetProposesNothingForAMovedModule: a module of ours that
// changed its path leaves its old one's repository where Renovate finds it,
// and a requirement on the old path, bumped to a commit whose go.mod names
// the new one, is a pull request go refuses for good. Each old path is
// named, with whatever major version follows it; the path a module moved to
// is proposed as any other of ours.
func TestRenovatePresetProposesNothingForAMovedModule(t *testing.T) {
	t.Parallel()

	var preset struct {
		PackageRules []limenRule `json:"packageRules"`
	}

	if err := json.Unmarshal([]byte(limen.CanonicalRenovatePreset), &preset); err != nil {
		t.Fatal(err)
	}

	var moved []limenRule

	for _, rule := range preset.PackageRules {
		if rule.off() && len(rule.MatchManagers) == 1 && rule.MatchManagers[0] == "gomod" &&
			len(rule.MatchFileNames) == 0 {
			moved = append(moved, rule)
		}
	}

	if len(moved) != 1 {
		t.Fatalf("%d rules turn a Go module off wherever it is required, want one", len(moved))
	}

	rule := moved[0]

	// Old path, and the one the module declares now.
	for old, current := range map[string]string{
		"github.com/forkcloser/go-upnp":   "go.farcloser.world/upnp",
		"github.com/forkcloser/xos":       "go.farcloser.world/xos",
		"github.com/forkcloser/erofs":     "github.com/forkcloser/go-erofs",
		"github.com/forkcloser/vz":        "github.com/forkcloser/go-vz",
		"github.com/forkcloser/xz":        "github.com/forkcloser/go-xz/v2",
		"github.com/farcloser/godolint":   "github.com/forkcloser/godolint",
		"github.com/farcloser/agar":       "github.com/mycophonic/agar",
		"github.com/farcloser/primordium": "github.com/mycophonic/primordium",
	} {
		if !rule.takesName(t, old) {
			t.Errorf("%s moved to %s and is still proposed", old, current)
		}

		if !rule.takesName(t, old+"/v2") {
			t.Errorf("%s/v2 is still proposed: a major version is part of the old path", old)
		}

		if rule.takesName(t, current) {
			t.Errorf("%s is where %s moved to, and nothing is proposed for it", current, old)
		}

		if rule.takesName(t, old+"-next") || rule.takesName(t, old+"/sub") {
			t.Errorf("the entry for %s takes a module that only begins with it", old)
		}
	}

	if len(rule.MatchDepNames) != 8 {
		t.Errorf("the rule names %d paths, and the test knows 8: %v", len(rule.MatchDepNames), rule.MatchDepNames)
	}
}
