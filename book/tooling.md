# Project tooling

Every Farcloser repository pins its build and CI tooling — `just`, `shellcheck`, `go`, the
Go-built analyzers, and the rest — through [hermetic](https://github.com/forkcloser/hermetic)
and the `.limen/tools/go.mod` directives. Mandatory, with no exception, like the
[mandatory files](./mandatory-files.md): a repository declares its tools in a committed
`.hermetic/hermetic.toml`, their files are recorded by digest in a committed
`.hermetic/hermetic.lock`, and every human and agent who touches it gets the same verified
versions.

## The requirements

Tooling is not a place for "latest." The tools a repository builds and tests with must be:

- **Pinned exactly.** Any version change can break the build — `golangci-lint` and `go`
  especially. A repository resolves to one known set of versions, not whatever a machine has.
- **Per-project.** Different projects need different versions, with no global conflict.
- **Verified.** Held to what its publisher signed before it is ever unpacked, not "download
  whatever the source serves."
- **Sealed.** A recipe runs the project's tools and nothing else: not what the machine
  happens to have on `PATH`, not what the caller's environment happens to export.
- **Low-maintenance.** Updates are a reviewed, automated PR, not hand-edited install scripts.

## hermetic

One program, ours, answers all five. What a repository commits:

- **The manifest**, `.hermetic/hermetic.toml`: the platforms the project is for, and one
  entry per tool. An entry says where the tool's file is published (`source`, an https
  address written with `{version}`, `{os}`, `{arch}`), at which `version`, which names it
  `provides`, and **its evidence**: the attestation GitHub holds for the file, a sigstore
  bundle the publisher serves, an OpenPGP or minisign signature, each with the identity it
  must come from. An entry that gives a protection up says so, in the manifest, with the
  reason (`opt-out.authenticity = "…"`), where a review reads it. There is no registry
  between a project and a publisher: the entry is the whole description.
- **The lock**, `.hermetic/hermetic.lock`: per tool and platform, the address, the digest
  and size of the file, the digest of the tree it unpacks to and the path of each name.
  Written by `hermetic lock`, which resolves every platform of the manifest, not the
  machine's own alone, and verifies the evidence before a file is unpacked. Installing and
  running compute nothing: they hold what they fetch to the lock. A lock that no longer
  matches its manifest is stale, and a stale lock runs nothing.

What it does with them:

- **Names.** `hermetic allow`, once per clone, is the trust gate: it shows what the project
  asks of the machine (the programs of the host it names, the variables it lets through,
  the protections its entries give up) and links each name the manifests declare into
  hermetic's `bin`, the one directory a shell has on its `PATH`. A name typed in the
  project's tree runs the project's tool; the same name in another project runs that
  project's. A tool is fetched at its first call.
- **The seal.** A tool typed by name, and everything it starts, runs in an environment
  hermetic builds, not one it inherits. `PATH` is the project's tools, then the directories
  of the project its manifest adds (`path`), and nothing of the operating system. A program
  of the host the recipes run is named in the manifest, by operating system, with the one
  file it is (`[system.darwin]`, `git = "/usr/bin/git"`); nothing vouches for it, and
  `allow` says so. The variables are what a process needs on its system, what the machine's
  own configuration passes, what a job of GitHub Actions is, and what the manifest names
  (`pass-env`, `env`); `hermetic exec --explain -- true` lists each one and the layer that
  let it in. So `just` typed in a checkout is sealed, and so is every recipe: a recipe that
  runs a program nobody declared fails on every machine alike, the author's included.
- **`hermetic exec -- <command>`** runs one command sealed, by the committed files alone:
  no gate, no name on anyone's `PATH`. It is how a CI job runs the project's tools. A
  job's steps are the runner's: each has variables of its own (its inputs, the token it was
  given) and the runner's programs, and its shell is `bash`, a name the baseline declares;
  with the names on the job's `PATH` the step itself would be sealed and lose both. So the
  `setup-hermetic` action puts the program on `PATH` and never the names, and a step says
  `hermetic exec -- just lint`: the seal starts where the project's code does.
- **The cooldown.** A version published days ago is not taken without a decision: `lock`
  refuses it, saying when it will be taken. The window is hermetic's default, set per
  origin in the manifest (`cooldown`); our own organizations' releases wait for nothing.
- **Four variables**, any other `HERMETIC_*` refused by name: `HERMETIC_HOME` (the one
  directory hermetic keeps everything in; unset, the system's own places for an
  application's data), `HERMETIC_GITHUB_TOKEN` (presented to GitHub's API and to nothing
  else; it is no part of a sealed environment), `HERMETIC_PROJECT` (the project, outright:
  a script that leaves the checkout to build, in the runner's temporary directory or a
  scratch one of its own, exports it before it leaves, and the `setup-hermetic` action
  exports it for the whole job) and `HERMETIC_OFFLINE`.

