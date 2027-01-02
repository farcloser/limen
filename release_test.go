package limen_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go.farcloser.world/xos"
)

// releaseGoMinimal is a goreleaser configuration that builds, archives,
// checksums and publishes nothing: what is left is the tag handling.
const releaseGoMinimal = `version: 2
project_name: rebuild
builds:
  - skip: true
archives: []
checksum:
  disable: true
release:
  disable: true
changelog:
  disable: true
`

// releaseRepo is releaseTree with its one commit tagged tag.
func releaseRepo(t *testing.T, tag string) string {
	t.Helper()

	dir := releaseTree(t)
	run(t, dir, nil, "git", "tag", tag)

	return dir
}

// releaseTree makes a git repository carrying this checkout's .limen/just/
// recipes, a .justfile that imports them and releaseGoMinimal, committed,
// with an origin goreleaser reads and never reaches, and returns its path.
func releaseTree(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	if err := xos.CopyFS(filepath.Join(dir, ".limen", "just"), xos.DirFS(filepath.Join(".limen", "just"))); err != nil {
		t.Fatal(err)
	}

	for name, content := range map[string]string{
		".justfile":        "import '.limen/just/main.just'\n",
		".release-go.yaml": releaseGoMinimal,
		".gitignore":       ".build/\n",
	} {
		if err := xos.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"remote", "add", "origin", "https://github.com/example/rebuild.git"},
		{"add", "-A"},
		{"commit", "-q", "-m", "release fixture"},
	} {
		run(t, dir, nil, "git", args...)
	}

	return dir
}

// toolEnv isolates git from the machine's configuration (a signing key, a
// hook path), names the committer, and points hermetic at this checkout's
// toolset, which the fixture does not carry.
func toolEnv(t *testing.T) []string {
	t.Helper()

	project, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}

	return []string{
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=limen", "GIT_AUTHOR_EMAIL=limen@invalid",
		"GIT_COMMITTER_NAME=limen", "GIT_COMMITTER_EMAIL=limen@invalid",
		"HERMETIC_PROJECT=" + project,
	}
}

func run(t *testing.T, dir string, env []string, name string, args ...string) {
	t.Helper()

	if out, err := command(t, dir, env, name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

func command(t *testing.T, dir string, env []string, name string, args ...string) *exec.Cmd {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = dir

	cmd.Env = append(append(os.Environ(), toolEnv(t)...), env...)

	return cmd
}

// requireUnix skips on Windows: the release lane runs on Linux and macOS.
func requireUnix(t *testing.T) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("the release lane runs on Linux and macOS")
	}
}

// TestReleaseCIPublishesRebuildTag: the workflow half of the release recipe
// takes a fork's rebuild tag (vX.Y.Z.N) through the pinned goreleaser as it
// takes a plain version tag.
func TestReleaseCIPublishesRebuildTag(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	for _, tag := range []string{"v1.2.3.4", "v1.2.3"} {
		run(
			t,
			releaseRepo(t, tag),
			append(ciEnv(tag), github(t, http.StatusOK).env...),
			"just",
			"do",
			"release",
			"--ci",
		)
	}
}

// published is one release as GitHub lists it.
type published struct {
	Tag   string `json:"tag_name"` //nolint:tagliatelle // The name is GitHub's.
	Draft bool   `json:"draft"`
}

// asked is the body of a request for a release's notes or for its page, as
// far as the tests read it.
type asked struct {
	Tag        string `json:"tag_name"`          //nolint:tagliatelle // The name is GitHub's.
	Previous   string `json:"previous_tag_name"` //nolint:tagliatelle // The name is GitHub's.
	Prerelease bool   `json:"prerelease"`
	Generate   bool   `json:"generate_release_notes"` //nolint:tagliatelle // The name is GitHub's.
}

// hub is a stand-in for GitHub's API: the environment that sends the pinned
// gh to it, and what it was asked for.
type hub struct {
	env []string

	lock sync.Mutex
	// notes and pages are the requests for a release's notes and for its
	// page, in the order received.
	notes, pages []asked
}

// take answers a request with status and body, and keeps what it asked.
func (h *hub) take(t *testing.T, into *[]asked, status int, body string) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		var request asked
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}

		h.lock.Lock()

		*into = append(*into, request)
		h.lock.Unlock()

		answer(t, w, status, body)
	}
}

// received is the requests for notes and for pages so far.
func (h *hub) received() (notes, pages []asked) {
	h.lock.Lock()
	defer h.lock.Unlock()

	return append([]asked(nil), h.notes...), append([]asked(nil), h.pages...)
}

func answer(t *testing.T, w http.ResponseWriter, status int, body string) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if _, err := io.WriteString(w, body); err != nil {
		t.Error(err)
	}
}

// pinned has the tools the release recipe runs installed before any test
// sends gh to a stand-in. hermetic installs a tool at its first use and
// verifies it with a gh of its own, which reads the same configuration: under
// a stand-in's, on a machine whose store does not hold the tool yet, that
// verification asks the stand-in for Sigstore's trust root and the install
// fails. A tool the recipe comes to run is added here.
var pinned sync.Once //nolint:gochecknoglobals // One install for the test binary.

