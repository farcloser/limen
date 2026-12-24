package limen_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// The links lane decides which failed link is a finding: one the host
// answered for, one that got no answer twice, and, on a change, only one the
// tree the change starts from does not hold. These tests lift the recipe's
// body out of security.just and run it with the pinned lychee against a
// server made for the purpose, whose answers a test chooses, and a port
// nothing listens on.

// liftRecipe returns the body of a shebang recipe of a module under
// .limen/just: the lines indented under its header, as bash reads them.
func liftRecipe(t *testing.T, module, header string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(".limen", "just", module))
	if err != nil {
		t.Fatal(err)
	}

	const indent = "    "

	var body []string

	inRecipe := false

	for line := range strings.SplitSeq(string(data), "\n") {
		switch {
		case line == header:
			inRecipe = true
		case !inRecipe:
		case strings.HasPrefix(line, indent):
			body = append(body, strings.TrimPrefix(line, indent))
		case strings.TrimSpace(line) == "":
			body = append(body, "")
		default:
			inRecipe = false
		}
	}

	script := strings.Join(body, "\n") + "\n"
	if !strings.HasPrefix(script, "#!/usr/bin/env bash\n") {
		t.Fatalf("%s: no shebang recipe under %q", module, header)
	}

	// An interpolation is just's to resolve, and nothing here does.
	if strings.Contains(script, "{{") {
		t.Fatalf("%s: the recipe under %q holds an interpolation, which this test does not resolve", module, header)
	}

	return script
}

// linkServer answers by path: /ok 200, /gone 404, /down 503, /busy 429,
// /flaky 503 then 200 from the second request on, /turns 503 then 404,
// /eases 429 three times then 200; /hang takes the request and never
// answers it.
func linkServer(t *testing.T) string {
	t.Helper()

	var (
		lock sync.Mutex
		seen = map[string]int{}
		stop = make(chan struct{})
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hang" {
			select {
			case <-stop:
			case <-r.Context().Done():
			}

			return
		}

		lock.Lock()
		seen[r.URL.Path]++
		count := seen[r.URL.Path]
		lock.Unlock()

		status := http.StatusOK

		switch {
		case r.URL.Path == "/gone", r.URL.Path == "/turns" && count > 1:
			status = http.StatusNotFound
		case r.URL.Path == "/down", r.URL.Path == "/flaky" && count == 1, r.URL.Path == "/turns":
			status = http.StatusServiceUnavailable
		case r.URL.Path == "/busy", r.URL.Path == "/eases" && count <= 3:
			status = http.StatusTooManyRequests
		}

		w.WriteHeader(status)
	}))

	t.Cleanup(func() {
		close(stop)
		server.Close()
	})

	return server.URL
}

// deadAddress is an address nothing listens on: a connection to it is
// refused, the answer a host that is down gives. Port 1, which the system
// never hands out to a listen on port 0 and no test asks for by number: a
// port taken from the system and given back is one the system hands to the
// next server that asks, another package's test's included, and the link
// then answers.
const deadAddress = "http://127.0.0.1:1"

// linkTree is a tree's files by path; in a file's text a %s is the server and
// a %d the address nothing listens on.
type linkTree map[string]string

// page is a tree whose README holds the given links, one a paragraph.
func page(links ...string) linkTree {
	readme := "# fixture\n"
	for _, link := range links {
		readme += "\n[a link](" + link + ")\n"
	}

	return linkTree{"README.md": readme}
}

// limenLinksConfig stands for limen's own lychee configuration.
const limenLinksConfig = ""

// linksRepo makes a repository that holds before, committed, then after's
// files over it, committed on top: HEAD^ is the commit a change starts from.
// config is the lychee configuration the recipe reads.
func linksRepo(t *testing.T, config string, before, after linkTree) string {
	t.Helper()

	dir := t.TempDir()

	if config == limenLinksConfig {
		data, err := os.ReadFile(filepath.Join(".limen", "lychee.toml"))
		if err != nil {
			t.Fatal(err)
		}

		config = string(data)
	}

	write := func(name, text string) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write(".limen/lychee.toml", config)
	run(t, dir, nil, "git", "init", "-q", "-b", "main")

	for _, tree := range []linkTree{before, after} {
		for name, text := range tree {
			write(name, text)
		}

		// -f: a case tracks a file its own ignore file names.
		run(t, dir, nil, "git", "add", "-A", "-f")
		run(t, dir, nil, "git", "commit", "-q", "--allow-empty", "-m", "fixture")
	}

	return dir
}