### limen's baseline is an include

The tools every repository runs are not each repository's to describe. They are limen's:
`.limen/hermetic.toml`, with its own lock beside it, both resolved once, in limen, and
content-pinned everywhere else. A project's manifest includes it:

```toml
[[include]]
path = ".limen/hermetic.toml"
```

and holds what is the project's own: the `limen` it pins, its Go toolchain, the tools only
it needs, and the environment its recipes run in. A project locks its own entries alone; a
limen bump moves the baseline and its lock together, as two files limen wrote. A canonical
tool at another version is an entry of the project's own that says `overrides`; nothing in
the included file is edited.

**`go` is the project's own, by design, and not in the baseline.** A standard-library
vulnerability is fixed by a Go patch release, govulncheck reports it in every repository's
security lane the day the advisory lands, and the fix must not wait for a limen release. So
`limen fix` seeds the entry once, from limen's own manifest (the version the running
release was built and tested with), and Renovate bumps it per repository from then on. A
repository that lags is caught twice: `GOTOOLCHAIN=local` refuses a `go.mod` ahead of the
pin, and the security lane names the stdlib finding until the bump lands. The `go.mod`
baseline rule is unchanged: the directive stays the release that was decided, whatever the
toolchain pinned to build. No other canonical pin meets that test.

<a id="go-source-analyzers-are-gomod-tools"></a>
### Go-built tools are `go.mod` tools

**No Go-built tool is an entry of the manifest where the pinned toolchain can build it.**

**The line is who compiles it, and the pinned toolchain should, wherever `go get` can.** A
prebuilt Go binary from an upstream release carries that upstream's standard library, built
with whatever Go they used that day; a fix in `net/http` or `crypto/tls` reaches it only
when they rebuild, and the `binaries` security lane found most of the pinned ones behind. A
tool built here by the pinned `go` from a `tool` directive carries the toolchain we chose,
its source fixed by module hash and verified against the Go checksum database. So a pure-Go
tool is a tool directive: the analyzers, whose correctness also depends on the compiler
matching the toolchain; the tools whose upstream ships no binary (`git-validation`,
`godolint`, `dot`); and `golangci-lint`, which embeds Go's type checker and, built with the
toolchain it analyzes, can no longer skew from it. What stays in the manifest is what
nothing here compiles: tools in other languages; limen's own binaries, `limen` and
`limen-lint-go`, one release whose evidence every repository holds it to (built by
the release workflow with the pinned toolchain, and neither loads Go source); the Go
tools a write job runs, `gh` and `cosign`, and in the release job, which holds `contents`,
`id-token` and `attestations` write, `goreleaser` and the `syft` its `sboms:` section runs:
each is held, when it is locked, to its upstream's signed release (a sigstore bundle over the
checksums, bound to the release workflow, and GitHub's attestation), where a build here would fetch
and compile each one's whole module graph inside the most privileged job and leave the binary
that signs and attests our release, and writes our SBOMs, with no provenance of its own;
`forkcloser/go-compress`, whose programs (`tar`, `xz`, `zip` and the rest) answer to bare names
on every PATH, a build script's and a shell's, where a tool built into `.build/tools/` is
reached only by its path; and `farcloser/ossein`, which links Virtualization.framework
through cgo. Everything else Go is a tool directive, the test runner (gotestsum) and the YAML
formatter (yamlfmt) included: they run in the read-only lanes.

**One module per tool whose graph must stay upstream's.** The shared `.limen/tools/go.mod`
resolves every directive's dependencies together, and minimal version selection lifts a
dependency two tools share to the newest either wants — a binary its upstream never tested.
golangci-lint bundles over a hundred analyzers and says so itself: source builds are
unsupported, the `go tool` form tolerable only from a dedicated module. So it lives in
`.limen/tools/golangci-lint/go.mod`, alone, resolving to exactly upstream's graph; `_go-tool` in
`lib.just` builds from the isolated module when one exists and from `.limen/tools/go.mod`
otherwise, and the `gotools` rule seeds the module in every Go repository. NilAway gets the same
in `.limen/tools/nilaway/go.mod`, for a different reason: no tagged release, a pin by
pseudo-version, breaking changes announced upstream. The one hand check at each bump: an
upstream `replace` directive, which does not apply across modules and would make a source build
a different program from the release — none today.

