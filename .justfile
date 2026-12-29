# This file is the project's own — add recipes below. Keep the import: it
# mounts every shared limen task under `just do ...`.
import '.limen/just/main.just'

# Judge this repository by its own working tree, not the released pin: `go run`
# compiles the current tree on every invocation; limen-lint-go, a module of
# its own under cmd/, is built into $LIMEN_BUILD/tools/ first (build-lint-go).
export LIMEN_BIN := 'go run ./cmd/limen'
export LIMEN_LINT_GO_BIN := LIMEN_BUILD / 'tools/limen-lint-go'

# Bare `just` lists; `lint`, `test` and `security` below are what CI runs.
default:
    @just --list

lint: build-lint-go do::lint::default do::lint::go::default do::lint::go::deadcode
fix: build-lint-go do::fix::default do::fix::go::default
test: do::test::go::unit do::test::go::race do::test::go::cover test-lint-go test-lint-converge test-lint-nilaway test-go-test-module test-release-tags-reader
security: do::security::default

# limen-lint-go is the second binary of limen's release (see .release-go.yaml),
# a nested module so its YAML parser never enters limen's own go.mod. The
# shared Go lint lanes enter it as they enter every command that is a module
# of its own, on the baseline rendered with its own .lint-go.yaml; this
# repository builds it first, since the lanes render through it, and runs its
# tests itself, through the gotestsum the test go lane built, which stops at
# the root module.
build-lint-go:
    mkdir -p "$LIMEN_BUILD/tools" && GOOS='' GOARCH='' go -C cmd/limen-lint-go build -o "$LIMEN_BUILD/tools/" .

test-lint-go:
    cd cmd/limen-lint-go && "$LIMEN_BUILD/tools/gotestsum" --post-run-command "bash -c '[ \"\$TESTS_FAILED\" = 0 ]'" -- -count=1 -timeout "${TEST_GO_TIMEOUT:-10m}" ./...

