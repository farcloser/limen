# Dependencies — Go

The Go form of [dependencies](./dependencies.md): the `go` directive, `replace`, the
command-line and logging libraries a program may take, and ports from the standard library.

## The baseline version

A module's `go` directive is the baseline: one Go release, the same for every module of
every repository, written as that release's first version, `go 1.N.0`, unless a dependency
requires a later patch of the same release. Which release is a decision, and it is written
in one place, the [working agreement](../AGENTS.md#code): the release whose language and
standard library the code is written against. It is set when the codebase needs what a
release brings, and it stays until the next decision. A module on an earlier version moves
up; none requires a newer release.

- **Not the earliest release upstream supports.** That would ask the least of a consumer,
  and would keep every module from what a later release brings; the baseline is where the
  code needs it to be.
- **Not the toolchain's release either.** A new Go release moves the pin that builds, in
  each repository, as soon as Renovate proposes it; the directive stays where it was
  decided, so a module does not start requiring a release because one came out.
- **Every module, a test module included.** A module kept apart to hold a package's tests
  ([a test module](./testing-go.md#a-test-module)) is held to the baseline like the one it
  tests.
- **`.0`, unless a dependency needs a later patch.** The directive is the minimum a builder
  and every consumer must run: a module saying `go 1.N.8` refuses to build with `1.N.4`
  under `GOTOOLCHAIN=local`, and forces every importer up with it. Patch fixes reach a build
  through the toolchain the repository pins (its own `go` entry in
  `.hermetic/hermetic.toml`, kept at the latest release), not through the directive. A
  module cannot sit below its dependencies, though: with a dependency on `go 1.N.8`, a
  module on `go 1.N.0` refuses to build, and `go mod tidy` raises it to `1.N.8`. So the
  directive is the higher of `1.N.0` and the highest any dependency requires; `go mod edit
  -go=1.N.0` followed by `go mod tidy` lands on it. `go mod init` writes whatever patch
  level the toolchain that ran it had, which is how repositories drift across a line; a new
  module's directive is settled the same way.
- **Not the bare `go 1.N`.** Go orders `1.N` before `1.N`'s release candidates, so it
  admits a toolchain that is not a release; `1.N.0` is the release.
- **A dependency that needs a newer release waits.** Taking a dependency on `go 1.(N+1)`
  would raise the module past the baseline: the module stays on the dependency's last
  release that supports the baseline until the baseline moves.
- **The tools modules are the exception.** `.limen/tools/go.mod` and
  `.limen/tools/<name>/go.mod` are built only by the repository's pinned toolchain and never
  imported, and `go mod tidy` raises their directive to whatever the tools themselves require.
  Their directive is left to that.

## No replace, ever

A `replace` directive is never committed: not in `go.mod`, not in a nested module, not
through a relative path to a sibling checkout, and no configuration that permits one is
committed either (`gomoddirectives`' `replace-local` or `replace-allow-list`, in a
`.lint-go.yaml` or anywhere else). There is no case where it is right.

A local replace has one legitimate use: working on two modules at once, on one machine,
while a change travels from one to the other. It lives in the working tree for as long as
that takes, and is gone before anything is committed. What is committed builds from
published versions only, so that the build a reviewer, CI, or a consumer runs is the one
the author ran — a replace makes the module build from whatever happens to sit at a path,
which nobody else has, and which the checksum database never saw.

When the change a module needs is not tagged yet, require the commit that carries it: a
pseudo-version (`go get <module>@<commit>`) is published like a tag — the module proxy
serves it, the checksum database records it. The commit must already be on the owner's
default branch: one from an unmerged branch can be rewritten or vanish, and the pin then
names code that never landed. When a tag is wanted instead, ask the owning session for a
release. A tool module nested in a repository requires its parent's published version like
any other consumer, or becomes part of the parent module. A
[test module](./testing-go.md#a-test-module) does neither: it does not name its parent at
all, and is built with it in a workspace the recipes write at run time.

The baseline refuses `replace` by default (gomoddirectives), and `exclude` with it, being a
replace by other means.

## A module that changes its path

A module of ours whose path changes (its repository renamed or moved to another
organization, the module published under our import host) leaves every consumer requiring
the old one. The old path's repository still answers on GitHub, where the old name
redirects, and a module without a tag is required at a commit: Renovate proposes that
requirement's next commit from the repository's head, whose `go.mod` now declares the new
path, and go refuses it (`module declares its path as … but was required as …`). `go.sum`
is never written, every lane fails, and no rebase or rerun turns that pull request green.

Renovate's Go manager cannot replace one module by another, so the shared preset names each
old path and proposes nothing for it (`.limen/renovate.json`, the moved modules rule). The
change that moves a module adds its old path there. A consumer adopts the new path by hand,
the requirement and every import in one pull request; until it does, its requirement stays
where it was, and receives no fix.

## Command lines and loggers: the standard library first

Two dependencies every program is tempted into are a command-line parser and a logger, and
both are decided once, for the fleet.

- **The command line.** The standard `flag` package is acceptable, and is the right size for
  a fork and for a lightweight tool: one program, a handful of flags, no subcommand tree.
  [kong](https://github.com/alecthomas/kong) where a command tree makes sense. A full-blown
  application, one with a process to set up (locations, logger, crash reporter, shutdown
  handlers), goes through [primordium](https://github.com/mycophonic/primordium)'s `app`
  package, which runs it through `Main`. No cobra, no urfave/cli, no other command-line
  library: the baseline's `depguard` denies them, and the overlay cannot allow a baseline
  deny.
- **The logger.** `log/slog` is the only facility ([logging Go](./logging-go.md)), with
  [tint](https://github.com/lmittmann/tint) through primordium's `app/logger` for a command
  whose console output is for people. klog, logr, logrus, zap, zerolog, a wrapper around
  slog, and a logger built on `log` or `fmt` go, in a fork as in a new program; the one
  exception is a structural constraint, an upstream whose public API takes a logr sink,
  and that is named in the fork's overlay with the reason.

## A port from the standard library is read beside the toolchain's source when revisited

A function ported from the standard library — `os.CreateTemp` under another share mode,
`syscall.Open` with `FILE_SHARE_DELETE` — drifts as upstream moves. When it is touched,
it is read beside the current toolchain's source, the pinned one (`go env GOROOT`
names it), function by function, and each difference is adopted or
named: a divergence kept goes in the package doc with the platforms or versions it
concerns, so the next reader comparing the two does not find it again, and one adopted
gets the differential check beside the original. The source is the reference, never
memory: a review round's "upstream returns EINVAL there" read right and was wrong
against the file. The trap: a difference that looks like a gap may be upstream's own
doing elsewhere. Go's runtime sets the process's long-path bit on Windows from
10.0.15063, so the `\\?\` prefix `os` adds to a long path is dead on every platform
this project runs, and porting it would have been sixty lines nobody could exercise
(https://github.com/mycophonic/primordium/pull/166, which adopted the one real
difference, the FILE_FLAG bits of an open flag, and named the other).
