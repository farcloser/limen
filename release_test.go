package limen_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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

// releaseRepo makes a git repository carrying this checkout's .limen/just/
// recipes, a .justfile that imports them and releaseGoMinimal, committed
// and tagged tag, with an origin goreleaser reads and never reaches, and
// returns its path.
func releaseRepo(t *testing.T, tag string) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, ".limen", "just"), os.DirFS(filepath.Join(".limen", "just"))); err != nil {
		t.Fatal(err)
	}

	for name, content := range map[string]string{
		".justfile":        "import '.limen/just/main.just'\n",
		".release-go.yaml": releaseGoMinimal,
		".gitignore":       ".build/\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"remote", "add", "origin", "https://github.com/example/rebuild.git"},
		{"add", "-A"},
		{"commit", "-q", "-m", "release fixture"},
		{"tag", tag},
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

	config, err := filepath.Abs(filepath.Join(".hermetic", "hermetic.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	return []string{
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=limen", "GIT_AUTHOR_EMAIL=limen@invalid",
		"GIT_COMMITTER_NAME=limen", "GIT_COMMITTER_EMAIL=limen@invalid",
		"HERMETIC_CONFIG=" + config,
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
		run(t, releaseRepo(t, tag), ciEnv(tag), "just", "do", "release", "--ci")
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
	if err := os.WriteFile(filepath.Join(dir, "stray"), []byte("x"), 0o600); err != nil {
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
	if err := os.WriteFile(filepath.Join(dir, ".justfile"), []byte(planJustfile), 0o600); err != nil {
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

			args, _ := os.ReadFile(filepath.Join(dir, "plan.args"))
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

		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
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

	entries, err := os.ReadDir(filepath.Join(dir, ".build", "assets"))
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}

	for _, entry := range entries {
		content, _ := os.ReadFile(filepath.Join(dir, ".build", "assets", entry.Name()))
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
		content, _ := os.ReadFile(filepath.Join(dir, ".build", "assets", name))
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
		content, _ := os.ReadFile(filepath.Join(dir, ".build", "assets", name))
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

			content, _ := os.ReadFile(filepath.Join(dir, ".build", "assets", given.file))
			if string(content) != "linux-amd64/"+given.file {
				t.Errorf("the first leg's file was replaced: %q", content)
			}
		})
	}
}