// github stands in for GitHub's API as far as the release recipe reads it.
// The list of the fixture's releases is answered with status and releases.
// The lane without goreleaser asks more: the open pull requests, of which
// there are none, and the pushed tag, which is there (both GraphQL); the
// release's page, which is not; then its notes and its page, both kept. The
// pinned gh sends every request to a unix socket its configuration names, in
// the clear, so the hub's environment is all it takes to reach this one.
func github(t *testing.T, status int, releases ...published) *hub {
	t.Helper()

	pinned.Do(func() {
		for _, tool := range []string{"gh", "goreleaser"} {
			run(t, ".", nil, tool, "--version")
		}
	})

	//nolint:usetesting // A socket's path is at most 104 bytes on macOS, and t.TempDir spends them on the test's name.
	dir, err := os.MkdirTemp("", "gh")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	socket := filepath.Join(dir, "api")

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/example/rebuild/releases", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)

		if status != http.StatusOK {
			return
		}

		if releases == nil {
			releases = []published{}
		}

		if err := json.NewEncoder(w).Encode(releases); err != nil {
			t.Error(err)
		}
	})

	stand := &hub{}

	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Query string `json:"query"`
		}

		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}

		if strings.Contains(request.Query, "pullRequests") {
			answer(t, w, http.StatusOK, `{"data":{"repository":{"pullRequests":`+
				`{"totalCount":0,"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}`)

			return
		}

		answer(t, w, http.StatusOK, `{"data":{"repository":{"ref":{"id":"pushed"}}}}`)
	})
	mux.HandleFunc("GET /repos/example/rebuild/releases/tags/{tag}", func(w http.ResponseWriter, _ *http.Request) {
		answer(t, w, http.StatusNotFound, `{"message":"Not Found"}`)
	})
	mux.HandleFunc("POST /repos/example/rebuild/releases/generate-notes",
		stand.take(t, &stand.notes, http.StatusOK, `{"name":"generated","body":"generated"}`))
	mux.HandleFunc("POST /repos/example/rebuild/releases",
		stand.take(t, &stand.pages, http.StatusCreated, `{"html_url":"https://github.com/example/rebuild/releases"}`))

	server := &http.Server{Handler: mux, ReadHeaderTimeout: time.Minute}

	go func() { _ = server.Serve(listener) }()

	t.Cleanup(func() { _ = server.Close() })

	if err := xos.WriteFile(
		filepath.Join(dir, "config.yml"),
		[]byte("http_unix_socket: "+socket+"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	stand.env = []string{"GH_CONFIG_DIR=" + dir, "GH_NO_UPDATE_NOTIFIER=1"}

	return stand
}

// colours matches the escape sequences a program colours its output with.
var colours = regexp.MustCompile("\x1b\\[[0-9;]*m")

// TestReleaseNotesStart: the notes of a release start at the highest version,
// among the tags it descends from, whose release is published, and a final
// release counts final ones alone. goreleaser is told, and says in its log
// which tag it starts from.
func TestReleaseNotesStart(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	for name, test := range map[string]struct {
		// history is the tags the release descends from, oldest first, one
		// commit each; aside is a tag on a branch cut from the first commit,
		// which the release does not descend from.
		history  []string
		aside    string
		releases []published
		tag      string
		// want is the start, empty when goreleaser is left to choose.
		want string
	}{
		"a final release starts at the last final one, past its own release candidates": {
			history:  []string{"v1.0.0", "v1.1.0-rc.1", "v1.1.0-rc.2"},
			releases: []published{{Tag: "v1.0.0"}, {Tag: "v1.1.0-rc.1"}, {Tag: "v1.1.0-rc.2"}},
			tag:      "v1.1.0",
			want:     "v1.0.0",
		},
		"a prerelease starts at the last release of any kind": {
			history:  []string{"v1.0.0", "v1.1.0-rc.1", "v1.1.0-rc.2", "v1.1.0-rc.10"},
			releases: []published{{Tag: "v1.0.0"}, {Tag: "v1.1.0-rc.1"}, {Tag: "v1.1.0-rc.2"}, {Tag: "v1.1.0-rc.10"}},
			tag:      "v1.1.0-rc.11",
			want:     "v1.1.0-rc.10",
		},
		"a prerelease starts at a final release when that is the last": {
			history:  []string{"v1.0.0-rc.1", "v1.0.0"},
			releases: []published{{Tag: "v1.0.0-rc.1"}, {Tag: "v1.0.0"}},
			tag:      "v1.1.0-rc.1",
			want:     "v1.0.0",
		},
		"a tag whose release never came out is skipped, and so is a draft": {
			history:  []string{"v1.0.0", "v1.0.1", "v1.0.2"},
			releases: []published{{Tag: "v1.0.0"}, {Tag: "v1.0.2", Draft: true}},
			tag:      "v1.0.3",
			want:     "v1.0.0",
		},
		"a release on another line is not where this one starts": {
			history:  []string{"v1.0.0", "v2.0.0"},
			aside:    "v2.0.1",
			releases: []published{{Tag: "v1.0.0"}, {Tag: "v2.0.0"}, {Tag: "v2.0.1"}},
			tag:      "v2.1.0",
			want:     "v2.0.0",
		},
		"a rebuild starts at the rebuild before it": {
			history:  []string{"v1.0.0", "v1.0.0.1"},
			releases: []published{{Tag: "v1.0.0"}, {Tag: "v1.0.0.1"}},
			tag:      "v1.0.0.2",
			want:     "v1.0.0.1",
		},
		"a release after a rebuild starts at the rebuild": {
			history:  []string{"v1.0.0", "v1.0.0.1"},
			releases: []published{{Tag: "v1.0.0"}, {Tag: "v1.0.0.1"}},
			tag:      "v1.0.1",
			want:     "v1.0.0.1",
		},
		"with no release published, the start is goreleaser's": {
			history: []string{"v1.0.0"},
			tag:     "v1.0.1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := releaseTree(t)

			for at, tag := range test.history {
				if at > 0 {
					run(t, dir, nil, "git", "commit", "-q", "--allow-empty", "-m", tag)
				}

				run(t, dir, nil, "git", "tag", tag)
			}

			if test.aside != "" {
				run(t, dir, nil, "git", "checkout", "-q", "-b", "aside", test.history[0])
				run(t, dir, nil, "git", "commit", "-q", "--allow-empty", "-m", test.aside)
				run(t, dir, nil, "git", "tag", test.aside)
				run(t, dir, nil, "git", "checkout", "-q", "main")
			}

			run(t, dir, nil, "git", "commit", "-q", "--allow-empty", "-m", test.tag)
			run(t, dir, nil, "git", "tag", test.tag)

			env := append(ciEnv(test.tag), github(t, http.StatusOK, test.releases...).env...)

			out, err := command(t, dir, env, "just", "do", "release", "--ci").CombinedOutput()
			if err != nil {
				t.Fatalf("the release failed: %v\n%s", err, out)
			}

			want := test.want
			if want == "" {
				// The tag before, published or not: goreleaser's own choice.
				want = test.history[len(test.history)-1]
			}

			// Read without its colours: goreleaser colours the names on a
			// runner (CI is set) and on a terminal, and not into a pipe
			// elsewhere.
			said := "previous=" + want + " current=" + test.tag
			if !strings.Contains(colours.ReplaceAllString(string(out), ""), said) {
				t.Errorf("goreleaser should say %q:\n%s", said, out)
			}
		})
	}
}

