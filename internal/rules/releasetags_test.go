package rules_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/farcloser/limen/internal/rules"
)

// releasingThing is a Go repository whose release configuration has builds,
// and rest after them. It has no command under cmd/: a build the reader does
// not see must fail on its tags, not as a command that does not ship.
func releasingThing(builds, rest string) map[string]string {
	return releasing(goRepoFiles(), builds+rest)
}

// tagsCase is a release configuration and the line the finding quotes, ""
// for a pass; unread is the line the finding also quotes as the one that
// reads as an anchor, an alias or a merge key, "" when the file has none.
type tagsCase struct {
	name   string
	builds string
	rest   string
	want   string
	unread string
}

const thing = "  - id: thing\n    main: ./cmd/thing\n"

// TestReleaseTagsStayOnLinux: a .release-go.yaml that names netgo or osusergo
// anywhere but on a Linux target fails the workflows rule, which quotes the
// line, and fix reports the same as an advisory; the tags in an override for
// Linux, or in a build whose targets are all Linux, pass, and so does any
// other tag anywhere.
func TestReleaseTagsStayOnLinux(t *testing.T) {
	t.Parallel()

	for _, testCase := range slices.Concat(tagsOffLinux(), tagsUnread(), tagsOnLinux()) {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			dir := writeRepo(t, releasingThing(testCase.builds, testCase.rest))
			finding := findingByRule(rules.Check(dir, rules.DefaultPolicy()), "workflows")

			var advisory string

			for _, o := range outcomesFor(
				rules.Fix(t.Context(), dir, rules.FixOptions{Policy: rules.DefaultPolicy()}),
				"workflows",
			) {
				if o.Action == rules.ActionAdvisory {
					advisory = o.Message
				}
			}

			if testCase.want == "" {
				if !finding.OK() || advisory != "" {
					t.Fatalf("want a pass, got %+v, advisory %q", finding, advisory)
				}

				return
			}

			if finding.OK() || finding.Path != ".release-go.yaml" ||
				!strings.Contains(finding.Message, "(`"+testCase.want+"`)") {
				t.Fatalf("want a finding that quotes %q, got %+v", testCase.want, finding)
			}

			unread, _, _ := strings.Cut(after(finding.Message, "an anchor, an alias or a merge key (`"), "`)")
			if unread != testCase.unread {
				t.Fatalf("want the unread line %q, got %q in %q", testCase.unread, unread, finding.Message)
			}

			if advisory != finding.Message {
				t.Fatalf("fix should report the same as an advisory, got %q", advisory)
			}
		})
	}
}

// after is what follows marker in text; "" when text has no marker.
func after(text, marker string) string {
	_, rest, _ := strings.Cut(text, marker)

	return rest
}

