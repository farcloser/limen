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
	"testing"

	"go.farcloser.world/xos"
)

// The links lane is one call to anchorite, which decides what a link's
// answer is and what holds a run. Two things are the recipe's to hand it:
// the repository's configuration, where it has one, and the commit a change
// starts from. These tests lift the recipe's body out of security.just and
// run it with the pinned anchorite, in a repository made for the purpose,
// against a server whose answers a test chooses.

// liftRecipe returns the body of a shebang recipe of a module under
// .limen/just: the lines indented under its header, as bash reads them.
func liftRecipe(t *testing.T, module, header string) string {
	t.Helper()

	data, err := xos.ReadFile(filepath.Join(".limen", "just", module))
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

// linkServer answers by path: /gone 404, /closed 403, anything else 200.
func linkServer(t *testing.T) string {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gone":
			w.WriteHeader(http.StatusNotFound)
		case "/closed":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))

	t.Cleanup(server.Close)

	return server.URL
}

// linkTree is a tree's files by path.
type linkTree map[string]string

// page is a document that holds the given links, one a paragraph.
func page(links ...string) string {
	text := "# fixture\n"
	for _, link := range links {
		text += "\n[a link](" + link + ")\n"
	}

	return text
}

// linksRepo makes a repository that holds before, committed, then after's
// files over it, committed on top: HEAD^ is the commit a change starts from.
func linksRepo(t *testing.T, before, after linkTree) string {
	t.Helper()

	dir := t.TempDir()

	write := func(name, text string) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := xos.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	run(t, dir, nil, "git", "init", "-q", "-b", "main")

	for _, tree := range []linkTree{before, after} {
		for name, text := range tree {
			write(name, text)
		}

		run(t, dir, nil, "git", "add", "-A")
		run(t, dir, nil, "git", "commit", "-q", "--allow-empty", "-m", "fixture")
	}

	return dir
}

// runLinks runs the links recipe in repo with the given base, and returns
// its exit status and its output.
func runLinks(t *testing.T, script, repo, base string) (status int, output string) {
	t.Helper()

	stepFile := filepath.Join(t.TempDir(), "links.sh")
	if err := xos.WriteFile(stepFile, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	// A token, so that the recipe does not ask gh for the laptop's: no link
	// of these trees is GitHub's, and it is sent nowhere.
	env := []string{"GH_TOKEN=unused", "SECURITY_LINKS_BASE=" + base}

	out, runErr := command(t, repo, env, "bash", "--noprofile", "--norc", stepFile).CombinedOutput()

	var exit *exec.ExitError

	switch {
	case runErr == nil:
	case errors.As(runErr, &exit):
		status = exit.ExitCode()
	default:
		t.Fatalf("the recipe did not run: %v", runErr)
	}

	return status, string(out)
}

const (
	sinceBase = "HEAD^"
	noBase    = ""
	// anchorite's statuses: a run in which a link is held, and a run it
	// could not complete, a configuration it does not read among them.
	held    = 1
	refused = 2
)

// TestLinksReadsTheRepositorysConfiguration: with no configuration a dead
// link fails the lane, and the repository's own file, where it has one, is
// handed to the pinned anchorite.
func TestLinksReadsTheRepositorysConfiguration(t *testing.T) {
	t.Parallel()
	requireLinksTools(t)

	script := liftRecipe(t, "security.just", `links: (_banner "security" "links")`)

	for _, tc := range []struct {
		name string
		own  string
		want int
	}{
		{name: "a dead link fails in a repository with no configuration", want: held},
		{name: "the repository's file excludes it", own: "exclude = ['/gone$']\n"},
		{name: "a key anchorite does not know is refused", own: "exclud = ['/gone$']\n", want: refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server := linkServer(t)
			tree := linkTree{"README.md": page(server+"/ok", server+"/gone")}

			if tc.own != "" {
				tree[".lint-links.toml"] = tc.own
			}

			status, output := runLinks(t, script, linksRepo(t, tree, nil), noBase)
			if status != tc.want {
				t.Fatalf("status %d, want %d\n%s", status, tc.want, output)
			}

			if tc.want == held && !strings.Contains(output, server+"/gone") {
				t.Errorf("the output does not name the dead link:\n%s", output)
			}
		})
	}
}

// TestLinksHoldsAChangeToItsOwnLinks: given the commit a change starts from,
// a link its host would not show fails the change that adds it and no
// other; with no base it fails every run.
func TestLinksHoldsAChangeToItsOwnLinks(t *testing.T) {
	t.Parallel()
	requireLinksTools(t)

	script := liftRecipe(t, "security.just", `links: (_banner "security" "links")`)

	for _, tc := range []struct {
		name  string
		added string
		base  string
		want  int
	}{
		{name: "the base holds the link and no base is given", base: noBase, want: held},
		{name: "the base holds the link", base: sinceBase},
		{name: "the change adds the link", added: "/closed?new", base: sinceBase, want: held},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server := linkServer(t)
			after := linkTree{"other.md": page(server + "/ok")}

			if tc.added != "" {
				after["other.md"] = page(server + tc.added)
			}

			repo := linksRepo(t, linkTree{"README.md": page(server + "/closed")}, after)

			status, output := runLinks(t, script, repo, tc.base)
			if status != tc.want {
				t.Fatalf("status %d, want %d\n%s", status, tc.want, output)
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

	for _, tool := range []string{"bash", "git", "anchorite"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("the recipe calls %s, which is not on the PATH", tool)
		}
	}
}
