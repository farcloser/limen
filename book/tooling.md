# Project tooling

Every Farcloser repository pins its build and CI tooling — `just`, `shellcheck`, `go`, the
Go-built analyzers, and the rest — through [aqua](https://aquaproj.github.io/), run as
[hermetic](https://github.com/forkcloser/hermetic), the toolset's own build of it, and the
`.limen/tools/go.mod` directives. Mandatory, with no exception, like the
[mandatory files](./mandatory-files.md): a repository declares its tools in a committed
`.hermetic/hermetic.yaml`, and every human and agent who touches it gets the same verified
versions.

## The requirements

Tooling is not a place for "latest." The tools a repository builds and tests with must be:

- **Pinned exactly.** Any version change can break the build — `golangci-lint` and `go`
  especially. A repository resolves to one known set of versions, not whatever a machine has.
- **Per-project.** Different projects need different versions, with no global conflict.
- **Secure.** Verified on install, not "download whatever the source serves."
- **Low-maintenance.** Updates are a reviewed, automated PR, not hand-edited install scripts.

The approach this replaced — a `Makefile` shelling out to `go install` for Go tools and
`brew`/`apt` for the rest — was unpinned, split across two mechanisms, and heavy on manual
maintenance.

## Why aqua over Nix

Both pin versions and both are cross-platform; the choice came down to fit against the
requirements:

| Axis | Nix | aqua |
|---|---|---|
| Exact **per-tool** version pin | Clunky: one `nixpkgs` commit pins *everything*; independent versions need separate inputs | **Native**: `owner/repo@version` |
| Per-project | Yes (flake) | Yes (`.hermetic/hermetic.yaml`) |
| Unifies Go + non-Go tools | Yes, through a heavy apparatus | Yes, one manifest |
| Security model | Hermetic, source-hash-pinned builds (strongest for *source*) | Checksum + cosign/SLSA for binaries; GOSUMDB for the `go.mod` tools |
| Update automation | Manual, multi-input juggling | **Renovate-native**, per-tool PRs |
| Upstream-release latency | Packaging layer adds delay | Near zero (vendor release consumed directly) |
| Ops / learning overhead | High (Nix language, `/nix/store`, daemon, GC) | Low (single binary + YAML) |

Nix's genuine advantage, hermetic source-hash-pinned builds, hardens an axis we did not
prioritize — we need version pinning, not rebuild-from-source — at the cost of the per-tool
pinning ergonomics that are the top requirement: pinning one tool to an arbitrary version in
Nix means a second `nixpkgs` input frozen at the right commit; in aqua it is an `@version`
suffix.

## Decision: aqua

aqua matches every requirement directly: exact per-tool pinning is native; per-project
through a committed `.hermetic/hermetic.yaml`; binary-release tools are checksum-verified and,
where the vendor publishes them, cosign/SLSA/attestation-verified, and the Go-built tools fall
back to **GOSUMDB**, the trust root the old `Makefile` already relied on, now pinned and
declarative; Renovate opens per-tool bump PRs and a checksum-refresh workflow keeps
`.hermetic/aqua-checksums.json` in sync. The one tradeoff accepted: Go-only tools are not
aqua-checksum-verified (GOSUMDB instead of a pinned binary checksum). If hermetic rebuild
verification of those tools ever becomes the paramount axis, revisit Nix for that subset.

### aqua as hermetic

The toolset runs aqua as a library behind a binary of its own,
[hermetic](https://github.com/forkcloser/hermetic) (its
[design](https://github.com/forkcloser/hermetic/blob/main/docs/design.md)): the library's
controllers, pinned by `go.mod` and moved by Renovate, behind a command line that exposes
what the toolset calls (`install`, `update`, `update-checksum`, `generate`, `which`,
`policy allow|deny`, `root-dir`, `version`) and nothing else. Three things of ours around it.
**A root of its own**: `HERMETIC_ROOT_DIR`, or the platform's data directory for the name
(`~/Library/Application Support/hermetic`, `${XDG_DATA_HOME:-~/.local/share}/hermetic`,
`%LOCALAPPDATA%\hermetic`), holding the binary in `bin/`, the machine toolset's pins
(`hermetic.yaml`, `registry.yaml`, `policy.yaml`) beside it, and the library's own root in
`store/`; the library's three paths and every knob it has are derived from that root and
pinned, its settings file never read, every `AQUA_*` variable scrubbed, so a shell's own aqua,
if it has one, shares nothing with the toolset. **One link per tool**: after every install
the root's `bin` mirrors the names the library exposed, each a link to `hermetic` itself,
which, invoked under a tool's name, resolves it (the repository's `.hermetic/hermetic.yaml`
found by its own walk upward from the working directory, then the root's pins), installs it
on first use, and runs it with the shell's environment. That `bin` is the one `PATH` entry a
shell or a recipe needs. The walk is from the working directory, so a script that leaves the
checkout to build, in the runner's temporary directory or a scratch one of its own, finds no
pins there: it exports `HERMETIC_CONFIG` as the repository's manifest before it leaves, and
the pins follow it. In CI the `setup-hermetic` action exports it for the job, since a job's
one checkout decides the pins wherever a step runs; aqua's links fell back to whatever the
runner had on `PATH` in that case, which is how a build outside the tree ran unpinned for
months without a sign. **Five variables**, the only `HERMETIC_*` it reads, any other
refused by name: `HERMETIC_ROOT_DIR`, `HERMETIC_CONFIG` (a config outright, like `-c`),
`HERMETIC_NO_GLOBAL_CONFIG=true` (the root's pins left out, which the `tools` recipes use to
run on a project's own pins alone), `HERMETIC_GITHUB_TOKEN` (the one token it hands the
library and the verifiers; the shell's `GITHUB_TOKEN` never reaches them) and
`HERMETIC_LOG_LEVEL`. aqua's own finder names (`aqua.yaml`, `.aqua/aqua.yaml`) are not
looked for: a stock aqua finds no pins in our repositories, and only hermetic resolves them.

<a id="go-source-analyzers-are-gomod-tools"></a>
### Go-built tools are `go.mod` tools

aqua's `go_install` package type is `go install <path>@<version>` with whatever `go` is on
`PATH`, cached under the tool's version alone: compiled once per tool version by whichever
project's pinned `go` ran it first, then shared by every project pinning that version, on
that machine, for good. The pin names the tool; the Go that built it is decided by run order.
Nothing in the manifest describes the binary that runs, the opposite of what a pin is for.
So **no Go-built tool is an aqua package**.

**The line is who compiles it, and the pinned toolchain should, wherever `go get` can.** A
prebuilt Go binary from an upstream release carries that upstream's standard library, built
with whatever Go they used that day; a fix in `net/http` or `crypto/tls` reaches it only
when they rebuild, and the `binaries` security lane found most of the pinned ones behind. A
tool built here by the pinned `go` from a `tool` directive carries the toolchain we chose,
its source fixed by module hash and verified against the Go checksum database. So a pure-Go
tool is a tool directive: the analyzers, whose correctness also depends on the compiler
matching the toolchain; the tools whose upstream ships no binary (`git-validation`,
`godolint`, `dot`); and `golangci-lint`, which embeds Go's type checker and, built with the
toolchain it analyzes, can no longer skew from it. What stays in `.hermetic/hermetic.yaml` is what
nothing here compiles: tools in other languages; limen's own binaries, `limen` and
`limen-lint-go`, one release whose checksums and signature every repository pins (built by
the release workflow with the pinned toolchain, and neither loads Go source); the Go
tools a write job runs, `gh` and `cosign`, and in the release job, which holds `contents`,
`id-token` and `attestations` write, `goreleaser` and the `syft` its `sboms:` section runs:
each is verified on install against its upstream's signed release (cosign over the checksums,
bound to the release workflow, and goreleaser's attestation), where a build here would fetch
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
`golangci-lint` in a `.justfile`, a script or a workflow runs whatever `PATH` holds — on a
laptop a stale aqua shim another project left behind, on a clean machine nothing — and the
`baretools` rule fails it.

Every repository carries the module, not only Go ones: `git-validation` (commit hygiene),
`godolint` (Dockerfiles) and `dot` (profile graphs; `forkcloser/dot`, graphviz compiled to
WASM) run everywhere, and every repository pins `golang/go` in its own aqua manifest to build
them. A Go repository adds the three source analyzers. The doctrine is enforced from both
sides: the `gotools` rule requires `.limen/tools/go.mod` with the directives (`limen fix`
creates the module and adds them), and the `aqua` rule retires the old `go_install` pins
(`limen fix` removes them). The local registry carries no `go_install` entry, and never will
again.

**A tool the recipes run is never older than the one limen ran them with.** The recipes of a
limen release are proven, in limen's own lanes, with the versions its own tools modules
require, and with no older: a recipe that starts passing a flag a tool learned in its last
release is green there and breaks, at the recipe, in every repository a version behind. So
those versions are a floor. The `gotools` rule fails a required tool declared below this
limen's version of it, in `.limen/tools/go.mod` or in an isolated tool's module, naming the
tool and both versions, and `limen fix` raises it with `go get -tool <pkg>@<version>`; on a
Renovate bump of limen the checksum workflow's fix does it on that branch, so a tool moves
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

Adding, pinning, bumping or removing one goes through the same recipes as an aqua package,
never by hand: `just do tools add|set|remove` take the package path as it stands in
`.limen/tools/go.mod`, `just do tools update` the command it builds as (or nothing, to move every
tool, aqua packages included), and the recipes tell a Go package from an aqua slug by the
first path element — a module root is a host and carries a dot, a GitHub owner cannot.
Underneath they run `go -C .limen/tools get -tool <pkg>@<version>` (`@latest`, `@none`) and `go -C
tools mod tidy`, then build the tool into `.build/tools/`, the Go counterpart of the full
`hermetic install` the aqua recipes end with: a bad pin fails in the recipe, not at first use.

## Tools without upstream binaries: the sourcing ladder

aqua consumes prebuilt artifacts; it does not build C (`go_install` and `cargo` are its only
compiling package types, and `go_install` is off the table). When a tool's upstream publishes
no usable release binaries, work down this ladder; each rung is a weaker trust position than
the one above, and the rung is chosen deliberately, not by whatever the registry carries:

1. **Upstream binaries on GitHub releases** → the standard registry, done. Beware
   *lookalikes*: a registry hit is not an endorsement. The registry's only curl is a
   solo-maintained build org whose binaries ship unsigned, under an organization name that
   suggests a project it is not affiliated with — for a tool that bundles its own TLS stack,
   below our bar.
2. **A signed, maintainer-operated channel outside GitHub** → an `http`-type entry in the
   local registry, with the signature verified at every version bump (aqua pins the checksum
   after first fetch; the signature check is what makes the *first* fetch trustworthy).
   Renovate cannot watch arbitrary HTTP indexes well, so these entries bump by hand.
3. **Nothing trustworthy exists** → a first-party `build-<tool>` repository: fork and audit
   the best available build scripts once, run them in our CI, attest the artifacts
   (`actions/attest-build-provenance`; aqua verifies GitHub Artifact Attestations natively),
   publish through the local registry like limen itself. The `build-` prefix marks the "we
   build someone else's project" class; a rebuild of the same upstream version is a fourth
   tag segment ([forks](./forks.md)). Building is the last resort, a standing maintenance
   commitment (toolchain rot, upstream CVE cadence), so a repo on this rung has Renovate
   watching the upstream.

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
  these artifacts, sigstore-verified in CI, which is stronger than the hand-bump ritual an
  `http`-type entry would need: the verification is a workflow step, and Renovate watches
  the curl.se index.
- **Linux / macOS**: no rung-2 channel — curl-for-win *builds* these but does not distribute
  them (its deploy lane is windows-only; verified, not assumed). Hence rung 3:
  `packcloser/curl` runs curl-for-win's own build scripts at an audited commit pin for the
  linux (static musl) and macOS (arm64) legs, the same lineage as the imported windows
  binaries, every archive GitHub-attested.

### Not a rung: the runner's package manager

No CI job installs from the runner's distribution: no `apt-get install`, no `brew install`,
no `choco` or `winget`, nothing of the kind. A toolchain a build needs — a cross compiler, a
library's headers, autotools — is a pinned, verified artifact like any other tool: through
hermetic when a usable package exists, through `pins.yaml` and `limen pins get` when it is
an archive the build fetches itself, through the ladder above when nothing trustworthy is
published. Two reasons, each enough on its own:

- **It is the one unpinned, unverified input.** The runner image's mirror serves whatever
  the distribution carries that day: no digest in the repository, nothing for Renovate to
  move, nothing for the checksum workflow to refresh, nothing a reader of the pins can
  audit. "Pinned means by digest" ([dependencies](./dependencies.md)) has no exception for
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

Checksum pinning is the floor, never the ceiling. A checksum pins *the bytes we saw first*; a
signature binds those bytes to the **publisher's identity**, which is what survives a
compromised release: an attacker who can swap an asset can swap the checksum file next to
it, but cannot sign as the publisher. So, unconditionally: **whenever an upstream publishes
signature material — a cosign signature or Sigstore bundle, SLSA provenance, GitHub artifact
attestations, an Authenticode-signed binary — the consuming side verifies it.** "Present but
unchecked" fails review. Where the verification lives depends on who downloads:

- **aqua-managed tools**: in the *registry entry*; aqua runs cosign / slsa-verifier /
  attestation checks itself when the entry carries the stanza. When adding a tool, check what
  upstream publishes (release assets for `.sig` / `.sigstore.json` / `.intoto.jsonl`; the
  attestations API for the pinned digests). If the standard registry entry lacks a stanza for
  material that exists, contribute it upstream, or carry the entry in the local registry
  until it lands.
- **Our own releases**: sign *and* verify. Releases sign `checksums.txt` keyless from CI (the
  goreleaser cosign lane), and every consumption point verifies the bundle against the
  release workflow's identity at the exact tag: the local registry's `limen` entry carries
  the stanza, so `aqua` enforces it in every repo and on every machine bootstrap.
- **Hand-rolled downloads** (bootstrap scripts and installers that run before aqua exists):
  the script verifies inline — pinned sha256 at minimum, plus whatever the publisher signs
  (`limen-install.ps1` verifies the Git for Windows installer's Authenticode signature and
  pins the signer's identity, on top of the hash).

One blind spot to police deliberately: for standard-registry tools, *whether* a signature
gets verified is the registry entry's decision, and nothing on our side fails when an
upstream **starts** publishing signatures. That gap is closed by sweep: when touching a
tool's pin, look at what its release now publishes; periodically, check the pinned digests
against the attestations API.

## Machine setup: limen-install (one-time, per machine)

Works the same on **macOS** and **Linux**. Machine setup is one bootstrap, the
[`limen-install`](https://github.com/farcloser/limen-install) script:

1. Installs **hermetic** from its release, verified against the release's `checksums.txt`
   (whose sha256 the script pins) and GitHub's build provenance, into its root's `bin`
   (`HERMETIC_ROOT_DIR`, or the platform default above). That directory is the one every
   repo's hermetic `PATH` points at, so `hermetic` — and every tool it links — resolves inside
   recipes by construction. **Never a `brew install aqua`** for the toolset: Homebrew's bin
   directory is not on the hermetic `PATH`, and a shell's own aqua shares nothing with it.
2. Adds that directory to your shell rc, one `PATH` line and nothing else.
3. Writes the **toolset's pins** into the root (`hermetic.yaml`, `registry.yaml`,
   `policy.yaml`): `limen` itself, and on macOS/arm64 the OpenSSH fork and taciturn.
4. Runs `hermetic install -a`, after which **`hermetic` and `limen` are available globally**,
   `limen` as a link in the root's `bin`.

Run it from a clone:

```bash
git clone https://github.com/farcloser/limen-install && ./limen-install/limen-install
```

Never from a Homebrew formula: a `post_install` runs in Homebrew's sandbox and cannot write
the user's home ([homebrew](./homebrew.md)).

The script is idempotent — safe on a fresh machine and as an update; open a new shell
afterward if it says it changed your rc. Checksum enforcement and registry policy stay
configured **per project**: the global config exists only to carry the scaffolder. The
script runs with the system directories first on its `PATH`: on a machine that already has
limen, `cat`, `mkdir` and the rest of coreutils, and `curl`, are aqua proxies, and a proxy
parses the global config before it runs anything, so a bootstrap that rewrites that config
through a proxy truncates the file, fails in the proxy, and leaves every proxy on the machine
failing. The same holds for any script that edits an aqua config on a limen machine.

A second, optional bootstrap in the same repository, `limen-install-agent`, sets the machine
up so a coding agent can commit and push as its own identity
([identity and keys](./identity.md)).

---

## Scaffolding a new project

The project's three pin files live in `.hermetic/`, where hermetic's own walk finds them (a
local registry path inside them is relative to `.hermetic/`, hence `../.limen/…`). The
manifest and the policy carry hermetic's names; the checksums keep aqua's, the library
writing that file beside the config under a fixed name. This repository's own files
([`.hermetic/hermetic.yaml`](../.hermetic/hermetic.yaml), [`.limen/hermetic.yaml`](../.limen/hermetic.yaml),
[`.limen/hermetic-registry.yaml`](../.limen/hermetic-registry.yaml),
[`.hermetic/policy.yaml`](../.hermetic/policy.yaml)) are the canonical reference.

```
repo/
├── .hermetic/
│   ├── hermetic.yaml                      # the manifest: the limen pin, the import, the project's own tools
│   ├── aqua-checksums.json                # GENERATED — commit it
│   └── policy.yaml                        # authorizes the local registry
├── .limen/hermetic.yaml                          # the canonical tool set, imported by the manifest
├── .limen/hermetic-registry.yaml                 # local registry: farcloser/limen and the coreutils names
├── renovate.json                          # automated version bumps
└── .github/workflows/update-aqua-checksum.yaml   # refreshes checksums in Renovate PRs
```

What `.hermetic/hermetic.yaml` must carry; the manifest is **subset-pinned** ([enforcement](#enforcement)):

- The **canonical `checksum:` section, byte for byte**: `enabled: true` and
  `require_checksum: true` mean a missing or mismatched checksum **fails** the install, and
  `supported_envs` is part of it: adding an environment is a change to limen's baseline,
  not a per-repo edit.
- The **canonical `registries:` section**: the standard registry plus the `local` registry.
  One field is the project's: the standard registry's `ref`, which Renovate bumps per repo,
  and which is always an **exact pin** (a `vX.Y.Z` tag or a full commit SHA, never a branch).
- **The `farcloser/limen` pin and, last in the list, the import of the canonical tool set**
  (`- import: ../.limen/hermetic.yaml`). Every other tool limen requires lives in that file, at
  the versions the pinned limen release carries: by default the canonical tools move with
  limen. Above the import, the project's own packages: extras, and **overrides**, a
  canonical tool at a version of the project's choosing, which Renovate then bumps in the
  project. The library takes a package's first declaration, so an entry above the import wins and
  the same entry below it would be silently shadowed: the import closes the list (`limen
  fix` moves it there). A package is never listed twice, and never a **retired** one (the
  Go-built tools, now in `.limen/tools/go.mod`); `limen fix` never edits the project's entries, so a
  lingering retired pin fails the check, which names it, and the owner deletes it by hand.
- **`golang/go` is the project's own, by design, and not in the import.** A standard-library
  vulnerability is fixed by a Go patch release, govulncheck reports it in every repository's
  security lane the day the advisory lands, and the fix must not wait for a limen release. So
  `limen fix` seeds the pin once, from limen's own manifest (the version the running release
  was built and tested with), and Renovate bumps it per repository from then on, in the aqua
  group. The seed is made on `main`, by the owner (`just do tools add golang/go <version>`,
  or `limen fix` there), never on a Renovate branch: Renovate renders `.hermetic/hermetic.yaml` on
  every run, so a line the converge added there was removed, added and removed again, the
  branch force-pushed every minute (packcloser/curl#50, seventeen times); on a Renovate
  branch `limen fix` leaves that file alone and `limen check` names what `main` needs. A
  repository that lags is caught twice: `GOTOOLCHAIN=local` refuses a `go.mod` ahead of the
  pin, and the security lane names the stdlib finding until the bump lands. The `go.mod`
  baseline rule is unchanged: the directive stays the release that was decided, whatever
  the toolchain pinned to build. No other canonical pin meets that test.

Why the import: Renovate rebuilds a branch from scratch whenever the package list of the
file it updates differs from the base branch's. If a limen bump rewrote that list in
`.hermetic/hermetic.yaml`, the checksum workflow's `limen fix` and Renovate would undo each other on
every push. With the canonical tools in the imported file, a limen bump changes one line of
the manifest, the limen pin, and fix never moves its list. When limen retires a tool a
repository still pins, the bump's checksum workflow fails on the retired entry, and deleting
it is the owner's edit on that pull request.

> **Content-pinned files.** `.limen/hermetic.yaml`, `.hermetic/policy.yaml` and
> `.limen/hermetic-registry.yaml` are canonical everywhere: `limen` requires them to match its
> embedded copies byte for byte, and `limen fix` overwrites drift. Renovate leaves them alone
> outside limen; in limen it bumps the canonical tools, which every repository receives with
> its next limen version unless it overrides one. `.hermetic/aqua-checksums.json` is
> **generated, never hand-edited**: `limen fix` regenerates it (`hermetic update-checksum`,
> which follows the import) whenever it changes the manifest or the tool set, or the file is
> missing. The catalog of local-registry packages is shared: to add one, it goes into limen's
> canonical registry, not a single repo's. A Go-built tool never qualifies: it is a
> `.limen/tools/go.mod` directive, the project's own.

Bootstrap, from the repo root:

```bash
hermetic policy allow .hermetic/policy.yaml   # explicit trust gate (one-time per machine)

hermetic update-checksum   # generate .hermetic/aqua-checksums.json for the binary tools

git add .hermetic renovate.json .github/workflows/update-aqua-checksum.yaml .limen/hermetic-registry.yaml
git commit --message "tooling: pin project CLIs through hermetic"
```

---

## Cloning an existing project

```bash
git clone <repo-url>
cd <repo>

# Authorize the project's local registry (one-time per machine):
hermetic policy allow .hermetic/policy.yaml

# Tools now resolve to the project's pinned versions (each downloads lazily on
# first use, verified against the committed checksums at that moment):
just --version
go version
```

Two conditions: hermetic installed (above), and `hermetic policy allow` once per machine,
because the project ships a local registry that is not trusted until authorized. No
environment variable is needed: hermetic's walk finds `.hermetic/policy.yaml` beside the
manifest and admits it only while its record under the root's store matches, the gate the
library keeps for a policy found beside a config (the one policy trusted on sight is the
toolset's own, in the root). What then just works: byte-identical tool versions for every
developer and CI, since `.hermetic/hermetic.yaml` and `.hermetic/aqua-checksums.json` are
committed. The links are nobody's step: a tool's link in the root's `bin` is how the shell
finds it at all, and a fresh root, or a tool a merged pull request added, has none until an
install plants one, so every recipe run plants the missing links first (`main.just`, the
link-only install CI's setup action also runs: no download, no policy, milliseconds, and no
network once the root has fetched the registries; a root that never has needs it once, and
offline plants nothing until the first tool fails loudly). A tool outside the recipes,
`just --version` above from a bare shell, finds
its link once any recipe has run in the checkout, or after a `hermetic install -l` by hand.

---

## Day-to-day changes — the `just do tools` recipes

The everyday operations — add, pin to a version, bump, remove — are recipes in the `tools`
module, so nobody remembers the incantation or forgets the checksum step. `add`, `set`
and `remove` take the **`owner/repo`** as it appears in `.hermetic/hermetic.yaml`; `update` takes the
**command name** (the executable, since it delegates to `hermetic update`, which resolves
commands). Each leaves `.hermetic/hermetic.yaml` **and** `.hermetic/aqua-checksums.json` updated
together, ready to commit. They are project commands: they edit the project's own pins and
never the imported `.limen/hermetic.yaml`. Adding a canonical tool pins it at the project's
version, above the import; removing that pin falls back to limen's version; `update` refuses
a canonical tool the project does not pin, since that one moves with limen.

```bash
just do tools add    junegunn/fzf                    # add a tool at its latest version
just do tools add    casey/just <version>             # or at a given one (here, overriding limen's just)
just do tools set    jqlang/jq <version>              # pin an existing tool to an exact version
just do tools update golangci-lint                   # bump an existing tool (by COMMAND name) to its latest version
just do tools remove junegunn/fzf                    # remove a tool entirely
```

The mutating recipes (`add`, `set`, `update`) end by refreshing the checksum and performing
a **full** `hermetic install`, deliberately not link-only: links verify nothing, so only a
real install proves the new pin downloads and verifies, and a bad pin fails inside the recipe
instead of at first tool use (`remove` ends at the checksum refresh). Commit both files
afterward. Each recipe does work the library's own commands will not, which is why they are
recipes and not aliases:

- **`tools add` and `tools update` hide the import from the library.** It follows an import:
  `update` rewrites the imported file's pins, and `generate -i` skips a tool the import
  already declares and appends anything else below the import, which must stay last. So
  hermetic runs on a copy of the manifest with the import commented out, from outside the
  repository (inside it, a command the copy lacks is still resolved through the real
  manifest) and with `HERMETIC_NO_GLOBAL_CONFIG=true`, so the root's own pins stay out too,
  and `add` places the new entry above the import itself.
- **`tools add` asks the registry that holds the name.** `generate` looks a bare name up in
  the standard registry alone, and wants `local,<name>` for a package of limen's own. Which
  registry holds a package is limen's to know: the recipe reads the name in
  `.limen/hermetic-registry.yaml` first, so the slug is given as it will be pinned, whatever
  carries it, and the entry comes back with its `registry: local` line. A name both
  registries hold resolves to limen's, the one its canonical pins use.
- **`tools set` edits the manifest in place.** `generate -i owner/repo@version` would
  *append* a second entry for an already-present package, not update the existing one.
- **`tools remove` edits the manifest, and only the manifest.** The recipe removes the entry,
  then `update-checksum --prune`s the orphaned checksum, and never uninstalls (hermetic
  exposes no `remove`): that would take the binary out of the root's store, which every
  checkout on the machine shares, as removing a tool in one repository once took it away from
  every other one still pinning that version, mid-run.
- **Every call names the repository's manifest** (`hermetic -c .hermetic/hermetic.yaml …`).
  Without it hermetic walks upward from the working directory for one, and a stray manifest
  there decides what a recipe installs or prunes.

These recipes are the interface for any hand-made change. Renovate owns the routine,
unattended bumps.

## Updating a tool

### Manual

`just do tools update <command>` (latest) or `just do tools set owner/repo <version>`
(exact), as above. Spelled out:

```bash
# 1. Edit .hermetic/hermetic.yaml — bump the version, e.g.
#      jqlang/jq@<old>  ->  @<new>
# 2. Refresh the checksum for the new version:
hermetic update-checksum
# 3. Install and verify:
hermetic install
golangci-lint version
# 4. Commit BOTH files together:
git add .hermetic/hermetic.yaml .hermetic/aqua-checksums.json
git commit --message "tooling: bump golangci-lint"
```

### Automated (Renovate — the intended workflow)

1. Renovate detects the new release and opens a **per-tool** PR bumping the version in
   `.hermetic/hermetic.yaml` (the canonical `.limen/renovate.json` carries the managers that
   read that file: aqua's own preset knows only aqua's file names).
2. The `update-aqua-checksum` workflow does the repo-specific follow-up **in the same PR**:
   it regenerates `.hermetic/aqua-checksums.json`, and, when the bumped tool is `limen` itself,
   runs the newly pinned `limen fix` so the canonical files move with the pin (a repo is
   coherent only when the limen that wrote its files is the limen it pins; either half alone
   leaves the repo red). In a repository that declares files derived from its pins, it
   regenerates those too ([below](#files-derived-from-a-pin-converge)).
3. You review the changelog and merge, or don't. Each tool is bumped independently.

> **Critical:** Renovate can update versions but **cannot** update `.hermetic/aqua-checksums.json`
> on its own. Without the checksum-refresh workflow, a version bump would merge a stale
> checksum and **every install would fail**. The workflow is load-bearing.

### Pinned artifacts beyond aqua: `pins.yaml`

Some of what a build fetches is not a tool aqua knows: a kernel source tarball, a toolchain
release archive, the sources of a C library the build compiles. Those used to be two
variables in a .justfile or a build script — a URL with a version in it and a sha256 next to
it — with a Renovate regex manager per repository watching the version and a comment saying
the sha256 is a hand step; a Renovate bump then arrived green with a stale digest, because
nothing in CI read the pin, and failed at build time.

`pins.yaml`, at the repository root, is the one place such a pin lives; everything else reads
it:

```yaml
pins:
  - name: llvm
    renovate: github-releases llvm/llvm-project
    extract-version: ^llvmorg-(?<version>.*)$
    version: 22.1.8
    url: https://github.com/llvm/llvm-project/releases/download/llvmorg-${version}/LLVM-${version}-Linux-ARM64.tar.xz
    verify: github-attestation llvm/llvm-project llvm/llvm-project/.github/workflows/release-binaries.yml refs/tags/llvmorg-${version}
    digest:
      version: 22.1.8
      source: <64 hex>
      sha256: <64 hex>
  - name: guest-kernel
    renovate: github-releases farcloser/ossein-kernel
    versioning: regex:^(?<major>\d+)\.(?<minor>\d+)\.(?<patch>\d+)-ossein\.(?<build>\d+)$
    version: 7.1.5-ossein.2
    url: https://github.com/farcloser/ossein-kernel/releases/download/${version}/kernel-arm64
    verify: cosign-sha256sums https://github.com/farcloser/ossein-kernel/releases/download/${version}/SHA256SUMS https://github.com/farcloser/ossein-kernel/releases/download/${version}/SHA256SUMS.cosign.bundle ^(142371135\+[^@]+@users\.noreply\.github\.com|apostasie@farcloser\.world)$ https://github.com/login/oauth
    digest:
      version: 7.1.5-ossein.2
      source: <64 hex>
      sha256: <64 hex>
  - name: foxenflac
    renovate: git-refs https://github.com/astoeckel/libfoxenflac
    version: master
    commit: e491d2ec76709975f09d1820367a92a1772ccfb1
    url: https://github.com/astoeckel/libfoxenflac/archive/${commit}.tar.gz
    verify: download
    digest:
      version: master
      commit: e491d2ec76709975f09d1820367a92a1772ccfb1
      source: <64 hex>
      sha256: <64 hex>
```

- **The build reads it back**: `limen pins get llvm url` and `limen pins get llvm sha256`,
  inside the recipe that fetches (not at .justfile load: every top-level `shell()` runs on
  every `just` invocation). The value exists once.
- **Renovate reads it, from the shared preset.** The `renovate:` line names the datasource and
  the depName; `extract-version:` (a regexp pulling the version out of a tag such as
  `llvmorg-22.1.8`) and `versioning:` (a scheme for tags semver misreads, such as a
  `-ossein.N` suffix) may follow it; the `version:` line is what moves. A pin no datasource
  serves (a vendor download page with no feed, Intel's SDE) says `renovate: manual`, the one
  word: the regex, which needs a depName, leaves the entry alone, and the version moves by
  hand, with `limen pins refresh` recomputing the digest as for any bump. An upstream with no
  releases or tags is pinned to a commit through `git-refs`: `version:` is the branch Renovate
  follows and a `commit:` line after it is the commit; Renovate reads `commit:` as the digest
  and proposes the branch's new head as its replacement; the url names `${commit}`. The lines
  come in that order with nothing between them — the preset's regex reads the block as one —
  and the `pins` rule refuses another order. One custom manager in `.limen/renovate.json`
  watches every `pins.yaml`.
- **limen owns the digest.** `digest.version` (and `digest.commit` for a commit pin) records
  what the sha256 was computed for, and `digest.source` what it was computed from: a
  fingerprint of the url and of the verify line, as they resolved. A digest left behind is
  then visible offline, whether a bump left it or an edit of the entry did: moving a pin to
  another url, or to a stronger `verify:`, at the same version leaves a digest that stands
  for the old bytes and a verification that never ran, and judged by its version alone that
  digest read as current. The `pins` rule fails it, naming the pin and the command, as it
  fails a digest that records no source. `limen pins refresh` recomputes
  every stale digest through the method the entry declares and rewrites the digest block in
  place; the checksum workflow runs it on every Renovate branch, in the same step as `limen
  fix`, from the same checksummed release — data the branch can change only in ways the
  release understands, never recipe text in a write job. A new entry leaves `digest:` out:
  `limen pins refresh` writes the block, and until it does the `pins` rule fails the entry
  and `limen pins get <name> sha256` refuses it.
- **A pin can be a workload, not a dependency.** A benchmark's compile input — the kernel tree
  a cross-runtime bench builds inside each container — is a `pins.yaml` entry like any other,
  fetched and verified the same way, but held where it is by a `packageRule` in the
  repository's `renovate.json`: a newer tree re-baselines every number the bench ever
  produced, so the bump is made by hand, on purpose. Before the entry, two scripts carried
  the same URL with no checksum at all
  ([farcloser/ossein#109](https://github.com/farcloser/ossein/pull/109)).
- **A program a test runs is a tool, not a pin of this file.** The reference encoder or
  decoder a suite holds its package to is pinned through hermetic, as a package of the local
  registry when the standard one has none (packcloser/testbin's `ffmpeg` and `flac`). Fetched
  by a project recipe from an entry here, it is on PATH only where that recipe ran: the shared
  race and fuzz lanes run a shared recipe alone, and a test that needs the program fails or
  skips there.

The methods, each a way to obtain a sha256 the entry can stand behind:

| `verify:` | What it does | For |
|---|---|---|
| `download` | hashes the bytes at `url`; TLS is the whole guarantee | a GitHub archive tarball, a source that signs nothing |
| `github-attestation <owner/repo> <signer-workflow> <ref>` | downloads, has `gh attestation verify` accept the file (SLSA provenance), hashes it. The three are required and each is held: the repository the file was built from (`--repo`), the workflow that attested, `owner/repo/.github/workflows/<file>.yaml` with an optional `@ref` (`--signer-workflow`), and the ref that workflow ran on, a template (`--source-ref refs/tags/v${version}`). What an entry leaves open is accepted: any workflow of the repository without the signer, and any release without the ref, an earlier one's file of the same name included. A release a reusable lane made names the lane as its signer (limen's Apple lane: `farcloser/limen/.github/workflows/limen-release-apple.yaml`; its matrix lane: `limen-release-matrix.yaml` beside it), which says neither the repository nor the release, the lane signing from a ref of its own for every repository that calls it: the repository and the ref are what hold the file, and no entry is asked whether its signer is a lane | a project whose release workflow attests its assets: its own (LLVM, its release workflow at the release's tag), or limen's lane (taciturn, the lane as signer) |
| `github-release-asset <owner/repo> [<tag>]` | downloads, has `gh release verify-asset <tag> --repo <owner/repo>` accept it, hashes it; the tag is `${version}` unless templated (`v${version}`) | GitHub's own attestation of an immutable release, which `gh attestation verify` does not see (Kata) |
| `cosign-sha256sums <sums-url> <bundle-url> <identity-regexp> <issuer> [<owner/repo> <ref>]` | fetches the SHA256SUMS and its cosign bundle, has `cosign verify-blob` accept the pair, takes the artifact's line; the artifact is not downloaded. When the issuer is GitHub Actions' (`https://token.actions.githubusercontent.com`), the repository and the ref the workflow ran on, a template (`refs/tags/v${version}`), are required of the entry and of the certificate (`--certificate-github-workflow-repository`, `--certificate-github-workflow-ref`): the certificate carries both, cosign checks them only when asked, and an identity that is a reusable lane names neither, so the regexp alone would accept any repository's release through the lane, and an earlier release's sums, validly signed. No other issuer's certificate carries them, and an entry with another issuer gives neither | a release that ships a cosign-signed sums file (ossein-kernel, signed by a person; a bundle a release lane signed, by repository and ref) |
| `pgp-sha256sums <sums-url> <key-url> <fingerprint>` | fetches the clearsigned sums and the signer's public key block, verifies the signature in-process (limen's own OpenPGP reader: v4 keys and signatures, RSA or Ed25519, SHA-2), requires the signing key to be the one the fingerprint pins, takes the artifact's line from the signed text; the artifact is not downloaded | a source that clearsigns its checksums (kernel.org's `sha256sums.asc`) |
| `pgp-detached <sig-url> <key-url> <fingerprint>` | downloads the artifact, the detached signature beside it (an armored `.asc` or a binary `.sig`) and the signer's public key block, verifies the signature in-process over the downloaded bytes (the same reader; the signature is one of a binary document), requires the signing key to be the one the fingerprint pins, hashes the bytes it verified | an upstream that signs the tarball itself (xz, OpenSSH, expat) |
| `cms <sig-url> <signer-subject-regexp> <root-url> <root-sha256-fingerprint>` | downloads the artifact and the detached CMS signature beside it, verifies the signature in-process over the downloaded bytes against a code-signing certificate that matches the subject and chains to the pinned root, hashes them (below) | a vendor download signed with a public-CA code-signing certificate (Intel's SDE) |

The `cms` method reads RFC 5652 SignedData, the PKCS#7 file a vendor publishes beside a
download, with limen's own reader: signed attributes (content-type data, the message digest of
the content, the signature over them) or a signature over the content alone, RSA or ECDSA with
SHA-2, the signer by issuer and serial or by subject key identifier, and the leaf's
code-signing purpose stated, not assumed. The root is fetched from the CA's own URL (PEM, DER
or a certs-only `.p7c`, the form the intermediate's CA Issuers field names) and pinned by its
SHA-256 fingerprint: the URL is transport, the fingerprint the trust, and the system's store
is never consulted, since it differs by platform. The subject regexp matches the RFC 2253 form
(`CN=…,O=…,C=…`); the arguments split on whitespace, so a space in a name is written `\s`. The
chain is held at the time of the check, no timestamp countersignature read, so a refresh after
the signer's certificate expires refuses, and an older artifact's digest is then written by
hand.

`${version}` and `${major}` (the version up to its first dot, the way kernel.org names a
series directory) expand in `url` and in the method's arguments. Under a `regex:` versioning
so do its named groups, so a project that tags `R_<x>_<y>_<z>` and names its release asset
`expat-<x>.<y>.<z>.tar.gz` pins the asset itself, the publisher's file, rather than GitHub's
generated tag archive:

```yaml
    versioning: regex:^R_(?<major>\d+)_(?<minor>\d+)_(?<patch>\d+)$
    version: R_<x>_<y>_<z>
    url: https://github.com/libexpat/libexpat/releases/download/${version}/expat-${major}.${minor}.${patch}.tar.gz
```

A reference that is none of these — a typo, a group the version does not match — is refused
when the file is read, never sent to a host. The arguments are split on whitespace, so an
identity regexp carries none and a fingerprint is forty hex digits unbroken. The tool a
method shells out to, `gh` or `cosign`, must be pinned in `.hermetic/hermetic.yaml`, and the `pins`
rule says so when it is not: unpinned, the name falls through to whatever binary the
machine has. The PGP methods shell out to nothing: the fingerprint is the whole trust
decision, the key URL only fetches the block that must hash to it, and limen reads exactly
what a clearsigned checksum file or a detached signature takes and refuses the rest by name
(another key version, a weak digest, an algorithm it does not carry). The fingerprint is
that of the key that made the signature, which is a signing subkey's when the upstream signs
with one, not the primary's a key page leads with: `gpg --verify` names it as "using … key".
Downloads retry transient failures the way
every `curl` in the rig does; a verifier's refusal ends the run with the file as it was.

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
  output does not depend on the host that runs it (the checksum workflow runs it on Linux);
  and it fetches through the pinned tools alone (`limen pins get` for an archive, as the
  build does).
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

On a Renovate branch the checksum workflow brings them along. After its own commit, a job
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
diff like any other change, and the defence against that SDK is its pin's `verify:` method.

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
changed what a project's own file must say (the shape of a `verify:` line, for one): the
bumped limen refuses the file on Renovate's push, the run commits nothing, and no file
satisfies both releases. It travels on a branch of the project's own, cut from `main`, as one
change: the pins Renovate's commit moved (the tool's, and each workflow caller's `uses:`
line), the fixed file, and what the workflow would have written, made by hand in its order:
`just fix`, `limen pins refresh` where the repository has a `pins.yaml`, `just converge`
where it declares one. It is reviewed as any change, and Renovate closes its own pull
request once `main` carries the version.

<a id="two-runs-per-renovate-bump"></a>
**Two runs per bump, the first one red — by design.** Renovate's push is a bare commit: the
pin has moved, the checksum has not. CI fires on it and `lint aqua` fails, truthfully, and
every tool that needs the new pin refuses to install. Minutes later the checksum workflow's
fix-up commit lands and its run is the green one. A red run on a Renovate commit that touches
`.hermetic/hermetic.yaml`, followed by a green run on the bot's fix-up, is the expected shape of such
a pull request, and the red says what it is (with derived files, one more: green comes with
the commit that converges them). A Go module bump in a repository with a test module has the
same shape: red on `lint go mod` at Renovate's commit, green at the commit that tidies the
test module. The fix-up's own runs start once the workflow's last job
has approved them, a second runner after the push. It is not made to look otherwise: a job that
skipped the run as "neutral" would add a checkout to every run of every repository and a run
that ends without linting, worse than a true red; and hosted Renovate cannot refresh the
checksum inside its own commit (post-upgrade tasks are self-hosted only). **Cancelled runs**
are the other half of the noise: both workflows cancel an in-progress run on the same ref
when a newer push arrives, so a Renovate rebase or a burst of merges shows a cancelled run
before the one that counts. Merges are gated on a full run of the final tree, the only run
that matters.

**A workflow that pushes to the branch that fires it commits only what it owns.** Its own
push fires it again, so it needs a fixed point: a run on its own commit must find nothing to
commit. The checksum workflow has one, since it commits the whole dirty tree, which is clean
on the next run; that whole-tree guard is safe only while it is the one writer on
`renovate/**`, and the day a second one shares the branch, each guards on its own file. A
workflow that owns one file and guards on the whole tree has no fixed point when a sibling
step dirties anything else: limen-install's installer-checksum workflow ran the setup action and
the link step, which rewrote the checksums file on a registry bump, saw a dirty
tree, committed its own file unchanged, and the empty commit's push fired it again every
thirty seconds (https://github.com/farcloser/limen-install/pull/66). The guard is `git diff
--quiet -- <the file>`, never `git status --porcelain`.

### The pull request's checks after the push — no credential

A push made with the run's own `GITHUB_TOKEN` starts no workflow run by itself: GitHub's
rule against recursive workflows. For a pull request's head it does create the
`pull_request` runs, awaiting approval, and a token with `actions: write` may give that
approval. The checksum workflow's last step does: it lists the runs awaiting approval on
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

`limen check [path]` verifies the aqua rule alongside the
[mandatory files](./mandatory-files.md). It fails a repository that has no `.hermetic/hermetic.yaml`;
whose `checksum:` section differs from the canonical; whose `registries:` section differs
(beyond the project-owned standard `ref`, itself an exact pin); that lacks any canonical
package (by name); that lists a package twice; or that is missing the committed
`.hermetic/aqua-checksums.json`. A manifest `limen` cannot confidently parse (flow-style sections
and the like) also fails: what cannot be verified does not pass.

`limen fix` remediates all of that: a missing manifest is seeded from limen's own (and only
then may the matching canonical `.hermetic/aqua-checksums.json` be seeded with it, so a fresh
`bootstrap` is compliant offline); an existing manifest is **merged** — the canonical
sections reset (keeping a valid project `ref`), missing canonical packages appended by name
without duplicating one the project already pins, the project's own packages and versions
untouched. The one version `fix` does move is an existing `farcloser/limen` pin: a
**released** limen sets it to its own version, because that version is baseline-owned — the
enforcer that wrote the repo's canonical files must be the enforcer the repo pins (a dev
build has no version to stamp and moves nothing). Whenever the manifest changed or the
checksums file is missing, `fix` regenerates the checksums with the real tool (`hermetic policy
allow .hermetic/policy.yaml`, then `hermetic update-checksum --prune`); if hermetic is
unavailable it says so and leaves the commands. Duplicate package entries are reported, not
resolved: only a human knows which version was meant. The
canonical tool set and registry carry hermetic's names too, `.limen/hermetic.yaml` and
`.limen/hermetic-registry.yaml`.

Beyond that baseline, *which* extra tools and versions a project pins is engineering
judgment: the tool enforces the invariants, the book carries the reasoning. The same command
runs in pre-commit, in CI and in an agent's workflow. See [`../cmd/limen/`](../cmd/limen).