// tagsOffLinux: the tags where a target that is not Linux takes them, in
// each spelling goreleaser accepts.
func tagsOffLinux() []tagsCase {
	return []tagsCase{
		{
			name:   "a block list, the default systems",
			builds: thing + "    tags:\n      - netgo\n      - osusergo\n",
			want:   "- netgo",
		},
		{
			name:   "items at the key's indentation",
			builds: thing + "    tags:\n    - osusergo\n",
			want:   "- osusergo",
		},
		{
			name:   "a flow list, systems listed",
			builds: thing + "    goos:\n      - linux\n      - darwin\n    tags: [osusergo] # a flow list\n",
			want:   "tags: [osusergo] # a flow list",
		},
		{
			name:   "one string",
			builds: thing + "    tags: netgo osusergo\n",
			want:   "tags: netgo osusergo",
		},
		{
			name:   "one entry for both",
			builds: thing + "    tags:\n      - netgo,osusergo\n",
			want:   "- netgo,osusergo",
		},
		{
			name:   "a flow list over several lines",
			builds: thing + "    tags: [\n      netgo,\n      osusergo,\n    ]\n",
			want:   "netgo,",
		},
		{
			name:   "a space before the colon",
			builds: thing + "    tags : [netgo]\n",
			want:   "tags : [netgo]",
		},
		{
			name:   "an anchor",
			builds: thing + "    tags: &t [netgo]\n",
			want:   "tags: &t [netgo]",
			unread: "tags: &t [netgo]",
		},
		{
			name:   "flags, the tags as the next argument",
			builds: thing + "    flags:\n      - -tags\n      - netgo\n",
			want:   "- netgo",
		},
		{
			name:   "flags, two dashes",
			builds: thing + "    flags:\n      - --tags=netgo\n",
			want:   "- --tags=netgo",
		},
		{
			name:   "flags, quoted",
			builds: thing + "    flags:\n      - \"-tags=sqlite,netgo\"\n",
			want:   "- \"-tags=sqlite,netgo\"",
		},
		{
			name:   "flags, one string",
			builds: thing + "    flags: -tags=netgo\n",
			want:   "flags: -tags=netgo",
		},
		{
			name:   "GOFLAGS of the build's environment",
			builds: thing + "    env:\n      - GOFLAGS=-tags=netgo\n",
			want:   "- GOFLAGS=-tags=netgo",
		},
		{
			name:   "GOFLAGS of every build's environment",
			builds: thing,
			rest:   "\nenv:\n  - GOFLAGS=-tags=osusergo\n",
			want:   "- GOFLAGS=-tags=osusergo",
		},
		{
			name: "an override for another system",
			builds: thing + `    goos: [linux, darwin]
    overrides:
      - goos: linux
        goarch: amd64
        tags:
          - netgo
      - goos: darwin
        goarch: arm64
        tags: netgo
`,
			want: "tags: netgo",
		},
		{
			name:   "targets listed",
			builds: thing + "    targets:\n      - linux_amd64_v1\n      - darwin_arm64\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
		{
			name:   "a first-class set",
			builds: thing + "    targets: [go_first_class]\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
		{
			name:   "targets over a Linux goos",
			builds: thing + "    goos: [linux]\n    targets: [darwin_arm64]\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
		{
			name:   "the second build",
			builds: thing + "  - main: ./cmd/thing\n    binary: other\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
	}
}

// tagsUnread: a configuration the reader does not see in full is a finding,
// never a pass, the build being for Linux alone or not.
func tagsUnread() []tagsCase {
	return []tagsCase{
		{
			name:   "the item's dash on a line of its own",
			builds: "  -\n    id: thing\n    main: ./cmd/thing\n    goos: [linux]\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
		{
			name:   "systems over several lines",
			builds: thing + "    goos: [linux,\n      darwin]\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
		{
			name:   "systems with a space before the colon",
			builds: thing + "    goos: [linux]\n    targets : [darwin_arm64]\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
		{
			name:   "systems from a template",
			builds: thing + "    goos:\n      - \"{{ .Env.SYSTEM }}\"\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
		{
			name:   "a merge key",
			builds: thing + "    <<: *defaults\n    goos: [linux]\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
			unread: "<<: *defaults",
		},
		{
			name: "an override whose dash is on a line of its own",
			builds: thing + `    overrides:
      -
        goos: linux
        goarch: amd64
        tags: [netgo]
`,
			want: "tags: [netgo]",
		},
		{
			name: "a Linux build's anchor, merged into a build for darwin",
			builds: "  - &linux\n    id: thing\n    main: ./cmd/thing\n    goos: [linux]\n    tags: [netgo]\n" +
				"  - <<: *linux\n    id: other\n    goos: [darwin]\n",
			want:   "tags: [netgo]",
			unread: "- &linux",
		},
		{
			name: "a Linux build's tags, aliased in a build for darwin",
			builds: thing + "    goos: [linux]\n    tags: &t [netgo]\n" +
				"  - id: other\n    main: ./cmd/thing\n    goos: [darwin]\n    tags: *t\n",
			want:   "tags: &t [netgo]",
			unread: "tags: &t [netgo]",
		},
		{
			name: "a Linux override's tags, aliased in an override for darwin",
			builds: thing + `    overrides:
      - goos: linux
        goarch: amd64
        tags: &t [netgo]
      - goos: darwin
        goarch: arm64
        tags: *t
`,
			want:   "tags: &t [netgo]",
			unread: "tags: &t [netgo]",
		},
		{
			name: "a Linux override's anchor, merged into an override for darwin",
			builds: thing + `    overrides:
      - &o
        goos: linux
        goarch: arm64
        tags: [netgo]
      - <<: *o
        goos: darwin
`,
			want:   "tags: [netgo]",
			unread: "- &o",
		},
		{
			name:   "targets under a quoted key",
			builds: thing + "    goos: [linux]\n    \"targets\": [darwin_arm64]\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
		{
			name: "an override with a quoted key",
			builds: thing + `    overrides:
      - goos: linux
        "goarch": amd64
        tags: [netgo]
`,
			want: "tags: [netgo]",
		},
		{
			name: "an anchor elsewhere in the file",
			builds: thing + `    overrides:
      - goos: linux
        goarch: amd64
        tags: [netgo]
`,
			rest:   "\narchives:\n  - id: a\n    files: &files [LICENSE]\n",
			want:   "tags: [netgo]",
			unread: "files: &files [LICENSE]",
		},
		{
			name: "an anchor and an alias against a flow mapping's colon",
			builds: thing + "    goos: [linux]\n" +
				"    overrides: [{\"goos\":\"linux\",\"goarch\":\"amd64\",\"tags\":&t [netgo]}]\n" +
				"  - id: other\n    main: ./cmd/thing\n    goos: [darwin]\n" +
				"    overrides: [{\"goos\":\"darwin\",\"goarch\":\"arm64\",\"tags\":*t}]\n",
			want:   `overrides: [{"goos":"linux","goarch":"amd64","tags":&t [netgo]}]`,
			unread: `overrides: [{"goos":"linux","goarch":"amd64","tags":&t [netgo]}]`,
		},
		{
			name: "text that reads as an anchor",
			builds: thing + `    overrides:
      - goos: linux
        goarch: amd64
        tags: [netgo]
`,
			rest:   "\nrelease:\n  footer: |\n    Built by R &D for you.\n",
			want:   "tags: [netgo]",
			unread: "Built by R &D for you.",
		},
		{
			name: "a build for darwin after a bare carriage return",
			builds: thing + "    goos: [linux]\n    tags: [netgo]\r" +
				"  - id: other\r    main: ./cmd/thing\r    goos: [darwin]\r    tags: [netgo]\n",
			want: "tags: [netgo]",
		},
		{
			name: "an anchor and its alias after a line separator",
			builds: thing + "    goos: [linux]\n    tags: [\u2028&t netgo]\n" +
				"  - id: other\n    main: ./cmd/thing\n    goos: [darwin]\n    tags: [\u2028*t]\n",
			want:   "&t netgo]",
			unread: "&t netgo]",
		},
		{
			name: "an anchor and its alias after a next line",
			builds: thing + "    goos: [linux]\n    tags: [\u0085&t netgo]\n" +
				"  - id: other\n    main: ./cmd/thing\n    goos: [darwin]\n    tags: [\u0085*t]\n",
			want:   "&t netgo]",
			unread: "&t netgo]",
		},
		{
			name: "a paragraph separator between an anchor and its value",
			builds: thing + "    goos: [linux]\n    tags: [ &t\u2029netgo ]\n" +
				"  - id: other\n    main: ./cmd/thing\n    goos: [darwin]\n    tags: [ *t\u2029]\n",
			want:   "netgo ]",
			unread: "tags: [ &t",
		},
		{
			name:   "builds with a space before the colon",
			builds: "",
			rest:   "\nbuilds :\n" + thing + "    goos: [linux]\n    tags: [netgo]\n",
			want:   "tags: [netgo]",
		},
	}
}

// tagsOnLinux: what passes.
func tagsOnLinux() []tagsCase {
	return []tagsCase{
		{
			name: "overrides for the Linux targets alone",
			builds: thing + `    goos:
      - linux
      - darwin
      - windows
    goarch:
      - amd64
      - arm64
    tags:
      - timetzdata
    overrides:
      - goos: linux
        goarch: amd64
        tags:
          - timetzdata
          - netgo
          - osusergo
      - goos: "linux" # quoted
        goarch: arm64
        tags: [timetzdata, netgo, osusergo]
`,
		},
		{
			name: "a shell operator and a quoted glob are no anchor",
			builds: thing + `    hooks:
      pre:
        - sh -c "true && true"
    overrides:
      - goos: linux
        goarch: amd64
        tags: [netgo]
`,
			rest: "\narchives:\n  - id: a\n    files:\n      - \"*.md\"\n",
		},
		{
			name: "lines ended by a carriage return and a line feed",
			builds: strings.ReplaceAll(
				thing+"    overrides:\n      - goos: linux\n        goarch: amd64\n        tags: [netgo]\n",
				"\n",
				"\r\n",
			),
		},
		{
			name: "emphasis in a block of text is no alias",
			builds: thing + `    overrides:
      - goos: linux
        goarch: amd64
        tags: [netgo]
`,
			rest: "\nrelease:\n  header: |\n    *Thanks* for reading the notes.\n    **Full** list below, a*b and *.txt too.\n",
		},
		{
			name:   "a build for Linux alone",
			builds: thing + "    goos: [linux]\n    tags: netgo osusergo\n    flags:\n      - -tags=netgo\n",
		},
		{
			name:   "Linux targets alone",
			builds: thing + "    targets:\n      - linux_amd64_v1\n      - linux_arm64_v8.0\n    tags: [netgo]\n",
		},
		{
			name:   "another tag, on every system",
			builds: thing + "    tags: [sqlite_omit_load_extension, netgopher]\n    flags: [-tags=timetzdata]\n",
		},
		{
			name:   "a comment that names them",
			builds: thing + "    # netgo and osusergo: on the Linux targets alone.\n    goos: [darwin] # not netgo\n",
		},
		{
			name:   "no tag",
			builds: thing,
		},
	}
}