# The `lint converge` lane (.limen/just/lint.just), run for real. limen
# declares no derived file of its own, so its lint passes the lane vacuously
# and nothing else in this repository runs it: a scratch repository with a
# copy of the shared recipes, a declared file, a declared directory and a
# `converge` recipe, on every platform the tests run on. On Windows the lane reaches `just` and the
# project's recipe through git-bash, which is where it once could not.
test-lint-converge:
    #!/usr/bin/env bash
    set -euo pipefail
    scratch=$(mktemp -d "${TMPDIR:-/tmp}/lint-converge.XXXXXX")
    out="$scratch.out"
    # Out of the scratch before it goes: Windows does not remove a directory
    # a process still stands in.
    here="$PWD"
    trap 'cd "$here" && rm -rf "$scratch" "$out"' EXIT
    mkdir -p "$scratch/.limen"
    cp -R .limen/just "$scratch/.limen/just"
    cd "$scratch"
    git init -q .
    git config core.autocrlf false
    printf 'derived, as converged\n' > derived.lock
    printf 'other\n' > other.txt
    mkdir -p gen/sub generated locks elsewhere
    printf 'one\n' > gen/one.txt
    printf 'two\n' > gen/sub/two.txt
    printf 'beside\n' > generated/beside.txt
    printf 'locked\n' > locks/deep.lock
    printf 'kept\n' > elsewhere/two.txt
    printf 'kept\n' > elsewhere/deep.lock
    printf '# the derived files\nderived.lock\nlocks/deep.lock\ngen/\n' > .converge
    {
        printf '%s\n' "import '.limen/just/main.just'" '' 'converge:'
        printf '%s\n' "    printf 'derived, %s\\n' \"\${CONVERGE_SAYS:-as converged}\" > derived.lock"
        # shellcheck disable=SC2016 # the recipe's own text: expanded when it runs, not here
        printf '%s\n' '    if [ -n "${CONVERGE_TOUCHES:-}" ]; then echo touched >> other.txt; fi' \
            '    if [ "${CONVERGE_DIR:-}" = change ]; then echo moved > gen/one.txt; fi' \
            '    if [ "${CONVERGE_DIR:-}" = add ]; then mkdir -p gen/new && echo three > gen/new/three.txt; fi' \
            '    if [ "${CONVERGE_DIR:-}" = drop ]; then rm gen/sub/two.txt; fi' \
            '    if [ "${CONVERGE_DIR:-}" = beside ]; then echo touched >> generated/beside.txt; fi' \
            '    if [ "${CONVERGE_DIR:-}" = spaced ]; then echo spaced > "gen/new file.txt"; fi' \
            '    if [ "${CONVERGE_DIR:-}" = link ]; then rm gen/one.txt && ln -s ../other.txt gen/one.txt; fi' \
            '    if [ "${CONVERGE_DIR:-}" = filelink ]; then rm derived.lock && ln -s other.txt derived.lock; fi' \
            '    if [ "${CONVERGE_DIR:-}" = dirlink ]; then rm -r gen/sub && ln -s ../elsewhere gen/sub; fi' \
            '    if [ "${CONVERGE_DIR:-}" = parentlink ]; then rm -r locks && ln -s elsewhere locks; fi'
    } > .justfile
    git add -A
    lane() { just do lint converge > "$out" 2>&1; }
    refused() {
        if lane; then
            echo "lint converge passed, want it to fail: $1" >&2
            cat "$out" >&2
            exit 1
        fi
        if ! grep -qF -- "$2" "$out"; then
            echo "lint converge failed without saying \"$2\": $1" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    if ! lane; then
        echo "lint converge failed on files that are what the recipe makes:" >&2
        cat "$out" >&2
        exit 1
    fi
    CONVERGE_SAYS=moved refused "a declared file the recipe would change" "derived.lock is not what 'just converge' makes"
    if [ "$(cat derived.lock)" != 'derived, as converged' ]; then
        echo "lint converge left derived.lock as the recipe wrote it: $(cat derived.lock)" >&2
        exit 1
    fi
    CONVERGE_TOUCHES=1 refused "a file the recipe touches and does not declare" "changed other.txt, which .converge does not declare"
    printf 'other\n' > other.txt
    CONVERGE_DIR=change refused "a file under a declared directory the recipe would change" "gen/one.txt is not what 'just converge' makes"
    CONVERGE_DIR=add refused "a file the recipe makes under a declared directory and the tree lacks" "gen/new/three.txt is made by 'just converge' and is not in this tree"
    CONVERGE_DIR=drop refused "a file under a declared directory the recipe no longer makes" "gen/sub/two.txt is no longer made by 'just converge'"
    if [ "$(cat gen/one.txt)" != one ] || [ "$(cat gen/sub/two.txt)" != two ] || [ -e gen/new ]; then
        echo "lint converge left the declared directory as the recipe made it:" >&2
        find gen >&2
        exit 1
    fi
    CONVERGE_DIR=beside refused "a directory whose name starts as a declared one does" "changed generated/beside.txt, which .converge does not declare"
    printf 'beside\n' > generated/beside.txt
    CONVERGE_DIR=spaced refused "a new file under a declared directory, a space in its name" "gen/new file.txt is made by 'just converge' and is not in this tree"
    if grep -qF "does not declare" "$out"; then
        echo "lint converge called a file under a declared directory undeclared:" >&2
        cat "$out" >&2
        exit 1
    fi
    # A link where a file was: the lane says so, and puts the file back
    # without writing through the link. Not on Windows, where git-bash's ln
    # copies.
    if [ "{{ os() }}" != windows ]; then
        CONVERGE_DIR="link" refused "a link the recipe leaves under a declared directory" "made gen/one.txt, which is not a regular file"
        CONVERGE_DIR=filelink refused "a link the recipe leaves where a declared file was" "derived.lock is not what 'just converge' makes"
        if [ -L gen/one.txt ] || [ -L derived.lock ] || [ "$(cat gen/one.txt)" != one ] || [ "$(cat other.txt)" != other ] \
            || [ "$(cat derived.lock)" != 'derived, as converged' ]; then
            echo "lint converge restored through a link, or left one:" >&2
            ls -l gen derived.lock >&2
            cat other.txt >&2
            exit 1
        fi
        # A link where a directory was, above the files to restore: under the
        # declared directory, and above a declared file.
        CONVERGE_DIR=dirlink refused "a link the recipe leaves where a directory under a declared one was" "made gen/sub, which is not a regular file"
        CONVERGE_DIR=parentlink refused "a link the recipe leaves where a declared file's directory was" "locks/deep.lock is not what 'just converge' makes"
        if [ -L gen/sub ] || [ -L locks ] || [ "$(cat gen/sub/two.txt)" != two ] || [ "$(cat locks/deep.lock)" != locked ] \
            || [ "$(cat elsewhere/two.txt)" != kept ] || [ "$(cat elsewhere/deep.lock)" != kept ]; then
            echo "lint converge restored through a link to a directory, or left one:" >&2
            ls -l gen locks elsewhere >&2
            cat elsewhere/two.txt elsewhere/deep.lock >&2
            exit 1
        fi
    fi
    printf './derived.lock\n' > .converge
    refused "a path spelled otherwise than git names it" "is not a tracked regular file under that exact name"
    printf './gen/\n' > .converge
    refused "a directory spelled otherwise than git names it" "is not a directory of tracked files under that exact name"
    printf '.github/\n' > .converge
    refused "a directory that is GitHub's" "is not a path a derived file may have"
    echo "lint converge: in sync, stale and restored, undeclared, misspelled; a directory changed, short, long and restored, ok"

# The release-tags rule (internal/rules/releasetags.go) knows an anchor or an
# alias by the name goreleaser's YAML reader scans: letters, digits, `_` and
# `-`. A goreleaser whose reader takes more in a name builds what the rule
# passes, so this fails at the bump that brings one: the pinned goreleaser
# must accept a plain name, the control, and refuse one with a dot in it.
test-release-tags-reader:
    #!/usr/bin/env bash
    set -euo pipefail
    scratch=$(mktemp -d "${TMPDIR:-/tmp}/release-tags-reader.XXXXXX")
    trap 'rm -rf "$scratch"' EXIT
    config() { printf '%s\n' 'version: 2' 'builds:' '  - main: .' '    goos: [linux]' "    tags: &$1 [netgo]" > "$scratch/$1.yaml"; }
    config t
    config t.x
    if ! goreleaser check --config "$scratch/t.yaml" > "$scratch/out" 2>&1; then
        echo "goreleaser refuses an anchor named t, want it accepted" >&2
        cat "$scratch/out" >&2
        exit 1
    fi
    if goreleaser check --config "$scratch/t.x.yaml" > "$scratch/out" 2>&1; then
        echo "goreleaser accepts an anchor named t.x: the rule's pattern (indirection, internal/rules/releasetags.go) must take the names this reader takes" >&2
        exit 1
    fi
    if ! grep -q 'did not find expected alphabetic or numeric character' "$scratch/out"; then
        echo "goreleaser refuses an anchor named t.x for another reason than its name" >&2
        cat "$scratch/out" >&2
        exit 1
    fi
    echo "release tags reader: an anchor's name is letters, digits, _ and -, ok"

# The Go lanes on a test module (internal/<name>/go.mod, book/testing-go.md),
# run for real. limen has none, so its own lint and test pass those loops
# vacuously: a scratch repository with a copy of the shared recipes, a root
# module, and a module beneath it that holds the root's only test and imports
# it without requiring it, on every platform the tests run on. What it holds
# is what a platform can get wrong: the workspace's paths, written by one go
# and matched by another against the directory it stands in.
test-go-test-module:
    #!/usr/bin/env bash
    set -euo pipefail
    scratch=$(mktemp -d "${TMPDIR:-/tmp}/go-test-module.XXXXXX")
    out="$scratch.out"
    # Out of the scratch before it goes: Windows does not remove a directory
    # a process still stands in.
    here="$PWD"
    trap 'cd "$here" && rm -rf "$scratch" "$scratch.link" "$out"' EXIT
    mkdir -p "$scratch/.limen/tools" "$scratch/internal/checks"
    cp -R .limen/just "$scratch/.limen/just"
    cp .limen/tools/go.mod .limen/tools/go.sum "$scratch/.limen/tools/"
    cd "$scratch"
    git init -q .
    git config core.autocrlf false
    printf '%s\n' 'module example.test/lib' '' 'go 1.27.0' > go.mod
    printf '%s\n' '// Package lib is the module under test.' 'package lib' '' \
        '// Double is twice n.' 'func Double(n int) int {' '	return n + n' '}' > lib.go
    printf '%s\n' 'module example.test/lib/internal/checks' '' 'go 1.27.0' > internal/checks/go.mod
    printf '%s\n' 'package checks_test' '' 'import (' '	"os"' '	"testing"' '' '	"example.test/lib"' ')' '' \
        'func TestDouble(t *testing.T) {' \
        '	if lib.Double(2) != 4 || os.Getenv("CHECKS_FAIL") != "" {' '		t.Fatal("Double(2) is not 4")' '	}' '}' \
        > internal/checks/checks_test.go
    {
        printf '%s\n' "import '.limen/just/main.just'" '' \
            '# A recipe of the project that builds in the test module: the workspace' \
            '# the lanes write, by the recipe that writes it.' \
            'built: do::test::go::_go-work'
        # shellcheck disable=SC2016 # the recipe's own text: expanded when it runs, not here
        printf '%s\n' '    GOWORK="$LIMEN_BUILD/work/checks/go.work" go -C internal/checks vet ./...'
    } > .justfile
    git add -A
    passes() {
        if ! "${@:2}" > "$out" 2>&1; then
            echo "failed, want it to pass: $1" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    refused() {
        if "${@:3}" > "$out" 2>&1; then
            echo "passed, want it to fail: $1" >&2
            cat "$out" >&2
            exit 1
        fi
        if ! grep -qF -- "$2" "$out"; then
            echo "failed without saying \"$2\": $1" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    entered() {
        if ! grep -qF -- '→ internal/checks' "$out"; then
            echo "the lane did not enter the test module: $1" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    passes "vet, the test module in its workspace on every platform" just do lint go vet
    entered "lint go vet"
    passes "a test module that does not name its parent is tidy" just do lint go mod
    entered "lint go mod"
    passes "the root's tests, then the test module's" just do test go unit
    entered "test go unit"
    CHECKS_FAIL=1 refused "a test that fails in the test module" "Double(2) is not 4" just do test go unit
    # The root has no test of its own: its whole coverage is the test module's.
    TEST_GO_COVER_MIN=100 passes "the root's coverage counts what the test module reaches" just do test go cover
    passes "a project recipe in the lanes' workspace" just built
    # What a plain `go mod tidy` leaves, were the parent published: refused, repaired.
    cp internal/checks/go.mod "$scratch.mod"
    printf '%s\n' '' 'require example.test/lib v0.1.0' >> internal/checks/go.mod
    refused "a test module that requires its parent" "-require example.test/lib v0.1.0" just do lint go mod
    passes "fix takes the parent out of the test module's go.mod" just do fix go mod
    if ! cmp -s internal/checks/go.mod "$scratch.mod"; then
        echo "fix go mod left the test module's go.mod other than it was before the parent was required:" >&2
        cat internal/checks/go.mod >&2
        exit 1
    fi
    rm -f "$scratch.mod"
    # A checkout reached through a link has two names; the workspace holds
    # one. Not on Windows, where git-bash's ln copies.
    if [ "{{ os() }}" != windows ]; then
        ln -s "$scratch" "$scratch.link"
        cd "$scratch.link"
        passes "the test module's tests, the checkout reached through a link" just do test go unit
        passes "vet, the checkout reached through a link" just do lint go vet
        cd "$scratch"
    fi
    echo "go test module: vetted, tidy, tested, covered, built by a project recipe; a required parent refused and repaired; through a link, ok"

# The Rust lanes (.limen/just/*-rust.just, rust_env in lib.just), run for
# real. limen has no crate, so nothing else in this repository runs them: a
# scratch repository with a copy of the shared recipes and the crate of
# testdata/rust-lanes, whose build script makes every lane link a host build,
# on every platform CI runs. Not one of `test`: a lane fetches the toolchain
# rust-toolchain.toml pins on its first run, and the scratch is always one.
test-rust-lanes:
    #!/usr/bin/env bash
    set -euo pipefail
    scratch=$(mktemp -d "${TMPDIR:-/tmp}/rust-lanes.XXXXXX")
    out="$scratch.out"
    # Out of the scratch before it goes: Windows does not remove a directory
    # a process still stands in.
    here="$PWD"
    trap 'cd "$here" && rm -rf "$scratch" "$out"' EXIT
    mkdir -p "$scratch/.limen"
    cp -R .limen/just "$scratch/.limen/just"
    cp -R testdata/rust-lanes/. "$scratch/"
    cd "$scratch"
    printf '%s\n' "import '.limen/just/main.just'" > .justfile
    passes() {
        if ! "${@:2}" > "$out" 2>&1; then
            echo "failed, want it to pass: $1" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    prints_two() {
        if [ "$("$2")" != 2 ]; then
            echo "does not run, or does not print 2: $1" >&2
            exit 1
        fi
    }
    # The host's triple as the lanes set it: the GNU ones on Windows.
    case "{{ os() }}/{{ arch() }}" in
        macos/aarch64) host=aarch64-apple-darwin ;;
        linux/x86_64) host=x86_64-unknown-linux-gnu ;;
        linux/aarch64) host=aarch64-unknown-linux-gnu ;;
        windows/x86_64) host=x86_64-pc-windows-gnu ;;
        windows/aarch64) host=aarch64-pc-windows-gnullvm ;;
        *)
            echo "no host triple known for {{ os() }}/{{ arch() }}" >&2
            exit 1
            ;;
    esac
    exe=""
    if [ "{{ os() }}" = windows ]; then
        exe=.exe
    fi
    passes "the tests, behind a build script" just do test rust
    passes "fmt and clippy" just do lint rust
    passes "the release binaries for this host" just do build rust
    prints_two "the host's release binary" "target/release/fixture$exe"
    # The host's own triple is the one whose build script takes its linker
    # from cargo's [host] table; the other is a product zig alone can link.
    passes "the cross build, for the host's own triple and for another" \
        just do build rust targets "$host" x86_64-unknown-linux-musl
    prints_two "the cross-built binary for the host's own triple" "target/$host/release/fixture$exe"
    if [ ! -f target/x86_64-unknown-linux-musl/release/fixture ]; then
        echo "the cross build left no binary for x86_64-unknown-linux-musl" >&2
        exit 1
    fi
    echo "rust lanes: tested, linted, built for the host, cross-built for $host and x86_64-unknown-linux-musl, ok"