For a tool that **loads Go source** — `deadcode`, `govulncheck`, `go-licenses`, anything on
`go/packages` — the gap is a correctness failure, not only a provenance one: such a tool
embeds the source loader of the Go that compiled *it*, and compiled by go1.N it cannot read a
module that declares go1.N+1. CI never sees it (every runner builds fresh with its own pin);
it surfaces on a laptop that works on two repos with different Go pins, as an analyzer
refusing sources it should read. Met in the wild: a *prebuilt* golangci-lint with gocritic on
`enable-all` exits with no findings at all under the hermetic `GOROOT=''`, because ruleguard
loads its embedded rules through the source loader of the Go that built the binary, whose
root does not exist on this machine; the source-built one carries the pinned toolchain's
root and passes.

The fix is Go's own: every Go-built tool is a `tool` directive, built from a pinned
requirement by the module's own pinned toolchain, so the skew is impossible by construction.
They live in **`.limen/tools/go.mod`, a module of their own** (`<module>/tools` in a Go repository,
`tools` elsewhere), not in the project's `go.mod`: a `tool` directive drags the tool's whole
dependency graph into the declaring module as `// indirect` requirements, and everything a
library's `go.mod` requires is inherited by every consumer's module graph, `go.sum` and
dependency scanners, so limen's tools stay out of the project's graph. The project's own
`go.mod` is the project's: what tool directives it carries, a code generator pinned to the
runtime it generates for say, is the project's call, and limen never reads or rewrites them.
The nested module keeps the pin
next to the code, under the same toolchain and GOSUMDB, and Renovate's `gomod` manager finds
nested `go.mod` files on its own and proposes the module a `tool` directive names, though Go
lists it as `// indirect`: limen's tools and one the project adds alike, since the shared
preset leaves `.limen/tools/` out of the content-pinned files it silences. The recipes build each tool natively once (`go -C .limen/tools build`, into
`.build/tools/`) and run that binary — per platform for the analyzers — because `go tool`
honours `GOOS`/`GOARCH` and would cross-compile the tool. Nothing puts one on `PATH`: a bare
`golangci-lint` in a `.justfile`, a script or a workflow runs whatever `PATH` holds — under
the seal nothing at all — and the `baretools` rule fails it.

Every repository carries the module, not only Go ones: `git-validation` (commit hygiene),
`godolint` (Dockerfiles) and `dot` (profile graphs; `forkcloser/dot`, graphviz compiled to
WASM) run everywhere, and every repository pins `go` in its own manifest to build
them. A Go repository adds the three source analyzers. The `gotools` rule requires `.limen/tools/go.mod` with the directives, and `limen fix`
creates the module and adds them.

**A tool the recipes run is never older than the one limen ran them with.** The recipes of a
limen release are proven, in limen's own lanes, with the versions its own tools modules
require, and with no older: a recipe that starts passing a flag a tool learned in its last
release is green there and breaks, at the recipe, in every repository a version behind. So
those versions are a floor. The `gotools` rule fails a required tool declared below this
limen's version of it, in `.limen/tools/go.mod` or in an isolated tool's module, naming the
tool and both versions, and `limen fix` raises it with `go get -tool <pkg>@<version>`; on a
Renovate bump of limen the relock workflow's fix does it on that branch, so a tool moves
with the release that needs it. A module fix writes, to create it or to add or raise a tool
in it, is left with no requirement older than limen's own module of that name carries:
`go get -tool` resolves a tool's requirements to the least its upstream asks for, and limen's
module may be past that on a security fix, which a repository enrolled that day would
otherwise start without. The check holds the tools alone; in a module fix has no cause to
write, a requirement moves on the repository's own alerts. Above the floor the version
stays the project's: Renovate
moves it ahead as before, and fix never lowers one. Only the tools limen requires are held;
one the project added is its own. This narrows what "the project's own module" meant: the
project still owns the file and may run ahead, but not behind. A development build of limen
pins nothing and judges no floor.

