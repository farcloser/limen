package limen_test

import (
	"encoding/json"
	"regexp"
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

	var atOnce, aquaTools, goModules, rebuilds *presetRule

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
		case rule.GroupName == "aqua tools":
			aquaTools = rule
		case rule.GroupName == "go modules":
			goModules = rule
		case strings.HasPrefix(rule.Versioning, "regex:"):
			rebuilds = rule
		}
	}

	if atOnce == nil || aquaTools == nil || goModules == nil || rebuilds == nil {
		t.Fatalf(
			"the preset lacks one of the four rules that name our organizations: at once %v, aqua tools %v, go modules %v, rebuild tags %v",
			atOnce != nil,
			aquaTools != nil,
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

		if aquaTools.matches(t, name) {
			t.Errorf("%s is one of ours, and the aqua tools group takes it", name)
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

		if !aquaTools.matches(t, name) {
			t.Errorf("%s is a third party's, and the aqua tools group leaves it out", name)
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