// TestReleaseRefusesWithoutTheReleaseList: a release whose notes would start
// at a guess is not published; the run is retried.
func TestReleaseRefusesWithoutTheReleaseList(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	const tag = "v1.2.3"

	env := append(ciEnv(tag), github(t, http.StatusInternalServerError).env...)

	out, err := command(t, releaseRepo(t, tag), env, "just", "do", "release", "--ci").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "could not list the published releases") {
		t.Errorf("a release with no list of the published ones should refuse: %v\n%s", err, out)
	}
}

// tagOnly makes releaseTree a repository that releases a tag and nothing
// else, on the human's machine: no goreleaser configuration, the commits of
// history each tagged, then one more, tagged tag. Both pushes land in a bare
// repository beside it, while origin stays GitHub's for gh. It returns the
// repository and that bare one.
func tagOnly(t *testing.T, history []string, tag string) (dir, origin string) {
	t.Helper()

	dir = releaseTree(t)
	origin = t.TempDir()

	run(t, origin, nil, "git", "init", "-q", "--bare")
	run(t, dir, nil, "git", "config", "url."+origin+".pushInsteadOf", "https://github.com/example/rebuild.git")
	run(t, dir, nil, "git", "rm", "-q", ".release-go.yaml")

	for _, earlier := range history {
		run(t, dir, nil, "git", "commit", "-q", "--allow-empty", "-m", earlier)
		run(t, dir, nil, "git", "tag", earlier)
	}

	run(t, dir, nil, "git", "commit", "-q", "--allow-empty", "-m", tag)

	// The recipe signs the tag with the human's key, and reuses one already
	// on HEAD when it carries a signature, which it does not verify: the
	// test has no key, and this tag carries a block that is none.
	head, err := command(t, dir, nil, "git", "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}

	mktag := command(t, dir, nil, "git", "mktag")
	mktag.Stdin = strings.NewReader("object " + string(head) + "type commit\ntag " + tag +
		"\ntagger limen <limen@invalid> 0 +0000\n\n" + tag +
		"\n-----BEGIN SSH SIGNATURE-----\nnone\n-----END SSH SIGNATURE-----\n")

	object, err := mktag.Output()
	if err != nil {
		t.Fatal(err)
	}

	run(t, dir, nil, "git", "update-ref", "refs/tags/"+tag, strings.TrimSpace(string(object)))

	return dir, origin
}

// TestReleaseTagOnlyNotesStart: where no goreleaser runs, the recipe makes
// the release's page itself, and names the same start to gh.
func TestReleaseTagOnlyNotesStart(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	for name, test := range map[string]struct {
		history  []string
		releases []published
		tag      string
		// want is the start, empty when none is named and GitHub chooses.
		want       string
		prerelease bool
	}{
		"a final release starts at the last final one, past its own release candidates": {
			history:  []string{"v1.0.0", "v1.1.0-rc.1"},
			releases: []published{{Tag: "v1.0.0"}, {Tag: "v1.1.0-rc.1"}},
			tag:      "v1.1.0",
			want:     "v1.0.0",
		},
		"a prerelease starts at the last release of any kind": {
			history:    []string{"v1.0.0", "v1.1.0-rc.1"},
			releases:   []published{{Tag: "v1.0.0"}, {Tag: "v1.1.0-rc.1"}},
			tag:        "v1.1.0-rc.2",
			want:       "v1.1.0-rc.1",
			prerelease: true,
		},
		"with a draft alone, no start is named": {
			history:  []string{"v1.0.0"},
			releases: []published{{Tag: "v1.0.0", Draft: true}},
			tag:      "v1.0.1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir, origin := tagOnly(t, test.history, test.tag)
			stand := github(t, http.StatusOK, test.releases...)

			run(t, dir, append(stand.env, "GITHUB_TOKEN=unused"), "just", "do", "release", test.tag)
			run(t, origin, nil, "git", "rev-parse", "-q", "--verify", "refs/tags/"+test.tag)

			notes, pages := stand.received()
			if len(pages) != 1 || pages[0].Tag != test.tag || pages[0].Prerelease != test.prerelease {
				t.Fatalf("one page for %s, prerelease %t, should be asked for: %+v", test.tag, test.prerelease, pages)
			}

			if test.want == "" {
				if len(notes) != 0 || !pages[0].Generate {
					t.Errorf("the start should be left to GitHub: notes %+v, page %+v", notes, pages[0])
				}

				return
			}

			if len(notes) != 1 || notes[0].Tag != test.tag || notes[0].Previous != test.want {
				t.Errorf("the notes of %s should be asked for from %s: %+v", test.tag, test.want, notes)
			}
		})
	}
}