# The `lint go nilaway` lane (.limen/just/lint-go.just), run for real. limen's
# own code has no finding and compiles for every platform, so its lint only
# ever takes the lane's passing branch: a scratch repository with a copy of
# the shared recipes and a module that is clean, then holds a finding, then
# does not compile. What it holds is the verdict: findings fail a blocking
# module and print for an informational one, and a run that reached no
# verdict fails both, with the platform and the status it ended with.
test-lint-nilaway: build-lint-go
    #!/usr/bin/env bash
    set -euo pipefail
    scratch=$(mktemp -d "${TMPDIR:-/tmp}/lint-nilaway.XXXXXX")
    out="$scratch.out"
    # Out of the scratch before it goes: Windows does not remove a directory
    # a process still stands in.
    here="$PWD"
    trap 'cd "$here" && rm -rf "$scratch" "$out"' EXIT
    mkdir -p "$scratch/.limen/tools/nilaway"
    cp -R .limen/just "$scratch/.limen/just"
    cp .limen/tools/nilaway/go.mod .limen/tools/nilaway/go.sum "$scratch/.limen/tools/nilaway/"
    cp .limen/lint-go.yaml "$scratch/.limen/"
    cd "$scratch"
    git init -q .
    git config core.autocrlf false
    printf '%s\n' 'module example.test/lib' '' 'go 1.27.0' > go.mod
    printf '%s\n' '// Package lib is the module under test.' 'package lib' '' \
        '// T holds a value.' 'type T struct{ V int }' '' \
        'func get(ok bool) *T {' '	if ok {' '		return &T{}' '	}' '' '	return nil' '}' '' \
        '// Safe reads a T when there is one.' 'func Safe() int {' '	if t := get(true); t != nil {' '		return t.V' '	}' '' '	return 0' '}' > lib.go
    printf '%s\n' "import '.limen/just/main.just'" > .justfile
    git add -A
    lane() { just do lint go nilaway > "$out" 2>&1; }
    passes() {
        if ! lane; then
            echo "lint go nilaway failed, want it to pass: $1" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    refused() {
        if lane; then
            echo "lint go nilaway passed, want it to fail: $1" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    says() {
        if ! grep -qF -- "$1" "$out"; then
            echo "lint go nilaway did not say \"$1\":" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    silent() {
        if grep -qF -- "$1" "$out"; then
            echo "lint go nilaway said \"$1\":" >&2
            cat "$out" >&2
            exit 1
        fi
    }
    passes "a module with no finding"
    silent "no verdict"
    printf '%s\n' 'package lib' '' '// Unsafe reads a T that is not there.' 'func Unsafe() int { return get(false).V }' > unsafe.go
    refused "a finding in a blocking module"
    says "Potential nil panic"
    silent "no verdict"
    printf '%s\n' 'nilaway:' '  blocking: false' > .lint-go.yaml
    passes "a finding in an informational module"
    says "Potential nil panic"
    says "findings above are informational"
    silent "no verdict"
    printf '%s\n' 'package lib' '' '// Broken does not compile.' 'func Broken() int { return undefined }' > broken.go
    refused "a module that does not compile, informational or not"
    says "nilaway: ., darwin/arm64: ended with status 1 and no verdict"
    says "nilaway: ., windows/arm64: ended with status 1 and no verdict"
    echo "lint go nilaway: clean, a finding blocking and informational, a run with no verdict refused and named, ok"

# Host-side helper, not baseline: presupposes macOS, UTM and a provisioned
# Windows VM (book/vm_testing.md). The VM mounts this repository's parent as
# Z:\. `utmctl exec` relays neither output nor exit code, so the guest writes a
# log and an exit marker at the share root and we poll. Arguments travel as
# argv end to end; no env is passed, since qemu-ga replaces the guest
# environment wholesale (which strips APPDATA). Tunables:
# VM_NAME, VM_TIMEOUT.
vm +args:
    #!/usr/bin/env bash
    set -euo pipefail
    vm_name="${VM_NAME:-Windows}"
    timeout="${VM_TIMEOUT:-1800}"
    # Absolute path: the hermetic PATH excludes homebrew, and utmctl must be
    # reachable at /Applications/UTM.app anyway (the binary hardcodes it).
    utmctl=/Applications/UTM.app/Contents/MacOS/utmctl
    # The VM shares the parent of this repository; the guest sees the repo at
    # Z:/<its basename>. Markers land at the share root — outside the repo, so
    # nothing pollutes the working tree.
    host_repo="{{ justfile_directory() }}"
    share_root="$(dirname "$host_repo")"
    guest_dir="Z:/$(basename "$host_repo")"
    runid="__vm-$(date +%s)-$$"
    # Read first, searched after: utmctl piped into grep -q can be killed by
    # SIGPIPE at the match, which pipefail reads as the vm not running.
    status="$("$utmctl" status "$vm_name")"
    grep -q started <<< "$status" \
        || { echo "vm '$vm_name' is not running (utmctl status: $status)" >&2; exit 1; }
    # shellcheck disable=SC2016 # the template expands in the GUEST bash, by design
    "$utmctl" exec "$vm_name" --cmd "C:/Program Files/Git/bin/bash.exe" -l -c \
        'cd "$1" && just "${@:3}" > "Z:/$2.log" 2>&1; echo $? > "Z:/$2.exit"' \
        bash "$guest_dir" "$runid" {{ args }}
    # Stream the guest log as it grows (line-count bookkeeping — no background
    # tail to babysit), so a slow run looks slow instead of stuck.
    log="$share_root/$runid.log"
    printed=0
    drain() {
        [ -f "$log" ] || return 0
        total="$(wc -l < "$log")"
        if [ "$total" -gt "$printed" ]; then
            tail -n "+$((printed + 1))" "$log"
            printed="$total"
        fi
    }
    deadline=$(( $(date +%s) + timeout ))
    while [ ! -f "$share_root/$runid.exit" ]; do
        drain
        if [ "$(date +%s)" -ge "$deadline" ]; then
            echo "timed out after ${timeout}s — the guest may still be running ($log left behind)" >&2
            exit 124
        fi
        sleep 2
    done
    drain
    status="$(tr -d '[:space:]' < "$share_root/$runid.exit")"
    rm -f "$log" "$share_root/$runid.exit"
    exit "$status"
