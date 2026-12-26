# Releasing

A release is a signed tag the human makes, and everything that follows from it. The recipe is
the interface (`just do release`); this chapter is its rules and its lanes.

- **The recipe is shared; artifacts are opt-in.** `.limen/just/release.just` is imported
  *flat* into the `do` namespace (hence `just do release vX.Y.Z`; a module invocation could
  not take the tag argument). Every repository can be released: `just do release vX.Y.Z`
  verifies a clean tree, creates the *signed* tag and pushes it. For a repository without a
  `.release-go.yaml` — a Go module, a tap, a configuration — that signed tag **is** the
  release: Go's module proxy, Renovate and `go get` all read it. **Every tag has a release
  page**, so the recipe then creates it (`gh release create --verify-tag --generate-notes`,
  through the pinned `gh` and the human's own auth), with the notes below; a retry finds the
  page and leaves it. The recipe owns that page: a project's own release workflow uploads
  its artifacts into it (`gh release upload`) and creates it only when none exists — a tag
  pushed by hand — since two creators on one tag leave the second failing with the assets
  unattached. The tag is `vX.Y.Z`, `vX.Y.Z-prerelease`, or a repackaging's rebuild of the
  same upstream version, `vX.Y.Z.N`, with no `-suffix` ([forks](./forks.md)). A `.release-go.yaml`
  (project-owned, like the root `.justfile`) opts the repository into artifacts; the lane
  below and the dry run share every guard. It is goreleaser's configuration under the lane's
  name, like `.lint-go.yaml` (the recipes pass it with `--config`), and its first line is `#
  yaml-language-server: $schema=https://goreleaser.com/static/schema.json`, how an editor
  finds the schema away from goreleaser's default name; `limen check` requires it and `limen
  fix` adds it. The **CI lane** (public repos, the default): `just do release vX.Y.Z`
  creates the signed tag — a human signs the intent — and pushes it; the tag push triggers
  the release workflow, which runs `just do release --ci`: goreleaser plus **keyless**
  cosign, the artifacts signed by the workflow's short-lived Fulcio identity (no key exists
  anywhere) and logged in Rekor, then GitHub's build provenance attestation over every
  archive, every SBOM and `checksums.txt`, which `gh attestation verify <asset> --repo
  <owner>/<repo> --signer-workflow <owner>/<repo>/.github/workflows/release.yaml@refs/tags/<tag>`
  checks wherever `gh` is, no cosign needed: what a bootstrap verifies a binary with before
  any tool exists (a public repository; GitHub stores attestations for a
  private one on Enterprise Cloud only, and the lane skips the step there). `just do release
  --local --dry-run` builds an unsigned snapshot into `.build/release/`, SBOMs included, so
  the whole lane is proved on a laptop short of the signature. There is no key-based lane:
  one existed, and no repository ever used it or committed the public key a verifier would
  need, so a release is signed keyless in CI or not at all. The workflow contains no release
  logic of its own. `--ci` publishes, and refuses every event but the push of a tag: a run
  someone starts by hand is a dry run whatever ref it is started on, a tag included, and a
  workflow that forgot to say so is stopped by the recipe.
- **The signing and provenance policy.** Written once, for the fleet; the canonical lane
  carries it, and a repository's own release lane (a fork's, an app's) conforms to it.
  - **Every release artifact is covered by two independent verifications**: the cosign
    Sigstore bundle over `checksums.txt`, keyless, the workflow's identity, Rekor-logged;
    and GitHub's build provenance attestation over every archive, every SBOM and
    `checksums.txt`. A consumer verifies either: `cosign verify-blob` against the workflow
    identity, or `gh attestation verify <asset> --repo <owner>/<repo> --signer-workflow
    <workflow>`. The signer is always named: `--repo` alone admits any workflow of the
    repository, at any ref, where the release is one workflow at one tag. It is
    `<owner>/<repo>/.github/workflows/release.yaml@refs/tags/<tag>` for the default lane, and
    `farcloser/limen/.github/workflows/limen-release-apple.yaml` or
    `farcloser/limen/.github/workflows/limen-release-matrix.yaml` for a release through the
    Apple lane or the matrix lane, whose attestation a reusable workflow in limen signs where
    gh expects a signer in the repository itself; hermetic verifies the checksums
    against the bundle on every install. Nothing fetched goes unattested.
  - **A verification names the release, not the repository's releases.** Whatever is left
    open is accepted: a check that admits any tag takes an earlier release's files, validly
    signed, in place of the one asked for. For the default lane the cosign identity is exact,
    `--certificate-identity https://github.com/<owner>/<repo>/.github/workflows/release.yaml@refs/tags/<tag>`,
    never a pattern over the tags, and the attestation's signer carries the same ref. A lane
    in limen signs for every repository that releases through it, from one ref of its own:
    its identity names neither the repository nor the tag, so cosign is given the lane as
    `--certificate-identity-regexp` together with `--certificate-github-workflow-repository
    <owner>/<repo>` and `--certificate-github-workflow-ref refs/tags/<tag>`, and gh is given
    `--source-ref refs/tags/<tag>` beside the repository and the signer. The commands are
    written out above `signs:` in [.release-go.yaml](../.release-go.yaml). An entry of a
    hermetic manifest is held to the same, whatever signed: its evidence names the
    repository, the ref and the signing workflow, and hermetic holds every platform's file
    to it when it writes the lock, or writes none ([tooling.md](tooling.md)).
    The signature is goreleaser's `signs:` section, limen's inside `.release-go.yaml`: it
    runs `just do release-sign`, which retries the cosign call a dropped connection to
    Fulcio fails, since cosign does not; `limen check` fails any other section, `limen fix`
    writes it.
  - **Every release carries an SBOM per archive**, SPDX JSON by syft from the toolset
    (goreleaser's `sboms:`), listed in `checksums.txt` and attested like the archives. It
    names the modules the binaries were built from, read off Go's embedded build
    information, so a vulnerability in a dependency is matched to the releases that carry it
    without rebuilding them. The section is limen's inside `.release-go.yaml`: `limen check`
    fails a configuration that makes archives without the canonical one, `limen fix` writes
    it; a configuration saying `archives: []` has nothing to catalog and needs none.
  - **No long-lived signing key exists.** No cosign key pair, no key-based lane, no
    `cosign.pub`: a key is a thing to leak and rotate, and the keyless identity is the
    workflow at the tag, which is what a consumer wants to know.
  - **Apple: sign what something evaluates, notarize what a human installs.** A signature
    is worth its long-lived certificate only where a check reads it: Gatekeeper, or a peer
    that pins a code requirement on the binary it talks to. A bundle a human installs
    through the Finder or a System Settings pane (a screen saver, an app) is signed with the
    team's Developer ID Application identity, hardened runtime on, notarized and stapled:
    Gatekeeper evaluates it, and without notarization a current macOS refuses it outright,
    or an installer strips the quarantine attribute, which is a workaround and not a
    release. A bundle launched by path and never through Launch Services (Taciturn.app, run
    by its LaunchAgent) is signed with the same identity and not notarized: Gatekeeper is
    not in its path. A command-line binary a peer evaluates is signed the same way and not
    notarized: Taciturn's agent admits the bot key's clients by a code requirement anchored
    on the team's Developer ID and the binary's identifier (path globs until
    https://github.com/forkcloser/taciturn/issues/38), so packcloser/openssh's `ssh` and
    `ssh-keygen` carry that identity (https://github.com/packcloser/openssh/issues/61), and
    an ad hoc signature would give the requirement nothing to anchor on. Hardened runtime
    goes on with the identity, since it is what keeps another process from injecting code
    into the binary or attaching to it, the attack the requirement is there to stop. Its
    library validation also refuses a library signed by another team, so a binary that loads
    a library its user names (a PKCS#11 provider, a security-key middleware: a YubiKey is
    what packcloser/openssh is for) carries one exception, named in its entitlements,
    `com.apple.security.cs.disable-library-validation`, and keeps the rest of the hardened
    runtime; the cost is that a library planted by the same user runs inside a process the
    requirement admits. A release that carries a peer-evaluated binary signs every binary in
    it with the identity, one signing loop in the one job that holds the credential
    (packcloser/openssh's `scp` and `ssh-add` with its `ssh`). A command-line binary in a
    release with none is neither signed nor notarized: hermetic's download carries no
    quarantine attribute, so Gatekeeper never consults a notarization for it, nothing reads
    its identity, and a long-lived Apple certificate does not belong in lanes that are
    keyless otherwise. One exception by necessity: a binary that needs an Apple entitlement
    to run at all (ossein and Virtualization.framework) is signed ad hoc with that
    entitlement at build, which grants the entitlement and claims no identity.
  - **A signing credential is an environment secret, held by one job that publishes
    nothing.** The Developer ID `.p12` and its password, the App Store Connect API key, a
    provisioning profile: each is a secret of a `release` environment, never of the
    repository or the organisation, which every account with write access reads (the
    [`secrets` rule](./mandatory-files.md#the-secrets-rule--a-secret-stays-behind-an-environment)
    says why). The environment admits release tags only (`v*`) and
    names the human as its required reviewer, so no run holds the credential without the
    human's click on that run; administrators may not bypass the review, GitHub's default for a
    new environment, so an admin account is no shortcut past it either. The job that holds it (`environment: release`) runs the
    pinned toolchain and the platform's own tools with a read-only token, imports the
    certificate into a keychain it creates, signs, and notarizes and staples what
    Gatekeeper evaluates, then removes the keychain and the key; no action from outside the
    repository runs while the credential exists (checkout before the import, the artifact
    upload after the removal, and the removal is the job's own step, `if: always()`, since
    a composite action cannot clean up after itself). It hands the signed artifacts to a
    second job as a run artifact. That second job holds no Apple
    secret: it verifies what arrived (the signature's chain to Developer ID, the stapled
    ticket, `stapler validate`) and runs goreleaser, cosign and the attestation. The
    installer asserts the same chain and ticket again on the user's machine. Nothing about
    the credential lives in the tree. `limen github check` holds GitHub to it: no such secret
    at the repository or the organisation (`actions-secrets`), and a `release` environment of
    that shape holding what the job reads (`environments`), which `fix` creates or reconciles
    with the owners as reviewers; the values are set by hand (`gh secret set NAME --env
    release`). The tree's `secrets` rule holds the job to `environment: release`
    ([github](./github.md), [mandatory files](./mandatory-files.md)).
  - **What is deliberately not done**: no notarization of command-line binaries, no SBOM for
    a repository without artifacts (its release is the signed tag), no signature of the
    source archive GitHub generates (it is not a release asset of ours).
- **The Apple release lane.** A project that ships what macOS or a peer evaluates releases
  through `limen-release-apple.yaml`, a reusable workflow in limen, called at a commit like the
  other lanes.
  - **Declaring it.** The project points its `release.yaml` at the lane, a `uses:` reference of the
    form `farcloser/limen/.github/workflows/limen-release-apple.yaml@<commit>` that Renovate moves,
    and runs `limen fix`: the file is a thin caller from then on, reset around its reference like
    the three every repository carries ([mandatory files](./mandatory-files.md)). It passes the
    lane's six secrets by name, never with `secrets: inherit`: GitHub honours `inherit` only
    for a reusable workflow in the caller's own organization or enterprise, so a project
    outside limen's organization would reach the lane with none. A name the caller's scope
    lacks still reaches the sign job, which resolves it in the `release` environment.
  - **The `sign` job**, on macOS in the `release` environment with a read-only token: it imports
    the Developer ID identity into a job-scoped keychain, reads the team id off the
    certificate, writes the provisioning profile and the notarization key when the environment
    holds them (the job requires the identity; the other two are read as set or absent, never
    half set, since the policy signs every bundle and notarizes only what Launch Services
    evaluates; none is a `required` secret of the call, since GitHub checks those in the
    caller's scope, where an environment secret does not exist yet), exports the lane's names
    (`APPLE_SIGN_IDENTITY`, `APPLE_SIGN_TEAM`, `APPLE_SIGNING_KEYCHAIN`,
    `APPLE_PROVISIONING_PROFILE_PATH`, `APPLE_NOTARY_KEY`, `APPLE_NOTARY_KEY_ID`,
    `APPLE_NOTARY_ISSUER_ID`), runs the project's `just package <version>`, removes every
    credential whatever the outcome, and hands `.build/assets/` to `publish` as a run
    artifact.
  - **The `publish` job** holds no Apple secret: it runs `just do release --ci` on macOS, where
    `verify-assets` has `codesign` and `stapler`, and attests `.build/assets/*` and `checksums.txt`.
    The attestation's signer is the lane, a workflow in limen, not the project's own: a
    consumer names it, `gh attestation verify <asset> --repo <owner>/<repo> --source-ref
    refs/tags/<tag> --signer-workflow farcloser/limen/.github/workflows/limen-release-apple.yaml`,
    since gh expects the signer in the repository it verifies otherwise and refuses the
    asset, and holds it to its tag by the source ref, the signer's ref being the lane's. The
    cosign bundle is the lane's too: its identity is given as a pattern with the repository
    and the tag beside it (the policy, above). The default lane's seeded
    `release.yaml` attests from the repository itself, and is the signer named there, at the
    tag (the signing and provenance policy, above).
  - **What the project owes**: `package <version>`, which builds, signs with the exported identity,
    notarizes where the policy says and writes every release asset under `.build/assets/`; and
    `verify-assets <version>`, goreleaser's before hook, asserting what `.build/assets/` holds. Both
    are composed from `just do apple-verify-signed`, `apple-verify-notarized`, `apple-notarize` and
    `apple-package` ([recipes](./recipes.md)).
  - **Its `.release-go.yaml`** builds nothing: `builds: [{id: none, skip: true}]`, `archives: []`,
    `before.hooks: [just verify-assets {{ .Version }}]`, `.build/assets/*` under
    `checksum.extra_files` and `release.extra_files`, and `snapshot.version_template` set to the
    project's development version, so that a local dry run looks for the zip `package` made
    (goreleaser's default, `-SNAPSHOT-<sha>`, breaks it).
  - **The environment** is `limen github fix`'s to build; its secrets are set by hand (`gh secret
    set APPLE_DEVELOPER_ID_P12 --env release`, and so on).
- **The matrix release lane.** A project whose release is built on several runners (a static
  build in a container on each architecture, a native build on macOS, a cross-build run on
  every platform it targets) releases through `limen-release-matrix.yaml`, a reusable workflow
  in limen, called at a commit like the other lanes. The default lane builds on one machine
  and so does the Apple lane; a project that needed more used to write its own workflow, and
  with it its own answer to what may publish.
  - **Declaring it.** As for the Apple lane: the project points its `release.yaml` at
    `farcloser/limen/.github/workflows/limen-release-matrix.yaml@<commit>` and runs `limen
    fix`, and the file is a thin caller from then on. It passes no secret, and it is the one
    canonical workflow a human starts by hand: that run is the lane's dry run, below.
  - **The plan.** The `plan` job asks the project which legs, through `just do release-legs`,
    which runs the project's `release-plan` and holds what it prints to one shape, one JSON
    document and nothing beside it:
    `{"build": [{"leg": "<name>", "runner": "<image>"}, …], "smoke": […]}`. A leg is a name
    and a runner, and nothing else. The name is the project's own, a platform, a group of
    tools, a product: the lane hands it back to the project's recipes and names the leg's
    assets with it between jobs, so it is at most 64 of `a-z`, `0-9`, `.`, `_` and `-`. The
    runner is one image at a version, as every canonical workflow names its own; one that
    says `-latest`, at its end or inside it (`macos-latest-xlarge`), is refused, since it
    moves under a release. On a release the recipe is given
    the version, and is where a project refuses a tag that does not name what it pins,
    before anything is built.
  - **The build legs**, one job a leg on the leg's runner, with a read-only token. The lane
    restores no cache, and each leg starts on the guard for it: the checkout is its committed
    files and nothing else, ignored ones included, and `.build/` is empty, or the leg fails
    before it builds. What is published is built from the commit and the pinned sources by
    that run alone. Then `just release-build <leg> [<version>]` writes the leg's assets flat
    under `.build/assets/`. A failed leg stops the others: every leg or no release.
  - **The smoke legs**, the project's own list, which need not mirror the build's: a
    cross-build made on two runners is run on five. Each gathers every build leg's assets
    under `.build/assets/` and runs `just release-smoke <leg> [<version>]` on its runner,
    since a binary that cross-compiled is not yet a binary that works. Each gives its verdict
    whatever the others say, and one failure holds the release. The list may be empty, for a
    project whose build legs are native and test what they build.
  - **The gathering** is `just do release-gather`, in every job that reads the assets. Each
    leg hands its assets over under a directory of its own name, so they arrive one
    directory a leg whether the release has one leg or ten, and a name two legs wrote is
    refused: merged on arrival, one would replace the other unseen. Two names that differ by
    case alone are refused with it, being one file on the volume of a macOS or a Windows
    leg. So is anything but a regular file, and a hidden one, which is no asset and is
    named and not left behind.
  - **The `publish` job** is the Apple lane's without the macOS runner: the assets gathered,
    `just do release --ci`, then the attestation over `.build/assets/*` and `checksums.txt`.
    The signer is the lane, and a consumer names it as for the Apple lane: `gh attestation
    verify <asset> --repo <owner>/<repo> --source-ref refs/tags/<tag> --signer-workflow
    farcloser/limen/.github/workflows/limen-release-matrix.yaml`, and cosign with the lane as
    the identity pattern, the repository and the tag beside it (the policy, above).
  - **The dry run.** A run started by hand (`gh workflow run release.yaml --ref <ref>`)
    builds every leg under the project's development version, runs every smoke leg, and ends
    in `rehearse`: the gathering and `just do release --local --dry-run`, goreleaser's
    snapshot, so the project's `verify-assets` and `checksums.txt` are made as `publish` makes
    them, with nothing signed and nothing published. It cannot publish, three times over.
    `publish` is not in that run: the lane reads its caller's event, and a run started by
    hand is no push, on a tag or anywhere else. `rehearse` holds a read-only token and asks
    for no signing identity. And `--ci` refuses the event itself. The hand-written lanes this
    one replaces asked only whether the ref was a tag, so a manual run started on a tag would
    have published, attestations included.
  - **What the project owes**: `release-plan`, `release-build` and `release-smoke`, above;
    `verify-assets <version>`, goreleaser's before hook, which asserts that `.build/assets/`
    holds the whole release, the one place a missing archive is caught; and a
    `.release-go.yaml` of the Apple lane's shape, which builds nothing and lists
    `.build/assets/*` as its extra files, its `snapshot.version_template` the version the
    recipes build under when given none. The SBOM per archive is `release-build`'s, written
    beside the archive, and `checksums.txt` and the attestation cover it as an asset. A
    section of its own in the release notes (the corresponding source of what a repackaging
    ships) is the project's configuration too: a before hook writes it under `.build/`, and
    `release.footer` reads it, `'{{ mustReadFile ".build/release-footer.md" }}'`, so it is
    published with the notes and not edited in afterwards. `mustReadFile` and not `readFile`:
    goreleaser renders the notes only when it publishes, which no dry run reaches, and
    `readFile` gives an empty string for a file it cannot read, so a path that drifts from
    the hook's would publish the release without its section and with no error.
    `mustReadFile` fails there instead, before the release is created.
  - **Moving onto it** changes the signer, as a rename does
    ([moving a repository in](./organizations.md#moving-a-repository-in)): a registry entry
    or a pin that names the project's own `release.yaml` as the signer workflow, and a cosign
    identity built from it, move to the lane's with the first release cut through it, not
    before and not after.
- **`netgo` and `osusergo` go to the Linux targets alone.** With cgo off the two tags change
  nothing on Linux, and that is the one system where a release carries them: there they keep
  a build that turns cgo on clear of glibc's resolver and user lookups. On macOS and Windows
  a Go program built without cgo still asks the system's resolver, and on macOS its user
  database, and the tags are what take that away: a name only the system resolves, a VPN's
  or a split configuration's, is not found, and on macOS a user lookup reads `/etc/passwd`
  alone, which holds no person's account. The other Unix systems build as Linux does and
  gain nothing from them. A build's own `tags` reach every target it has, so a build that
  targets more than Linux names them in its `overrides`, one entry per Linux target (`goos:
  linux` with its `goarch`), as limen's own `.release-go.yaml` does. An override's `tags`
  replace the build's on that target: a build with tags of its own repeats them in each of
  those entries. `limen check` fails a release configuration that names either tag anywhere
  but in an override for Linux or in a build whose targets are all Linux, and quotes the
  line; `limen fix` reports the same as an advisory, the builds being the project's to
  write. The check reads no list of tags, goreleaser taking them in more spellings than it
  could follow (a list, a string, a `-tags` among the `flags`, a `GOFLAGS` of the
  environment): a line that names one is the finding unless the build or the override around
  it is read, in full, as Linux's. That takes the plain block form: a build or an override
  that is a list item of unquoted keys, its systems a list of plain words. A build in another
  form is not read as Linux's, and a file with a line that reads as an anchor, an alias or a
  merge key has nothing read as Linux's at all, since what one build holds is then another's
  to take on a line that names no tag: the finding quotes that line, and stands until it is
  written another way. Text reads as one too, where the check does not tell it from a value:
  a `&word` in a description, a `*word` in a block of text. The check reads
  lines, not YAML, and holds for a configuration written to be read. What it does not
  follow, and passes: a tag the file does not spell out (behind a template, an escape in a
  quoted string or a file it includes), a quoted string that runs over several lines, and a
  ` #` inside a string, which it takes for a comment's. The `just` builder follows the same
  rule ([recipes](./recipes.md)).
- **A command under `cmd/` either ships or says it does not.** `cmd/` is where a Go
  repository keeps its main packages, released or not, as Go projects do. The release
  configuration, `.release-go.yaml`, says which of them ship: `limen check` fails a main under
  `cmd/` that is neither one of its `builds` nor named in the project's list of unshipped
  commands, `commands.unshipped` in the root `.lint-go.yaml`
  ([linting Go](./linting-go.md#one-lint-baseline-per-project-carve-outs-lint-goyaml)), naming
  the commands, and `limen fix` reports the same as an advisory, since both files are the
  project's to write (limen's own `.release-go.yaml` is the model). The list is explicit, one
  command per entry, so an unlisted main stays red, and an entry that names no such command
  (one that ships, a directory, a pattern) fails too: a product whose release carries no
  binaries is consumed by building it from source, which decides where it can live in the tool
  layout ([tooling](./tooling.md#go-built-tools-are-gomod-tools)): `godolint` and `dot` were
  tool directives partly because their releases carried no binaries. A helper the recipes build
  and run from the tree, a DNS reconciler, a kernel builder, is an unshipped command and stays
  under `cmd/`, declared; it does not move to `internal/cmd/`, an import fence that says
  nothing of a main, nor to `hack/`, the home of the scripts around a build. A runnable program
  that shows the library in use lives under `examples/<name>/`, Go's usual home for one:
  outside `cmd/`, so the rule does not read it, and unlike `_examples/`, still built, vetted
  and linted by `./...`.
- **A release carries a real change.** A repository releases when it has something new for its
  consumers: a change in its own code, or in an upstream it ships. A change to the tooling it
  is built and checked with (a limen pin, a linter, a CI action) is not one, and neither is
  documentation; it goes out with the next real change.
- **A release waits for an empty queue.** No tag while the repository has an open pull request,
  a bot's included: what is open is either part of the release, in which case the tag is
  early, or not, in which case it lands minutes after the tag and the next release is a bump
  away. The recipe refuses while `gh pr list` is not empty; closing or merging what is open is
  the human's, and the queue it leaves is the release. A pull request the human parks, one
  the release must not carry, is not closed only to tag: its number goes in `PARKED_PRS`
  (space-separated), the recipe prints it as skipped, and every other open one still blocks.
- **A release's notes are its pull requests' titles.** No one writes them, and no file in the
  tree holds them: a hand-kept `CHANGELOG.md` puts every open pull request on the same lines,
  so each merge forces a rebase on the others. The `changelog:` section of `.release-go.yaml`
  is limen's inside a file otherwise the project's, `use: github-native`, so goreleaser asks
  GitHub for the notes; without goreleaser, the recipe asks for the same. They hold every pull
  request merged since the release before, and the recipe names it (`GORELEASER_PREVIOUS_TAG`
  to goreleaser, `--notes-start-tag` to `gh`): the highest version, among the tags the new one
  descends from, whose release is published. A final release counts final ones alone, so its
  notes span its release candidates instead of starting at the last of them; a prerelease
  starts at the last release of any kind; a tag whose release never came out, or is still a
  draft, is no start, and neither is a release on another line (a maintenance branch the tag
  does not descend from). When no release qualifies, a repository's first, or a first final
  one that follows prereleases alone, the start is left to goreleaser (the nearest tag) and
  to GitHub. The recipe refuses to release when `gh` cannot list the releases, sooner than
  publish notes that start at a guess. `.github/release.yml`, content-pinned everywhere, keeps the
  notes to what changed for a consumer: **Breaking changes** (the `breaking` label), then
  **Changes**; a dependency bump (Renovate's pull requests, and any carrying the
  `dependencies` label) and a pull request labelled `internal` are left out altogether, and
  the commit log has them. So the title is the release note: it says what changed for a
  consumer, not how. A pull request that breaks a consumer (an API removed or changed, a
  behaviour a caller relied on) carries the `breaking` label; one that changes nothing for a
  consumer, a tooling or CI change, a limen bump by hand, documentation for maintainers,
  carries `internal`; `gh label create breaking` and `gh label create internal` make them
  the first time a repository needs them. `limen check` fails a missing or different
  `changelog:` section and a drifted `release.yml`; `limen fix` sets the one and resets the
  other.