// TestReleaseTagOnlyRefusesWithoutTheReleaseList: on the lane without
// goreleaser the tag is pushed by the time the list is read. The refusal
// leaves no page, and the run after it resumes from the pushed tag.
func TestReleaseTagOnlyRefusesWithoutTheReleaseList(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	const tag = "v1.0.1"

	dir, origin := tagOnly(t, []string{"v1.0.0"}, tag)
	down := github(t, http.StatusInternalServerError)

	out, err := command(t, dir, append(down.env, "GITHUB_TOKEN=unused"), "just", "do", "release", tag).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "could not list the published releases") {
		t.Errorf("a release with no list of the published ones should refuse: %v\n%s", err, out)
	}

	run(t, origin, nil, "git", "rev-parse", "-q", "--verify", "refs/tags/"+tag)

	if notes, pages := down.received(); len(notes) != 0 || len(pages) != 0 {
		t.Errorf("a refused release should ask for no notes and no page: %+v, %+v", notes, pages)
	}

	up := github(t, http.StatusOK, published{Tag: "v1.0.0"})
	run(t, dir, append(up.env, "GITHUB_TOKEN=unused"), "just", "do", "release", tag)

	if notes, pages := up.received(); len(pages) != 1 || len(notes) != 1 || notes[0].Previous != "v1.0.0" {
		t.Errorf("the run after the refusal should make the page, its notes from v1.0.0: %+v, %+v", notes, pages)
	}
}

// ciEnv is the release lane's environment as the recipe reads it: the run
// is GitHub's, keyless signing is on, and the ref is the pushed tag.
func ciEnv(tag string) []string {
	return []string{
		"GITHUB_ACTIONS=true", "ACTIONS_ID_TOKEN_REQUEST_URL=https://token.invalid",
		"GITHUB_TOKEN=unused", "GITHUB_REF_NAME=" + tag,
		"GITHUB_EVENT_NAME=push", "GITHUB_REF_TYPE=tag",
	}
}

// TestReleaseCIRefusesEveryEventButATagPush: the workflow half publishes, so
// it runs for the push of a tag and for nothing else. A run started by hand
// on a tag has everything a release has (the tag on HEAD, the token, the
// signing identity) and is refused all the same: it is a dry run.
func TestReleaseCIRefusesEveryEventButATagPush(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	const tag = "v1.2.3"

	for name, event := range map[string][]string{
		"a manual run on the tag":   {"GITHUB_EVENT_NAME=workflow_dispatch", "GITHUB_REF_TYPE=tag"},
		"a manual run on a branch":  {"GITHUB_EVENT_NAME=workflow_dispatch", "GITHUB_REF_TYPE=branch", "GITHUB_REF_NAME=main"},
		"the push of a branch":      {"GITHUB_EVENT_NAME=push", "GITHUB_REF_TYPE=branch", "GITHUB_REF_NAME=main"},
		"a schedule":                {"GITHUB_EVENT_NAME=schedule", "GITHUB_REF_TYPE=branch", "GITHUB_REF_NAME=main"},
		"a published release":       {"GITHUB_EVENT_NAME=release", "GITHUB_REF_TYPE=tag"},
		"a run that names no event": {"GITHUB_EVENT_NAME=", "GITHUB_REF_TYPE="},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			env := append(ciEnv(tag), event...)

			out, err := command(t, releaseRepo(t, tag), env, "just", "do", "release", "--ci").CombinedOutput()
			if err == nil || !strings.Contains(string(out), "only the push of a tag does") {
				t.Errorf("%s must not publish: %v\n%s", name, err, out)
			}
		})
	}
}