// runLinks runs the links recipe in repo with the given base, a stand-in for
// sleep first on its PATH, and returns whether it failed, its output and how
// many times it waited.
func runLinks(t *testing.T, script, repo, base string) (failed bool, output string, waits int) {
	t.Helper()

	temp := t.TempDir()
	slept := filepath.Join(temp, "slept")
	stepFile := filepath.Join(temp, "links.sh")

	if err := os.WriteFile(stepFile, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	tools := filepath.Join(temp, "tools")
	if err := os.MkdirAll(tools, 0o700); err != nil {
		t.Fatal(err)
	}

	// The recipe waits a minute between its two passes; the stand-in notes
	// the wait and returns.
	if err := os.WriteFile(
		filepath.Join(
			tools,
			"sleep",
		),
		[]byte("#!/bin/sh\necho \"$1\" >> \"$SLEPT\"\n"),
		0o700,
	); err != nil {
		t.Fatal(err)
	}

	env := []string{
		"PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH"),
		"SLEPT=" + slept, "GH_TOKEN=unused", "TMPDIR=" + temp,
		"SECURITY_LINKS_BASE=" + base,
	}

	out, runErr := command(t, repo, env, "bash", "--noprofile", "--norc", stepFile).CombinedOutput()

	var exit *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exit) {
		t.Fatalf("the recipe did not run: %v", runErr)
	}

	if data, err := os.ReadFile(slept); err == nil {
		waits = strings.Count(string(data), "\n")
	}

	return runErr != nil, string(out), waits
}

// linksCase is a change and what the recipe makes of it.
type linksCase struct {
	name string
	// config is the lychee configuration; before is the tree of the base
	// commit, after the files the change writes over it.
	config        string
	before, after linkTree
	base          string
	fails         bool
	waits         int
	says          string
}

const (
	sinceBase = "HEAD^"
	noBase    = ""
	notHeld   = "not held: "
	// A pass that gives up on a link after two seconds, once.
	shortTimeout = "hidden = true\nmax_retries = 0\ntimeout = 2\n"
	// A pass that asks once: lychee's own retries of a 429 are not the
	// recipe's second pass.
	noRetry = "hidden = true\nmax_retries = 0\n"
	// A pass that asks twice, a second apart.
	oneRetry = "hidden = true\nmax_retries = 1\nretry_wait_time = 1\n"
)

// verdictCases: a host's answer and a missing file fail at once; a link with
// no answer is asked again once; what still has none fails, unless the
// recipe was given the commit a change starts from and that commit's tree
// holds the link already.
func verdictCases() []linksCase {
	return []linksCase{
		{name: "every link answers", before: page("%s/ok"), after: page("%s/ok", "%s/ok?2"), base: sinceBase},
		{name: "a 404, at once", before: page("%s/gone"), base: sinceBase, fails: true},
		{name: "a missing file, at once", before: page("./absent.md"), base: sinceBase, fails: true},
		{
			name: "a 404 beside a link with no answer, at once", before: page("%s/gone", "%d/x"),
			base: sinceBase, fails: true,
		},
		{name: "a 503 that answers the second time", before: page("%s/flaky"), waits: 1},
		{name: "a 503 twice, no base", before: page("%s/down"), fails: true, waits: 1},
		{name: "a refused connection twice, no base", before: page("%d/x"), base: noBase, fails: true, waits: 1},
		{
			name: "a refused connection twice, a link the base holds", before: page("%d/x"),
			after: page("%d/x", "%s/ok"), base: sinceBase, waits: 1, says: notHeld,
		},
		{
			name: "a 503 twice, a link the base holds", before: page("%s/down"),
			base: sinceBase, waits: 1, says: notHeld,
		},
		{name: "a 429 twice, no base", config: noRetry, before: page("%s/busy"), fails: true, waits: 1},
		{
			name: "a 429 twice, a link the base holds", config: noRetry, before: page("%s/busy"),
			base: sinceBase, waits: 1, says: notHeld,
		},
		{
			name: "a 429 twice, a link the change adds", config: noRetry, before: page("%s/ok"),
			after: page("%s/ok", "%s/busy"), base: sinceBase, fails: true, waits: 1,
		},
		// The first pass asks twice, the second once: the third request is
		// the last, and the fourth would have answered.
		{
			name: "the second pass asks once, whatever lychee retries", config: oneRetry,
			before: page("%s/eases"), fails: true, waits: 1,
		},
		{
			name: "a refused connection twice, a link the change adds", before: page("%s/ok"),
			after: page("%s/ok", "%d/x"), base: sinceBase, fails: true, waits: 1,
		},
		{
			name: "a bare host the change adds, refused twice", before: page(), after: page("%d"),
			base: sinceBase, fails: true, waits: 1,
		},
		{
			name: "no answer, then a 404, a link the base holds", before: page("%s/turns"),
			base: sinceBase, fails: true, waits: 1,
		},
		{
			name: "a base that is no commit holds every link", before: page("%d/x"),
			base: "0123456789abcdef0123456789abcdef01234567", fails: true, waits: 1,
			says: "is no commit of this checkout",
		},
		{
			name: "a timeout twice, a link the change adds", config: shortTimeout, before: page(),
			after: page("%s/hang"), base: sinceBase, fails: true, waits: 1,
		},
		{
			name: "a timeout twice, a link the base holds", config: shortTimeout, before: page("%s/hang"),
			base: sinceBase, waits: 1, says: notHeld,
		},
	}
}