Adding, pinning, bumping or removing one goes through the same recipes as a tool of the
manifest, never by hand: `just do tools add|set|remove` take the package path as it stands in
`.limen/tools/go.mod`, `just do tools update` the command it builds as (or nothing, to move every
tool, the manifest's included), and the recipes tell a Go package from a tool of the manifest
by the first path element — a module root is a host and carries a dot, a GitHub owner cannot.
Underneath they run `go -C .limen/tools get -tool <pkg>@<version>` (`@latest`, `@none`) and `go -C
tools mod tidy`, then build the tool into `.build/tools/`: a bad pin fails in the recipe, not at first use.

## Tools without upstream binaries: the sourcing ladder

hermetic consumes published files; it builds nothing. When a tool's upstream publishes no
usable release binaries, work down this ladder; each rung is a weaker trust position than
the one above, and the rung is chosen deliberately, not by whatever happens to exist:

1. **Upstream binaries, signed by upstream** → an entry of the manifest, with their
   evidence, done. Beware *lookalikes*: a build someone else publishes under a name that
   suggests the project is not the project's. The one widely carried curl build is a
   solo-maintained organization whose binaries ship unsigned — for a tool that bundles its
   own TLS stack, below our bar.
2. **A signed, maintainer-operated channel outside GitHub** → an entry whose `source` is
   that channel's address and whose evidence is the signature it serves; its versions are
   listed from wherever the project tags them (`versions`).
3. **Nothing trustworthy exists** → a first-party `build-<tool>` repository: fork and audit
   the best available build scripts once, run them in our CI, attest the artifacts
   (`actions/attest-build-provenance`), and pin the result like limen itself. The `build-`
   prefix marks the "we build someone else's project" class; a rebuild of the same upstream
   version is a fourth tag segment ([forks](./forks.md)). Building is the last resort, a
   standing maintenance commitment (toolchain rot, upstream CVE cadence), so a repo on this
   rung has Renovate watching the upstream.

### Case study: curl

The baseline needs a curl with dependable TLS 1.3 on every platform, and no single
trustworthy upstream channel covers them all, so curl is packaged first-party by
`packcloser/curl`, one package for every platform (rung 3 carrying a rung-2 import):

- **Windows**: rung 2 exists. The curl project itself operates
  [curl-for-win](https://github.com/curl/curl-for-win): reproducible static builds, signed
  four ways (sigstore bundle, minisign, SSH, PGP), distributed at
  `https://curl.se/windows/dl-<version>_<rev>/curl-<version>_<rev>-{win64,win64a}-mingw.tar.xz`
  (`win64` = amd64, `win64a` = arm64; a `.txt` sidecar carries the SHA256; the archive root
  is `curl-<version>_<rev>-<cpu>-mingw/` with `bin/curl.exe`). `packcloser/curl` imports
  these artifacts, sigstore-verified in CI, so every platform's file comes from one release of ours, attested as
  one, and Renovate watches the curl.se index.
- **Linux / macOS**: no rung-2 channel — curl-for-win *builds* these but does not distribute
  them (its deploy lane is windows-only; verified, not assumed). Hence rung 3:
  `packcloser/curl` runs curl-for-win's own build scripts at an audited commit pin for the
  linux (static musl) and macOS (arm64) legs, the same lineage as the imported windows
  binaries, every archive GitHub-attested.

### Not a rung: the runner's package manager

No CI job installs from the runner's distribution: no `apt-get install`, no `brew install`,
no `choco` or `winget`, nothing of the kind. A toolchain a build needs — a cross compiler, a
library's headers, autotools — is a pinned, verified artifact like any other tool: a tool
of the manifest when a usable file is published, an artifact of the manifest when it is an
archive the build reads, the ladder above when nothing trustworthy is published. Two reasons, each enough on its own:

- **It is the one unpinned, unverified input.** The runner image's mirror serves whatever
  the distribution carries that day: no digest in the repository, nothing for Renovate to
  move, nothing a lock records, nothing a reader of the pins can audit. "Pinned means by digest" ([dependencies](./dependencies.md)) has no exception for
  it.
- **It fails in the dark.** The mirror is Azure's, shared with every GitHub-hosted runner,
  and its failures are silent waits: erofs's cross-build job stalled on `apt-get install mingw-w64`
  three times in a day, twenty minutes each with nothing in the log, during an Azure mirror
  failover ([actions/runner-images#15040](https://github.com/actions/runner-images/issues/15040)).
  Bounding and logging the step ([forkcloser/go-erofs#196](https://github.com/forkcloser/go-erofs/pull/196))
  makes the stall visible; dropping apt is the fix.

Two things are not CI runner steps and stay as they are: a container image a repository
builds, where the base is pinned by digest and apt reads a dated snapshot of the archive
(ossein-kernel's build image: a `repo@sha256:…` base, `snapshot.debian.org` at one
timestamp), so the install is as reproducible as the image; and a script a developer runs
by hand on their own machine ([VM testing](./vm_testing.md) installs UTM with Homebrew).


---

## Signatures: verify whenever published

A digest pins *the bytes we saw first*; a signature binds those bytes to the **publisher's
identity**, which is what survives a compromised release: an attacker who can swap an asset
can swap the checksum file next to it, but cannot sign as the publisher. So,
unconditionally: **whenever an upstream publishes signature material — a Sigstore bundle,
GitHub artifact attestations, an OpenPGP or minisign signature, an Authenticode-signed
binary — the consuming side verifies it.** "Present but unchecked" fails review. Where the
verification lives depends on who downloads:

- **Tools and artifacts of a manifest**: in the *entry*, and it is not optional. hermetic
  takes no tool without evidence unless the entry gives authenticity up in writing, with
  the reason; `add` looks for what the release publishes and writes what it found, and the
  identity an attestation or a bundle must come from (the repository, its numeric ids, the
  signing workflow, the ref) is part of the entry. `lock` verifies it for every platform.
- **Our own releases**: sign *and* verify. Releases sign `checksums.txt` keyless from CI (the
  goreleaser cosign lane), GitHub attests each archive, and every consumption point holds
  both to the release workflow's identity at the exact tag: the `limen` entry of every
  repository's manifest carries them.
- **Hand-rolled downloads** (bootstrap scripts and installers that run before hermetic
  exists): the script verifies inline — pinned sha256 at minimum, plus whatever the
  publisher signs (`limen-install.ps1` verifies the Git for Windows installer's Authenticode
  signature and pins the signer's identity, on top of the hash).

One blind spot to police deliberately: nothing on our side fails when an upstream **starts**
publishing signatures for a tool whose entry gave authenticity up. That gap is closed by
sweep: `hermetic verify --no-opt-outs` fails on every protection an entry gives up, by
name, and the sweep is that list read against what each upstream publishes today.

`hermetic verify`, with no flag, is the standing check: every tool resolved again from its
source, for every platform, held to the lock; it writes nothing. It is the `tools` lane of
`just lint`.

## Machine setup: limen-install (one-time, per machine)

Machine setup is one bootstrap, the
[`limen-install`](https://github.com/farcloser/limen-install) script: it installs
**hermetic** from its release, verified against the release's `checksums.txt` (whose sha256
the script pins) and GitHub's build provenance, puts hermetic's `bin` on the shell's `PATH`,
one line and nothing else, and makes `limen` available outside any project, to scaffold
one. **Never a `brew install`** of a tool a project pins: under the seal Homebrew's
directory is on no recipe's `PATH`.

Run it from a clone:

```bash
git clone https://github.com/farcloser/limen-install && ./limen-install/limen-install
```

Never from a Homebrew formula: a `post_install` runs in Homebrew's sandbox and cannot write
the user's home ([homebrew](./homebrew.md)).

A second, optional bootstrap in the same repository, `limen-install-agent`, sets the machine
up so a coding agent can commit and push as its own identity
([identity and keys](./identity.md)).

---

## Scaffolding a new project

This repository's own files ([`.hermetic/hermetic.toml`](../.hermetic/hermetic.toml),
[`.limen/hermetic.toml`](../.limen/hermetic.toml)) are the canonical reference.

```
repo/
├── .hermetic/
│   ├── hermetic.toml                 # the manifest: the include, the limen pin, go, the project's own tools
│   └── hermetic.lock                 # WRITTEN BY hermetic — commit it
├── .limen/hermetic.toml              # limen's baseline, included by the manifest
├── .limen/hermetic.lock              # its lock, resolved in limen
├── renovate.json                     # automated version bumps
└── .github/workflows/relock.yaml     # writes the lock again in Renovate PRs
```

What `limen` holds a repository to ([enforcement](#enforcement)): the two baseline files,
byte for byte; a manifest that includes the baseline and pins `limen`; a committed lock.
Everything else in the manifest is the project's: its platforms, its own tools, the host
programs its recipes name, the variables it lets through.

`limen bootstrap <dir>` writes all of it: the baseline, a manifest seeded from limen's own
(the include, `limen` at the running release, `go` at the version that release was built
with), the lock (`hermetic lock`), and then fetches the tools (`hermetic install`). What is
left to the owner is the trust gate:

```bash
hermetic allow
```

---

## Cloning an existing project

```bash
git clone <repo-url>
cd <repo>

# The trust gate, once per clone: read what the project asks for, link its names.
hermetic allow

# Tools now resolve to the project's pinned versions (each is fetched at its
# first call, held to the committed lock):
just --version
go version
```

Two conditions: hermetic installed (above), and `hermetic allow` once per clone, shared by
its worktrees. Until then a name typed in the tree is not the project's: it runs what comes
next on `PATH`, and hermetic says so at each call. What then just works: byte-identical
tool versions for every developer and CI, since the manifest and the lock are committed.

---

## Day-to-day changes — the `just do tools` recipes

The everyday operations — add, pin to a version, bump, remove — are recipes in the `tools`
module. For a tool of the manifest each is one hermetic command on the project's own
manifest; for a Go-built tool it is the `go get -tool` and the build. hermetic resolves
every platform's file and holds it to its evidence before it writes the manifest and the
lock, and writes neither when anything fails: there is nothing to refresh afterwards and
no install to prove the pin.

```bash
just do tools add    junegunn/fzf                    # add a tool at its latest version
just do tools add    junegunn/fzf <version>          # or at a given one
just do tools set    fzf <version>                   # pin an existing tool, by its name in the manifest
just do tools update fzf                             # bump an existing tool to its latest version
just do tools update                                 # every tool of the project's own
just do tools remove fzf                             # remove a tool
```

What hermetic must be told to take a tool (whom its evidence is from, a protection it gives
up and why, a platform it is not for) is passed through after the recipe's own arguments,
in hermetic's words; when it lacks one, its refusal names the flag.

`add` takes a repository of GitHub, and reads the release's files by their names. Where it
cannot (a file served elsewhere, or a release whose file names say no system or no
architecture hermetic knows), it takes the https address of one platform's file, with the
version after it, and a signature that vouches for the file (minisign, OpenPGP) is named in
the same pass-through; the other evidence an entry can hold (a certificate's signature,
GitHub's word that a release cannot change) is written into the entry by hand. With
`--artifact` the entry is an [artifact](#pinned-artifacts-beyond-tools), not a tool:

```bash
just do tools add <address of the file> <version> --name <name> \
    --openpgp-signature <address> --openpgp-key <address> --fingerprint <fingerprint>
just do tools add <address of the archive> <version> --artifact --name <name> \
    --openpgp-signature <address> --openpgp-key <address> --fingerprint <fingerprint>
```

They are project commands: they change the project's own manifest and never the included
baseline, whose tools move with the limen pin. `set` and `update` refuse a baseline tool the
project does not override, and say whose it is.

These recipes are the interface for any hand-made change. Renovate owns the routine,
unattended bumps.

## Updating a tool

### Manual

`just do tools update <name>` (latest past the cooldown) or `just do tools set <name>
<version>` (exact), as above. Commit the manifest and the lock together.

### Automated (Renovate — the intended workflow)

1. Renovate detects the new release and opens a **per-tool** PR bumping the `version` in
   `.hermetic/hermetic.toml` (the canonical `.limen/renovate.json` carries the managers that
   read the manifest's `source`, `version` and `tag` lines).
2. The `relock` workflow does the repo-specific follow-up **in the same PR**: it runs
   `hermetic lock`, which resolves the new version on every platform, holds it to the
   entry's evidence and writes the lock, and, when the bumped tool is `limen` itself, runs
   the newly pinned `limen fix` so the canonical files move with the pin (a repo is
   coherent only when the limen that wrote its files is the limen it pins; either half alone
   leaves the repo red). In a repository that declares files derived from its pins, it
   regenerates those too ([below](#files-derived-from-a-pin-converge)).
3. You review the changelog and merge, or don't. Each tool is bumped independently.

> **Critical:** Renovate moves a version and **cannot** write the lock. Without the relock
> workflow a bump would merge a stale lock, and **a stale lock runs nothing**. The workflow
> is load-bearing. It is also where a release is held to its evidence: a bump whose file is
> not what its publisher signed never gets a lock, and stays red.

The cooldown is hermetic's, not Renovate's: `lock` refuses a version published inside the
window whatever Renovate waited, so the two are set to agree and the lock is the one that
decides.

### Pinned artifacts beyond tools

Some of what a build fetches is not a tool: a kernel source tarball, a toolchain release
archive, the sources of a C library the build compiles, a test corpus. It is an **artifact**
of the manifest (`[artifacts.<name>]`): a file hermetic never runs, the same on every
platform, held to the same evidence as a tool, locked by digest, fetched with the tools,
and moved by the same commands. A recipe asks where it is
(`hermetic path <name>`) and which version it is (`hermetic show --json <name>`), and never
downloads anything itself: a URL and a sha256 in a
`.justfile`, with a comment saying the digest is a hand step, is the pattern this replaces.

Renovate proposes an artifact's next version as it does a tool's, from the entry: one whose
source is a GitHub release's file is read against that repository's releases, and one
served elsewhere names the repository whose tags are its versions
(`versions = { github-tags = "owner/repo" }`), on the line after `version`, or after `tag`
where the entry has one: Renovate reads it nowhere else in the entry, and hermetic does not
write it. An archive whose versions are tagged nowhere
in that form (a project that publishes on its own server and tags by another scheme) is
one hermetic cannot list: it moves by name (`just do tools set <name> <version>`), and
hermetic asks for a decision, by its flag, where it cannot tell which of two versions is
the later.

### Files derived from a pin: `.converge`

A pin can leave a committed file stale that nothing in Renovate knows follows it. A .NET SDK
patch moves the version of a package the SDK references implicitly; the project's
`packages.lock.json`, restored in locked mode, then refuses the build (`NU1004`) until it is
re-locked. Hosted Renovate runs no post-upgrade task, so such a bump arrived red and stayed
red until a hand re-locked it.

A project with such files declares them and says how they are made:

- **`.converge`**, at the repository root, names them: one path a line, `#` lines and empty
  lines skipped. A path is a tracked regular file, spelled as git names it (no `./`, no
  pathspec), outside `.git`, `.github`, `.limen` and `.hermetic`. A path that ends in a
  slash is a directory, held to the same spelling and the same places, with tracked files
  in it: for a generator whose set of outputs moves with the pin (one file a rule, say), which
  nobody can list ahead of the bump that adds one. Everything under a declared directory is
  derived, so nothing a hand keeps lives there.
- **A `converge` recipe** in the project's `.justfile` regenerates every one of them from
  the tree as it stands, and writes nothing else. Under a declared directory it leaves
  exactly what it makes: a file it no longer makes, it removes. It is idempotent; its
  output does not depend on the host that runs it (the relock workflow runs it on Linux);
  and it fetches nothing itself (an archive it reads is an artifact of the manifest, as for
  the build).
- **`just do lint converge`** runs the recipe and fails when a declared file differs
  afterwards or an undeclared one was touched, and puts the declared files back as it found
  them. A declared directory is compared whole, by the regular files git sees in it: one
  changed, one the recipe makes that the tree lacks, one the tree has that the recipe no
  longer makes. A stale derived file on any branch is then red by its name, not by whatever
  breaks downstream of it. The lane is never in the shared default set: the project names
  it, and it runs where the recipe runs. That is the project's own `lint` when the recipe is
  light and runs on every platform; when it needs a toolchain that is heavy, or that some
  platform lacks, it is the job that already builds with that toolchain, on the platforms
  that have it. A recipe made to do nothing on a platform, so that the lane passes there,
  proves nothing there.

On a Renovate branch the relock workflow brings them along. After its own commit, a job
whose token can read the repository and nothing more runs `just converge` at that head; a
last job commits what the recipe changed, as file contents, for the declared paths alone,
and approves the runs of the final head. The recipe is the project's code, and what it runs
includes the artifact the branch has just bumped, so the job that executes it writes
nothing, and what it hands over is held to the declaration as a clean checkout reads it: a
path changed outside `.converge` fails that job, and nothing of the run is committed. That
last job runs nothing the branch declares, not even its pins: what the recipe's job hands
over is one JSON document, each name with its bytes, and the runner's own `jq` reads it. A
name is then a string and nothing more, no archive is opened, and nothing is unpacked. A declared file is committed under
the name the declaration gives it. Under a declared directory the names are the run's own,
which is what a directory entry grants: each is held to plain path segments below that
directory (none empty, `.`, `..` or `.git`, no control character), a file is written whether
it changed or is new, and a tracked file the run deleted is deleted. A link there, or
anything else that is not a regular file, fails the job. What
the workflow does not judge is the content of a declared file, or of a file under a declared
directory, a new one included: a lock file a compromised SDK wrote is in the pull request's
diff like any other change, and the defence against that SDK is its entry's evidence.

Two files are declared for every repository, by limen and in no `.converge`: the `go.mod` of
a [test module](./testing-go.md#a-test-module) (`internal/<name>/go.mod`) and the `go.sum`
beside it, where git tracks each as a regular file. Renovate tidies a Go module it bumps with
a plain `go mod tidy`, which in a test module adds a requirement of the parent that
`lint go mod` holds to be untidy, so a bump there arrived red. The same job that writes
nothing runs `just do fix go mod` before the project's recipe, and the last job commits the
two files under the same rule as a declared file: their names from its own checkout, their
bytes from the document. The recipe tidies every module of the tree; a change it makes
anywhere else is one nothing declares, and fails the job like any other. A repository with a
test module and no `.converge` runs the two jobs for this alone.

The workflow answers Renovate's pushes alone. A push by anyone else to a `renovate/` branch
runs nothing of it: a commit signed as the bot over a tree someone else pushed is not
something the workflow gives out. That push also ends Renovate's care of the branch: a
commit by an author outside `gitIgnoredAuthors` marks it as modified, Renovate stops
rebasing it, and it goes stale as `main` moves.

So a bump that needs a fix by hand is not fixed on Renovate's branch. It is one whose release
changed what a project's own file must say: the
bumped limen refuses the file on Renovate's push, the run commits nothing, and no file
satisfies both releases. It travels on a branch of the project's own, cut from `main`, as one
change: the pins Renovate's commit moved (the tool's, and each workflow caller's `uses:`
line), the fixed file, and what the workflow would have written, made by hand in its order:
`hermetic lock`, `just fix`, `just converge` where it declares one. It is reviewed as any change, and Renovate closes its own pull
request once `main` carries the version.

<a id="two-runs-per-renovate-bump"></a>
**Two runs per bump, the first one red — by design.** Renovate's push is a bare commit: the
pin has moved, the lock has not. CI fires on it and fails at its first tool, truthfully: a
stale lock runs nothing. Minutes later the relock workflow's
fix-up commit lands and its run is the green one. A red run on a Renovate commit that touches
`.hermetic/hermetic.toml`, followed by a green run on the bot's fix-up, is the expected shape of such
a pull request, and the red says what it is (with derived files, one more: green comes with
the commit that converges them). A Go module bump in a repository with a test module has the
same shape: red on `lint go mod` at Renovate's commit, green at the commit that tidies the
test module. The fix-up's own runs start once the workflow's last job
has approved them, a second runner after the push. It is not made to look otherwise: a job that
skipped the run as "neutral" would add a checkout to every run of every repository and a run
that ends without linting, worse than a true red; and hosted Renovate cannot write the
lock inside its own commit (post-upgrade tasks are self-hosted only). **Cancelled runs**
are the other half of the noise: both workflows cancel an in-progress run on the same ref
when a newer push arrives, so a Renovate rebase or a burst of merges shows a cancelled run
before the one that counts. Merges are gated on a full run of the final tree, the only run
that matters.

**A workflow that pushes to the branch that fires it commits only what it owns.** Its own
push fires it again, so it needs a fixed point: a run on its own commit must find nothing to
commit. The relock workflow has one, since it commits the whole dirty tree, which is clean
on the next run; that whole-tree guard is safe only while it is the one writer on
`renovate/**`, and the day a second one shares the branch, each guards on its own file. A
workflow that owns one file and guards on the whole tree has no fixed point when a sibling
step dirties anything else: limen-install's installer-checksum workflow ran a step that rewrote another
generated file, saw a dirty
tree, committed its own file unchanged, and the empty commit's push fired it again every
thirty seconds (https://github.com/farcloser/limen-install/pull/66). The guard is `git diff
--quiet -- <the file>`, never `git status --porcelain`.

### The pull request's checks after the push — no credential

A push made with the run's own `GITHUB_TOKEN` starts no workflow run by itself: GitHub's
rule against recursive workflows. For a pull request's head it does create the
`pull_request` runs, awaiting approval, and a token with `actions: write` may give that
approval. The relock workflow's last step does: it lists the runs awaiting approval on
the commit it pushed and approves each with its own token, and goes on listing until
thirty seconds pass with none new, since GitHub creates the runs one workflow at a time
and the first one seen is not the set; the pull request's `gate` and `security` checks
report on the new head. No App, no personal token, no secret
anywhere: nothing to register per organisation, nothing to set per repository, nothing to
rotate or leak. The workflow's commits are github-actions[bot]'s, the one address the
seeded `renovate.json` lists in `gitIgnoredAuthors` so Renovate keeps rebasing.

The step waits three minutes for the runs to exist. When none did, it fails, saying the
pull request's checks will not report, and the pull request shows no checks. GitHub can
create the runs later than that: during an incident of its Actions service, the runs of a
commit pushed at 16:43 were created at 16:52, six minutes after the step had given up
(https://github.com/duncanite/mcp-cronometer/actions/runs/46928008105). The remedy is a
rerun of the failed `finish` job, which approves the runs still awaiting on that commit
while it is the branch's head, as the rerun did there. The wait is not made longer for
it: the runs normally exist within seconds, a longer wait makes every true failure slower
to report, and no length covers an incident.

What does not work, tested: a `workflow_dispatch` of the CI on the branch after the push.
GitHub creates the dispatched runs and does not count their checks for the pull request,
which stays at "expected, waiting for status". A GitHub App or a personal access token
does work, as GitHub's documentation suggests for runs without approval, and is a
credential that every account with write access can read from a repository or organisation
secret; the approval needs none.

## Enforcement

`limen check [path]` verifies the `tools` rule alongside the
[mandatory files](./mandatory-files.md). It fails a repository whose `.limen/hermetic.toml`
or `.limen/hermetic.lock` differs from limen's own, byte for byte; that has no
`.hermetic/hermetic.toml`; whose manifest does not include the baseline, or pins no `limen`;
or that has no committed `.hermetic/hermetic.lock`. Whether the lock still matches the
manifest, and whether each file is what its publisher signed, is not limen's to judge again:
it is hermetic's, at every call and in the `tools` lane.

`limen fix` writes the two baseline files, and what is missing: a manifest, seeded from
limen's own with `limen` at the running release (a development build has no version to
stamp and seeds limen's own pin), and a lock, by `hermetic lock`; when hermetic is not
available it says so and leaves the command. It never rewrites a manifest or a lock that
exists: what one lacks is named, and the owner's to add.

Beyond that baseline, *which* extra tools and versions a project pins is engineering
judgment: the tool enforces the invariants, the book carries the reasoning. The same command
runs in pre-commit, in CI and in an agent's workflow. See [`../cmd/limen/`](../cmd/limen).
