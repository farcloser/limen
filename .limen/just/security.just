# DO NOT EDIT MANUALLY.
# This file provides shared tasks common to all projects and managed by limen.
# Project recipes live in the root .justfile, below the shared-baseline import.

set working-directory := '../..'

# Silence just's per-line command echo; recipes announce themselves via _banner.
set quiet

# Shared private _banner recipe (see lib.just).
import 'lib.just'

# Security scans are not linters. A linter judges the tree, and the same tree
# gets the same verdict tomorrow; a scan judges the tree against a database
# that moves on its own, so a green turns red with nothing pushed. Hence a
# family of their own, apart from lint, and a CI lane of their own
# (.github/workflows/security.yaml), so a new advisory reddens one check that
# says what it is, and a red here is answered by a bump, not by a code change.

# The Go scans live in their own submodule: `just do security go` runs them
# all, `just do security go <recipe>` (vuln) runs one.
mod go 'security-go.just'

# A submodule's recipe IS addressable as a dependency (go::default); only a
# bare module path (go) is not. tools is last: just stops at the first lane
# that fails, and a source's bad minute must not hide the scan of that run.
default: links go::default tools

# Here and not in lint: a link's verdict is the web's, not the tree's, and moves
# without a push, exactly a scan's shape; in lint it reddened every verify leg
# and gate on one host's bad minute, five times over.

# Check the links the repository's Markdown and HTML write, with anchorite.
links: (_banner "security" "links")
    #!/usr/bin/env bash
    set -euo pipefail
    # The repository's own configuration, at its root, where it has one.
    check=(anchorite check)
    if [ -f .lint-links.toml ]; then
        check+=(-config .lint-links.toml)
    fi
    # The commit a change starts from (SECURITY_LINKS_BASE, the pull request's
    # base in CI): a link that got no answer, or that its host would not show,
    # does not fail a change whose base holds it already. The default
    # branch's own runs are given no base and hold every link.
    if [ -n "${SECURITY_LINKS_BASE:-}" ]; then
        check+=(-base "$SECURITY_LINKS_BASE")
    fi
    # anchorite asks GitHub's API for GitHub's links, with a token: the job's
    # in CI (limen-security.yaml), the laptop's own gh login otherwise. In
    # its environment, never an argument; with none it asks the pages, which
    # turn a runner away, and says so.
    token=${GH_TOKEN:-$(gh auth token 2>/dev/null || true)}
    GH_TOKEN="$token" "${check[@]}"

# Every Go binary the pins name carries its own copy of the standard library, built
# by its upstream with whatever Go they used that day: a fixed net/http or
# crypto/tls reaches us only when THEY rebuild. This scans each such binary
# against the Go vulnerability database (fetched once, see _vulndb in
# lib.just), by the symbols it links, so a known standard-library or module
# vulnerability in a pinned tool is seen the day the advisory lands, whoever
# built it. The binaries the pinned toolchain builds here (.limen/tools/go.mod) are
# the go vuln lane's; this one is for what we did not build. Enumerated from
# the manifest: every name a tool provides on this host, the file `hermetic
# which` says it runs, and `go version -m` tells a Go executable from the rest.
#
# Named, not yet in the default set: its first run found every pinned Go
# binary but the toolchain's own, golangci-lint and limen carrying known
# vulnerabilities, and a red no repository can clear is noise. It joins the
# default set once the pinned tools are built here with the pinned toolchain.
binaries: (_banner "security" "binaries") (_go-tool "govulncheck" "golang.org/x/vuln/cmd/govulncheck") _vulndb
    #!/usr/bin/env bash
    set -euo pipefail
    db=$(cat "$LIMEN_BUILD/vulndb.url")
    names=$(hermetic list --json | jq -r '.tools[].name' | while IFS= read -r tool; do
        hermetic show --json "$tool" | jq -r '.platforms[] | select(.host) | .provides[].name'
    done)
    # A newline-delimited list, not an associative array: macOS ships bash 3.
    seen=$'\n'
    fail=0
    for name in $names; do
        path=$(hermetic which "$name" 2>/dev/null) || continue
        [ -f "$path" ] || continue
        case "$seen" in *$'\n'"$path"$'\n'*) continue;; esac
        seen="$seen$path"$'\n'
        go version -m "$path" >/dev/null 2>&1 || continue
        echo "→ $name"
        # A darwin universal binary (goreleaser ships one) is beyond govulncheck's
        # reader; the other platforms' legs scan that tool's thin binaries, so
        # the darwin leg says so and moves on rather than failing on a format.
        if ! out=$("$LIMEN_BUILD/tools/govulncheck" -db "$db" -mode binary "$path" 2>&1); then
            case "$out" in
                *"unrecognized binary format"*) echo "  skipped: universal binary, scanned on the other platforms";;
                *) printf '%s\n' "$out"; fail=1;;
            esac
        fi
    done
    exit "$fail"

# What each tool's source serves today is what the lock records: hermetic
# resolves every tool again, for every platform, holds each file to the
# evidence the manifest names, and writes nothing. Here and not in lint for
# the reason links is: the verdict is the sources', which move without a
# push. Whether the lock still matches the manifest is not this lane's: a
# stale lock runs no recipe at all, and `hermetic lock` is its repair.
tools: (_banner "security" "tools")
    {{ hermetic_api }} verify