// addedLinkCases: what a change adds is read out of the two trees, each file
// whole. Every change but the last three adds a link to the address nothing
// listens on, in a shape whose added lines, read without their neighbours,
// hold no link at all.
func addedLinkCases() []linksCase {
	const anchored = "exclude_path = ['^\\./skipped/']\n"

	held := func(name string, before, after linkTree) linksCase {
		return linksCase{name: name, before: before, after: after, base: sinceBase, fails: true, waits: 1}
	}

	return []linksCase{
		held("an item nested at four spaces",
			linkTree{"README.md": "# t\n\n- a\n  - b\n"},
			linkTree{"README.md": "# t\n\n- a\n  - b\n    - [dead](%d/x)\n"}),
		held("a paragraph inside a numbered item",
			linkTree{"README.md": "# t\n\n1. step\n"},
			linkTree{"README.md": "# t\n\n1. step\n\n    See [dead](%d/x).\n"}),
		held("an indented anchor in an html file",
			linkTree{"page.html": "<html>\n  <body>\n    <p>one</p>\n  </body>\n</html>\n"},
			linkTree{
				"page.html": "<html>\n  <body>\n    <p>one</p>\n    <p><a href=\"%d/x\">y</a></p>\n  </body>\n</html>\n",
			}),
		held("a reference's definition changed, its use untouched",
			linkTree{"README.md": "# t\n\nSee [the page][ref].\n\n[ref]: %s/ok\n"},
			linkTree{"README.md": "# t\n\nSee [the page][ref].\n\n[ref]: %d/x\n"}),
		held("a link wrapped over two lines, the second changed",
			linkTree{"README.md": "# t\n\nSee [the long\ntitle](%s/ok) there.\n"},
			linkTree{"README.md": "# t\n\nSee [the long\ntitle](%d/x) there.\n"}),
		held("a fence's opening line changed in an earlier file",
			linkTree{"a.md": "# a\n\n```\njust test\n```\n", "b.md": "# b\n"},
			linkTree{"a.md": "# a\n\n```bash\njust test\n```\n", "b.md": "# b\n\n[dead](%d/x)\n"}),
		held("bytes that are no UTF-8 added to a file lychee does not read",
			linkTree{"README.md": "# t\n", "data.csv": "a,b\n"},
			linkTree{"README.md": "# t\n\n[dead](%d/x)\n", "data.csv": "a,b\ncaf\xe9,1\n"}),
		// The base's copy sits in a path the project's config leaves out,
		// by a pattern anchored at the tree's root: the base never checked it.
		held("a link the base holds only in a path it excludes",
			linkTree{".lint-links.toml": anchored, "skipped/old.md": "# old\n\n[dead](%d/x)\n", "README.md": "# t\n"},
			linkTree{"README.md": "# t\n\n[dead](%d/x)\n"}),
		// Tracked, and named by the base's own ignore file: the check walks
		// past it, so the base never read the link.
		held("a link the base holds only in a tracked file its .gitignore names",
			linkTree{".gitignore": "kept.md\n", "kept.md": "# k\n\n[dead](%d/x)\n", "README.md": "# t\n"},
			linkTree{"README.md": "# t\n\n[dead](%d/x)\n"}),
		{
			name:   "a second mention of a link the base holds",
			before: linkTree{"README.md": "# t\n\n[dead](%d/x)\n"},
			after:  linkTree{"other.md": "# other\n\n[again](%d/x)\n"},
			base:   sinceBase, waits: 1, says: notHeld,
		},
		{
			name:   "a link the base holds, moved to another file",
			before: linkTree{"README.md": "# t\n\n[dead](%d/x)\n"},
			after:  linkTree{"README.md": "# t\n", "other.md": "# other\n\n[moved](%d/x)\n"},
			base:   sinceBase, waits: 1, says: notHeld,
		},
		{
			name:   "a change that adds the project's own config",
			before: linkTree{"README.md": "# t\n\n[dead](%d/x)\n"},
			after:  linkTree{".lint-links.toml": anchored},
			base:   sinceBase, waits: 1, says: notHeld,
		},
	}
}