// TestReleaseCIRebuildRefusesDirtyTree: on a rebuild tag the dirty-tree
// check goreleaser drops with --skip=validate is the recipe's own.
func TestReleaseCIRebuildRefusesDirtyTree(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	dir := releaseRepo(t, "v1.2.3.4")
	if err := xos.WriteFile(filepath.Join(dir, "stray"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := command(t, dir, ciEnv("v1.2.3.4"), "just", "do", "release", "--ci").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "working tree is dirty") {
		t.Errorf("a dirty tree should refuse a rebuild release: %v\n%s", err, out)
	}
}

// TestReleaseCIRebuildRefusesTagOffHead: on a rebuild tag the tag-at-HEAD
// check goreleaser drops is the recipe's own. A plain version tag on HEAD
// passes the lane's generic tag check, so only the recipe's check refuses.
func TestReleaseCIRebuildRefusesTagOffHead(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	dir := releaseRepo(t, "v1.2.3.4")
	run(t, dir, nil, "git", "commit", "-q", "--allow-empty", "-m", "later")
	run(t, dir, nil, "git", "tag", "v1.2.3")

	out, err := command(t, dir, ciEnv("v1.2.3.4"), "just", "do", "release", "--ci").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "is not on HEAD") {
		t.Errorf("a rebuild tag off HEAD should refuse: %v\n%s", err, out)
	}
}

// TestReleaseDryRunTakesRebuildTag: the local dry run takes a rebuild tag
// without the skip: goreleaser's snapshot mode reads the tag as a string
// (1.2.3.4-SNAPSHOT-<sha>) and only warns that it is not semver.
func TestReleaseDryRunTakesRebuildTag(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	run(t, releaseRepo(t, "v1.2.3.4"), nil, "just", "do", "release", "--local", "--dry-run")
}

// TestReleaseRebuildTagRefusesSuffix: a rebuild tag carries no prerelease,
// which goreleaser would not read from it.
func TestReleaseRebuildTagRefusesSuffix(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	out, err := command(t, releaseRepo(t, "v1.2.3"), nil, "just", "do", "release", "v1.2.3.4-rc.1").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "is not a version tag") {
		t.Errorf("v1.2.3.4-rc.1 should be refused as a version tag: %v\n%s", err, out)
	}
}

// TestGoreleaserRefusesRebuildTag holds the pinned goreleaser to the reason
// the release recipe skips its validation on a rebuild tag: it refuses one
// as semver. When a goreleaser bump accepts it, this fails, and the skip,
// which also drops goreleaser's own git checks, goes.
func TestGoreleaserRefusesRebuildTag(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	out, err := command(t, releaseRepo(t, "v1.2.3.4"), []string{"GITHUB_TOKEN=unused"},
		"goreleaser", "release", "--config", ".release-go.yaml", "--clean").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "as semver") {
		t.Errorf("goreleaser should refuse v1.2.3.4 as semver; if it now takes it, "+
			"drop --skip=validate from the release recipe: %v\n%s", err, out)
	}
}

// planJustfile is a project on the matrix release lane, as far as its plan
// goes: release-plan prints what the test hands it in PLAN, records the
// arguments it was given, and fails when told to.
const planJustfile = `import '.limen/just/main.just'

[positional-arguments]
release-plan *args:
    @printf '%s\n' "$#" "$@" > plan.args
    @if [ -n "${PLAN_FAILS:-}" ]; then exit 3; fi
    @printf '%s\n' "$PLAN"
`

// planRepo is releaseRepo with planJustfile.
func planRepo(t *testing.T) string {
	t.Helper()

	dir := releaseRepo(t, "v1.2.3")
	if err := xos.WriteFile(filepath.Join(dir, ".justfile"), []byte(planJustfile), 0o600); err != nil {
		t.Fatal(err)
	}

	return dir
}

// TestReleaseLegsPrintsThePlanOnOneLine: release-legs runs the project's
// release-plan with the arguments it was given and prints what the lane
// reads, the two lists on one line whatever the project's layout.
func TestReleaseLegsPrintsThePlanOnOneLine(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	const plan = `{
  "smoke": [{"runner": "macos-15", "leg": "darwin-arm64"}],
  "build": [{"leg": "linux-amd64", "runner": "ubuntu-24.04"}, {"leg": "wasm_1.x", "runner": "ubuntu-24.04-arm"}]
}`

	const want = `{"build":[{"leg":"linux-amd64","runner":"ubuntu-24.04"},{"leg":"wasm_1.x","runner":"ubuntu-24.04-arm"}],` +
		`"smoke":[{"runner":"macos-15","leg":"darwin-arm64"}]}` + "\n"

	for name, given := range map[string]struct {
		args []string
		want string
	}{
		"a dry run":  {nil, "0\n"},
		"a release":  {[]string{"1.2.3.4"}, "1\n1.2.3.4\n"},
		"as written": {[]string{"a b", "c"}, "2\na b\nc\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := planRepo(t)
			cmd := command(
				t,
				dir,
				[]string{"PLAN=" + plan},
				"just",
				append([]string{"do", "release-legs"}, given.args...)...,
			)

			var stderr strings.Builder

			cmd.Stderr = &stderr

			out, err := cmd.Output()
			if err != nil || string(out) != want {
				t.Errorf("release-legs: %v\ngot  %swant %s%s", err, out, want, stderr.String())
			}

			args, _ := xos.ReadFile(filepath.Join(dir, "plan.args"))
			if string(args) != given.want {
				t.Errorf("release-plan was given %q, want %q", args, given.want)
			}
		})
	}
}

