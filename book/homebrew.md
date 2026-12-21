# Homebrew

A repository that is a Homebrew tap: how its formulas are linted, what they pin, and where
the tap is tested.

## Homebrew formulas

A repository that is a Homebrew tap — formulas under `Formula/` (sharded subdirectories
included), casks under `Casks/`; the **modern layout only**, by decision: brew still reads
the legacy locations (`HomebrewFormula/`, bare `*.rb` at the repository root), the recipes
deliberately do not — lints them with brew's **own** tooling — `just do lint homebrew` runs
`brew style` (Homebrew's vendored RuboCop with the formula cops) and `brew audit --strict`;
`just do fix homebrew` is `brew style --fix`. brew loads a non-official tap's formulas only
once the tap is trusted, so the audit trusts the tap for the run and withdraws the trust at
exit when it granted it; the user's trust store is left as it was. No Ruby toolchain is ever
installed for this: brew vendors its own Ruby and RuboCop, and plain RuboCop would not know
the formula rules anyway. Both recipes pass vacuously when the repository carries no
formulas.

Two deliberate exceptions, named because they cut against doctrine:

- **brew is not on the hermetic PATH and never will be.** It is a machine-layer package
  manager that hermetic cannot pin, at a place of the machine's choosing where a manifest
  names one file per operating system, and the PATH exclusion exists to stop machine tools
  substituting for pinned ones — but brew substitutes for nothing here; it *is* the subject
  under test. Whoever runs the recipes hands its location in as a file (`BREW_BIN`, which
  limen's baseline names in its `pass-env`) — the invoking shell knows where
  brew lives, whatever the prefix — and the recipes fail with guidance when it is empty; the
  hermetic PATH itself is untouched. `style` (with its fixing twin) and `audit` may each run
  from a brew of the project's own instead: `BREW_STYLE_BIN` and `BREW_AUDIT_BIN`, exported
  in the root `.justfile`, default to `BREW_BIN`, so a tap that lints with a pinned Homebrew
  of its own (a release extracted under `.build`, pinned as an artifact in
  `.hermetic/hermetic.toml`, never the machine's prefix) points both at it and still
  installs with the machine's brew in `test`, the one lane that installs for real. The
  machine's brew cannot run under a session sandbox (it writes under its own prefix and its
  caches) and refuses a tap it already has installed, so without the knobs `just lint` in a
  tap repository is CI-only.
- **brew needs a tap identity, for `audit` and for `style` alike.** brew addresses
  formulas by tap name, never by path, and reads a tap's own RuboCop configuration
  (`tap_rubocop_style.yml`) only for files it can place in a tap: the same files by their
  path in the tree get Homebrew's own `Library/.rubocop.yml` and a different verdict from
  the one CI and `audit` get. So the project declares which tap it is (`export
  LINT_HOMEBREW_TAP := 'user/name'` in the root `.justfile`) and the recipes register the
  working tree under that name for the duration of the run — a symlink under the chosen
  brew's own taps, so they judge the working tree, not a stale clone — and `style` names
  each formula and cask through that link, never the tap itself: brew takes a tap
  directory as a path and globs every shell script beneath it for shellcheck, which it
  then installs into its own prefix. Audit flags that only make sense on CI (`--online`
  does network calls) go through `LINT_HOMEBREW_AUDIT_FLAGS`.

**What a formula pins.** Every source a formula fetches is pinned by content, like
everything else: a tarball by its `sha256`, a resource and a backport patch likewise. A
formula for one of our own repositories builds from that repository's signed release,
`tag:` **and** `revision:` together: the tag names the release and Homebrew infers the
version from it, the revision ties the checkout to that exact commit, and one Renovate
`github-tags` manager rewrites both. Never `branch:` under a constant `version "dev"`:
Homebrew compares versions to decide what is outdated, and `dev` equals `dev`, so a bump
of the branch, or of a bare `revision:`, reaches no machine that already has the formula
(limen's own sat on a commit pin that way until limen-install had a release). Upstream's
`head` line is
stripped by the fork's patch: a build from a moving branch, pinned by nothing. The one
accepted `branch:` is a meta-formula that installs nothing but its dependencies and a
README; a change to its dependency list bumps its `revision`, so installed machines pick
it up.

**No `post_install` that writes outside the prefix.** Homebrew runs a formula's
`post_install` in its sandbox, with writes allowed to the Cellar, the prefix's own
directories (`etc`, `var`, the link directories), the formula's logs and Xcode's caches, and
nothing under `$HOME`. One that writes to `$HOME` dies at its first write, `brew` prints a
warning and moves on, and nothing looks wrong: limen's formula carried one for months that
never ran once, and the machine's global pin never moved past the first install. A step that
writes the user's home is the user's to run, from a shell, and a formula whose whole job was
that step has no reason to exist: limen's was removed, and the machine toolset is hermetic's.

**Forks of upstream formulas** are refreshed from a **pinned commit** of the upstream tap
(homebrew-core), never from its default branch: the refresh script carries the commit, a
run reproduces the committed formulas byte for byte, and taking upstream's changes means
moving the pin. The fork's modifications live in a patch regenerated with `diff -U1`
against that base (bottle block stripped first, since upstream rewrites it at every
release); applied to the base it must reproduce the committed formula exactly, which is
the check a refresh and its review make.

**Testing the tap is the tap's job.** A consumer repository that installed itself from the
live tap tested whatever release the tap's `main` pointed at, at an unpinned revision, not
its own tree (ssh-agent, until farcloser/ssh-agent#23). The proof beyond linting, `brew
install` (which builds every formula from source, a tap shipping no bottles), `brew test`,
and the service started and stopped, runs in the tap's own CI from the **checkout**: the
working tree is symlinked in as the tap, so a dependency on another formula of the same
tap resolves to the same tree, and `HOMEBREW_NO_AUTO_UPDATE=1` is exported first, because
brew's auto-update rebases every tap it finds, the symlinked checkout included, onto its
remote. The install mutates the machine's live brew, so the recipe runs it on CI's macOS
leg only (a `CI` guard) and skips, not fails, elsewhere. A project recipe that must hand
brew's directory to a script **appends** it to `PATH`, never prepends: the script needs
brew by name, and nothing else of Homebrew's may shadow a pin.