// TestLinksHoldsAVerdictAndAChangeToItsOwnLinks runs the links recipe over
// each kind of failure and each shape of change.
func TestLinksHoldsAVerdictAndAChangeToItsOwnLinks(t *testing.T) {
	t.Parallel()
	requireLinksTools(t)

	script := liftRecipe(t, "security.just", `links: (_banner "security" "links")`)

	for _, tc := range append(verdictCases(), addedLinkCases()...) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server, dead := linkServer(t), deadAddress
			resolve := func(tree linkTree) linkTree {
				resolved := linkTree{}

				for name, text := range tree {
					text = strings.ReplaceAll(text, "%s", server)
					resolved[name] = strings.ReplaceAll(text, "%d", dead)
				}

				return resolved
			}

			repo := linksRepo(t, tc.config, resolve(tc.before), resolve(tc.after))

			failed, output, waits := runLinks(t, script, repo, tc.base)
			if failed != tc.fails || waits != tc.waits {
				t.Fatalf(
					"failed=%v after %d wait(s), want failed=%v after %d\n%s",
					failed,
					waits,
					tc.fails,
					tc.waits,
					output,
				)
			}

			if tc.says != "" && !strings.Contains(output, tc.says) {
				t.Errorf("the output does not say %q:\n%s", tc.says, output)
			}

			if tc.says != notHeld && strings.Contains(output, notHeld) {
				t.Errorf("a link was let through:\n%s", output)
			}
		})
	}
}

// TestLinksReadsAPullRequestsCheckout runs the recipe in the checkout a pull
// request's run gets: the merge of the head into the base, fetched two
// commits deep, the base named HEAD^1. The pull request has two commits and
// brings its link in the first; the base holds a dead link of its own, and
// moved on after the branch was cut.
func TestLinksReadsAPullRequestsCheckout(t *testing.T) {
	t.Parallel()
	requireLinksTools(t)

	script := liftRecipe(t, "security.just", `links: (_banner "security" "links")`)

	for _, tc := range []struct {
		name, link string
		fails      bool
	}{
		{name: "the pull request adds a dead link", link: "%d/new", fails: true},
		{name: "the pull request adds a link that answers", link: "%s/ok?new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server, dead := linkServer(t), deadAddress
			link := strings.ReplaceAll(strings.ReplaceAll(tc.link, "%s", server), "%d", dead)
			origin := linksRepo(
				t,
				limenLinksConfig,
				page(server+"/ok"),
				linkTree{"old.md": "# old\n\n[old](" + dead + "/old)\n"},
			)

			commit := func(name, text string) {
				if err := os.WriteFile(filepath.Join(origin, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}

				run(t, origin, nil, "git", "add", "-A")
				run(t, origin, nil, "git", "commit", "-q", "-m", name)
			}

			run(t, origin, nil, "git", "checkout", "-q", "-b", "change")
			commit("new.md", "# new\n\n[new]("+link+")\n")
			commit("other.md", "# other\n")
			run(t, origin, nil, "git", "checkout", "-q", "main")
			commit("main.md", "# main moved on\n")
			run(t, origin, nil, "git", "merge", "-q", "--no-ff", "-m", "merge", "change")

			checkout := filepath.Join(t.TempDir(), "checkout")
			run(t, origin, nil, "git", "clone", "-q", "--depth", "2", "file://"+origin, checkout)

			failed, output, waits := runLinks(t, script, checkout, "HEAD^1")
			if failed != tc.fails || waits != 1 {
				t.Fatalf("failed=%v after %d wait(s), want failed=%v after 1\n%s", failed, waits, tc.fails, output)
			}

			// The base's own dead link is let through either way, and the
			// pull request's is not.
			if !strings.Contains(output, notHeld+dead+"/old") {
				t.Errorf("the base's dead link is not let through:\n%s", output)
			}

			if strings.Contains(output, notHeld+link) {
				t.Errorf("the pull request's link was let through:\n%s", output)
			}
		})
	}
}

// requireLinksTools skips where the lane does not run and fails where a tool
// the recipe calls is missing.
func requireLinksTools(t *testing.T) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("the security lane runs on Linux, and on a laptop on macOS")
	}

	for _, tool := range []string{"bash", "git", "tar", "jq", "hermetic", "lychee"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("the recipe calls %s, which is not on the PATH", tool)
		}
	}
}