// TestReleaseLegsHoldsThePlanToItsShape: what the lane turns into runners
// and job names is data of one shape, or no job starts.
func TestReleaseLegsHoldsThePlanToItsShape(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	const one = `{"leg": "all", "runner": "ubuntu-24.04"}`

	for name, given := range map[string]struct{ plan, says string }{
		"no JSON":                              {`the legs`, "what it prints is not one JSON document"},
		"nothing":                              {``, "what it prints is not one JSON document"},
		"a list":                               {`[` + one + `]`, "it prints one object with two keys"},
		"no smoke legs named":                  {`{"build": [` + one + `]}`, "it prints one object with two keys"},
		"no build legs named":                  {`{"smoke": [` + one + `]}`, "it prints one object with two keys"},
		"a key of its own":                     {`{"build": [` + one + `], "smoke": [], "publish": true}`, "it prints one object with two keys"},
		"legs that are no list":                {`{"build": ` + one + `, "smoke": []}`, `"build" is a list of legs`},
		"a leg that is a name":                 {`{"build": ["all"], "smoke": []}`, `"build" is a list of legs`},
		"a leg with a third key":               {`{"build": [{"leg": "all", "runner": "ubuntu-24.04", "timeout": 600}], "smoke": []}`, `"build" is a list of legs`},
		"a leg without a runner":               {`{"build": [` + one + `], "smoke": [{"leg": "all"}]}`, `"smoke" is a list of legs`},
		"a runner of labels":                   {`{"build": [{"leg": "all", "runner": ["self-hosted", "linux"]}], "smoke": []}`, `"build" is a list of legs`},
		"a leg named by a number":              {`{"build": [` + one + `], "smoke": [{"leg": 1, "runner": "macos-15"}]}`, `"smoke" is a list of legs`},
		"a space in a leg":                     {`{"build": [{"leg": "xz erofs", "runner": "ubuntu-24.04"}], "smoke": []}`, `a leg of "build" is not a name`},
		"a capital in a leg":                   {`{"build": [{"leg": "Linux", "runner": "ubuntu-24.04"}], "smoke": []}`, `a leg of "build" is not a name`},
		"a leg that is a path":                 {`{"build": [` + one + `], "smoke": [{"leg": "../all", "runner": "macos-15"}]}`, `a leg of "smoke" is not a name`},
		"a leg with no name":                   {`{"build": [{"leg": "", "runner": "ubuntu-24.04"}], "smoke": []}`, `a leg of "build" is not a name`},
		"a leg of 65 characters":               {`{"build": [{"leg": "` + strings.Repeat("a", 65) + `", "runner": "ubuntu-24.04"}], "smoke": []}`, `a leg of "build" is not a name`},
		"a runner that moves":                  {`{"build": [{"leg": "all", "runner": "ubuntu-latest"}], "smoke": []}`, `a runner of "build" is not one image at a version`},
		"a runner that moves, larger":          {`{"build": [{"leg": "all", "runner": "macos-latest-xlarge"}], "smoke": []}`, `a runner of "build" is not one image at a version`},
		"a runner that moves, on arm":          {`{"build": [` + one + `], "smoke": [{"leg": "all", "runner": "ubuntu-latest-arm"}]}`, `a runner of "smoke" is not one image at a version`},
		"a runner naming two":                  {`{"build": [` + one + `], "smoke": [{"leg": "all", "runner": "macos-15, macos-26"}]}`, `a runner of "smoke" is not one image at a version`},
		"an expression as runner":              {`{"build": [{"leg": "all", "runner": "${{ secrets.X }}"}], "smoke": []}`, `a runner of "build" is not one image at a version`},
		"two legs under one name":              {`{"build": [` + one + `, {"leg": "all", "runner": "macos-15"}], "smoke": []}`, `two legs of "build" carry the same name`},
		"two smokes under a name":              {`{"build": [` + one + `], "smoke": [` + one + `, ` + one + `]}`, `two legs of "smoke" carry the same name`},
		"a plan that builds nothing":           {`{"build": [], "smoke": [` + one + `]}`, `"build" is empty`},
		"a leg ending in a newline":            {`{"build": [{"leg": "all\n", "runner": "ubuntu-24.04"}], "smoke": []}`, `a leg of "build" is not a name`},
		"a leg after a newline":                {`{"build": [{"leg": "\nall", "runner": "ubuntu-24.04"}], "smoke": []}`, `a leg of "build" is not a name`},
		"64 and a newline":                     {`{"build": [{"leg": "` + strings.Repeat("a", 64) + `\n", "runner": "ubuntu-24.04"}], "smoke": []}`, `a leg of "build" is not a name`},
		"a runner ending in a newline":         {`{"build": [` + one + `], "smoke": [{"leg": "all", "runner": "macos-15\n"}]}`, `a runner of "smoke" is not one image at a version`},
		"a runner that moves, a newline after": {`{"build": [{"leg": "all", "runner": "ubuntu-latest\n"}], "smoke": []}`, `a runner of "build" is not one image at a version`},
		"a bad plan ahead of a good one": {
			`{"build": [{"leg": "Not A Name", "runner": "ubuntu-latest"}], "smoke": []}` + "\n" + `{"build": [` + one + `], "smoke": []}`,
			"what it prints is not one JSON document",
		},
		"a number ahead of a plan": {`1` + "\n" + `{"build": [` + one + `], "smoke": []}`, "what it prints is not one JSON document"},
		"the plan twice":           {`{"build": [` + one + `], "smoke": []}` + "\n" + `{"build": [` + one + `], "smoke": []}`, "what it prints is not one JSON document"},
		"a plan and then no JSON":  {`{"build": [` + one + `], "smoke": []}` + "\n" + `done`, "what it prints is not one JSON document"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			out, err := command(
				t,
				planRepo(t),
				[]string{"PLAN=" + given.plan},
				"just",
				"do",
				"release-legs",
			).CombinedOutput()
			if err == nil || !strings.Contains(string(out), given.says) {
				t.Errorf("a plan with %s must be refused saying %q: %v\n%s", name, given.says, err, out)
			}
		})
	}

	// The shape's edges, which pass: one leg and no smoke, a name of 64, a
	// leg under one name in each list.
	for name, plan := range map[string]string{
		"one leg, no smoke":             `{"build": [` + one + `], "smoke": []}`,
		"a leg of 64":                   `{"build": [{"leg": "` + strings.Repeat("a", 64) + `", "runner": "ubuntu-24.04"}], "smoke": []}`,
		"a name in each list":           `{"build": [` + one + `], "smoke": [` + one + `]}`,
		"a runner at a version, on arm": `{"build": [{"leg": "all", "runner": "ubuntu-24.04-arm"}], "smoke": [{"leg": "all", "runner": "windows-11-arm"}]}`,
		"a runner named latestness":     `{"build": [{"leg": "all", "runner": "ubuntu-24.04-latestkernel"}], "smoke": []}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			run(t, planRepo(t), []string{"PLAN=" + plan}, "just", "do", "release-legs")
		})
	}

	t.Run("a release-plan that fails", func(t *testing.T) {
		t.Parallel()

		env := []string{"PLAN={\"build\": [" + one + "], \"smoke\": []}", "PLAN_FAILS=1"}
		if out, err := command(t, planRepo(t), env, "just", "do", "release-legs").CombinedOutput(); err == nil {
			t.Errorf("release-legs passed a plan its recipe failed on:\n%s", out)
		}
	})
}

// legsOf writes the legs' assets as the lane downloads them, one directory a
// leg under legs/, named as the leg, each file's content its own path.
func legsOf(t *testing.T, dir string, files ...string) {
	t.Helper()

	for _, file := range files {
		path := filepath.Join(dir, "legs", filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := xos.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestReleaseGatherPutsEveryLegsAssetsUnderAssets, on every platform: a
// smoke leg gathers on its own runner, Windows included.
func TestReleaseGatherPutsEveryLegsAssetsUnderAssets(t *testing.T) {
	t.Parallel()

	dir := releaseRepo(t, "v1.2.3")
	legsOf(t, dir,
		"linux-amd64/tool_linux_amd64.tar.gz",
		"linux-amd64/tool linux amd64.sbom.json",
		"wasm/tool_wasm.tar.gz",
	)
	run(t, dir, nil, "just", "do", "release-gather", "legs")

	entries, err := xos.ReadDir(filepath.Join(dir, ".build", "assets"))
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}

	for _, entry := range entries {
		content, _ := xos.ReadFile(filepath.Join(dir, ".build", "assets", entry.Name()))
		got[entry.Name()] = string(content)
	}

	want := map[string]string{
		"tool_linux_amd64.tar.gz":    "linux-amd64/tool_linux_amd64.tar.gz",
		"tool linux amd64.sbom.json": "linux-amd64/tool linux amd64.sbom.json",
		"tool_wasm.tar.gz":           "wasm/tool_wasm.tar.gz",
	}
	if len(got) != len(want) {
		t.Errorf(".build/assets holds %v, want %v", got, want)
	}

	for name, content := range want {
		if got[name] != content {
			t.Errorf(".build/assets/%s holds %q, want %q", name, got[name], content)
		}
	}
}

// TestReleaseGatherTakesOneLeg: a release built on one leg is gathered like
// any other, its assets under the leg's name as every leg's are.
func TestReleaseGatherTakesOneLeg(t *testing.T) {
	t.Parallel()

	dir := releaseRepo(t, "v1.2.3")
	legsOf(t, dir, "all/tool_linux_amd64.tar.gz", "all/tool_darwin_arm64.tar.gz")
	run(t, dir, nil, "just", "do", "release-gather", "legs")

	for _, name := range []string{"tool_linux_amd64.tar.gz", "tool_darwin_arm64.tar.gz"} {
		content, _ := xos.ReadFile(filepath.Join(dir, ".build", "assets", name))
		if string(content) != "all/"+name {
			t.Errorf(".build/assets/%s holds %q, want the leg's file", name, content)
		}
	}
}

// TestReleaseGatherTakesNamesThatReadAsNumbers: two names are one when they
// are the same characters, and 1.0, 1.00, 1e0 and 0x1 are four assets, which
// a comparison of numbers would call one.
func TestReleaseGatherTakesNamesThatReadAsNumbers(t *testing.T) {
	t.Parallel()

	dir := releaseRepo(t, "v1.2.3")
	legsOf(t, dir, "linux-amd64/1.0", "wasm/1.00", "wasm/1e0", "wasm/0x1")
	run(t, dir, nil, "just", "do", "release-gather", "legs")

	for name, leg := range map[string]string{"1.0": "linux-amd64", "1.00": "wasm", "1e0": "wasm", "0x1": "wasm"} {
		content, _ := xos.ReadFile(filepath.Join(dir, ".build", "assets", name))
		if string(content) != leg+"/"+name {
			t.Errorf(".build/assets/%s holds %q, want the file of %s", name, content, leg)
		}
	}
}

// TestReleaseGatherRefuses: a name two legs wrote, which merged would be one
// leg's file under both names' release; and everything that is not a leg's
// flat set of files.
func TestReleaseGatherRefuses(t *testing.T) {
	t.Parallel()

	const amd64, wasm = "linux-amd64/tool_linux_amd64.tar.gz", "wasm/tool_wasm.tar.gz"

	for name, given := range map[string]struct {
		files []string
		dirs  []string
		from  string
		says  string
	}{
		"a name two legs wrote": {
			files: []string{amd64, wasm, "wasm/tool_linux_amd64.tar.gz"},
			says:  "tool_linux_amd64.tar.gz is written by two legs, linux-amd64 and wasm",
		},
		"two names that differ by case alone": {
			files: []string{amd64, "wasm/Tool_Linux_AMD64.tar.gz"},
			says:  "Tool_Linux_AMD64.tar.gz is written by two legs, linux-amd64 and wasm, or differs",
		},
		"a hidden file among a leg's assets": {
			files: []string{amd64, wasm, "wasm/.tool_wasm.tar.gz.swp"},
			says:  "wasm wrote .tool_wasm.tar.gz.swp, a hidden file",
		},
		"a leg of hidden files alone": {
			files: []string{amd64, "wasm/.hidden"},
			says:  "wasm wrote .hidden, a hidden file",
		},
		"a directory among a leg's assets": {
			files: []string{amd64, wasm, "wasm/nested/tool.tar.gz"},
			says:  "wasm wrote nested, which is not a regular file",
		},
		"a file beside the legs' directories": {
			files: []string{amd64, wasm, "tool.tar.gz"},
			says:  "tool.tar.gz is not a leg's directory",
		},
		"a leg that wrote nothing": {
			files: []string{amd64}, dirs: []string{"legs/empty"},
			says: "empty wrote no asset",
		},
		"no leg at all": {
			dirs: []string{"legs"},
			says: "legs holds no leg's assets",
		},
		"assets already there": {
			files: []string{amd64, "../.build/assets/tool_old.tar.gz"},
			says:  ".build/assets/ is not empty",
		},
		"a directory that is not there": {
			files: []string{amd64}, from: "elsewhere",
			says: "elsewhere is not a directory",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := releaseRepo(t, "v1.2.3")
			legsOf(t, dir, given.files...)

			for _, made := range given.dirs {
				if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(made)), 0o700); err != nil {
					t.Fatal(err)
				}
			}

			from := given.from
			if from == "" {
				from = "legs"
			}

			out, err := command(t, dir, nil, "just", "do", "release-gather", from).CombinedOutput()
			if err == nil || !strings.Contains(string(out), given.says) {
				t.Errorf("%s must be refused saying %q: %v\n%s", name, given.says, err, out)
			}
		})
	}
}

// TestReleaseGatherRefusesALink: a link among a leg's assets is no asset,
// one to a file that is there included: what it names is not what the leg
// built. Not on Windows, where a link needs a privilege the runner may not
// hold.
func TestReleaseGatherRefusesALink(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	dir := releaseRepo(t, "v1.2.3")
	legsOf(t, dir, "linux-amd64/tool_linux_amd64.tar.gz", "wasm/tool_wasm.tar.gz")

	if err := os.Symlink(
		filepath.Join("..", "..", ".justfile"),
		filepath.Join(dir, "legs", "wasm", "tool_link.tar.gz"),
	); err != nil {
		t.Fatal(err)
	}

	out, err := command(t, dir, nil, "just", "do", "release-gather", "legs").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "wasm wrote tool_link.tar.gz, which is not a regular file") {
		t.Errorf("a link among a leg's assets must be refused: %v\n%s", err, out)
	}
}

// TestReleaseGatherRefusesANameOnlyUnixCarries: a name two legs wrote is
// refused whatever is in it. A backslash, which awk would read as an escape
// if the name were handed to it as a variable; a newline, which the record
// of who wrote what cannot hold, so the volume's own answer refuses it. Not
// on Windows, where neither is a character a name can have.
func TestReleaseGatherRefusesANameOnlyUnixCarries(t *testing.T) {
	t.Parallel()
	requireUnix(t)

	for name, given := range map[string]struct{ file, says string }{
		"a backslash": {`tool\bin.tar.gz`, `tool\bin.tar.gz is written by two legs, linux-amd64 and wasm`},
		"a backslash and a letter awk reads as a tab": {`tool\tbin.tar.gz`, `tool\tbin.tar.gz is written by two legs, linux-amd64 and wasm`},
		"a newline": {"tool\nbin.tar.gz", "is a name this volume already holds among the assets"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := releaseRepo(t, "v1.2.3")
			legsOf(t, dir, "linux-amd64/"+given.file, "wasm/"+given.file)

			out, err := command(t, dir, nil, "just", "do", "release-gather", "legs").CombinedOutput()
			if err == nil || !strings.Contains(string(out), given.says) {
				t.Errorf("%s in a name two legs wrote must be refused saying %q: %v\n%s", name, given.says, err, out)
			}

			content, _ := xos.ReadFile(filepath.Join(dir, ".build", "assets", given.file))
			if string(content) != "linux-amd64/"+given.file {
				t.Errorf("the first leg's file was replaced: %q", content)
			}
		})
	}
}
