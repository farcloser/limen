# GitHub settings

Repository settings are configuration like any other — they gate real security properties
(who can push a release tag, whether a workflow token can write, whether a leaked secret
gets blocked) — yet they live behind a web UI, drift when humans click, and are enforced by
tribal memory. The operating principle applies unchanged: **every rule is written,
verifiable, and enforceable.** This chapter is the written part; `limen github check`
verifies, `limen github fix` enforces.

```bash
limen github check            # audit the repo's settings (slug inferred from origin)
limen github fix              # plan → consent → apply → re-audit
limen github check -repo owner/name -json
```

## The floor model

The baseline is a **floor**: a repository may be *stricter* than it, never looser. A repo
that disables a merge method the baseline allows is compliant; one that enables a method the
baseline forbids is not. Settings the baseline does not name are not judged.

Every check yields one of four verdicts:

| Verdict | Meaning |
|---|---|
| ok | matches or exceeds the floor |
| fail | below the floor — `limen github fix` can repair it |
| advisory | below the floor but **never auto-fixed**: people, credentials and content (collaborators, deploy keys, webhooks, a description nothing declares) are a human's to change |
| unverifiable | the API cannot answer under the current token — reported distinctly, and it does **not** count as passing |

The catalog of checks is the tool itself: run `limen github check` and read the findings;
each names its check identifier. The book carries the reasoning, not a copy of the list.

## Exceptions — `.lint-github.yaml`

A repository that needs to deviate declares it, in a committed file at the repository root,
with a reason — the escape hatch lives in review, never in a UI click:

```yaml
# .lint-github.yaml — where and why this repository deviates from what
# `limen github check` enforces. Delta only, one reason each.
wiki: hosts the operations runbook
org-admins: apostasie is the sole owner
```

The file is a **delta**: exceptions only, never a full settings copy. Each entry is
`check-identifier: reason`. An exempted check reports ok, visibly carrying the reason; an
unknown identifier or a missing reason fails the file itself. It is named for its lane like
the other project-owned carve-outs (`.lint-go.yaml`, `.lint-links.toml`, `.lint-signers`):
one file per check, read by that check alone.

Every declarable identifier, grouped (a test pins this list to the live check catalog):

```yaml
# .lint-github.yaml — every declarable identifier
# --- Repository: security posture ---
# secret-scanning: <reason>
# secret-scanning-push-protection: <reason>
# dependabot-alerts: <reason>
# dependabot-security-updates: <reason>  # baseline is OFF (Renovate is the one bot); exempt to keep Dependabot's own PRs
# private-vulnerability-reporting: <reason>
# code-scanning: <reason>  # OPT-IN: listing this REQUIRES CodeQL default setup (a stricter floor), never exempts
# --- Repository: Actions hardening ---
# actions-workflow-permissions: <reason>
# actions-approve-pull-requests: <reason>
# actions-allowed: <reason>
# actions-fork-pr-approval: <reason>
# actions-access-level: <reason>
# --- Repository: merge & branch workflow ---
# merge-methods: <reason>
# squash-commit-defaults: <reason>
# delete-branch-on-merge: <reason>
# auto-merge: <reason>
# update-branch-suggestions: <reason>
# default-branch: <reason>
# web-commit-signoff: <reason>
# --- Repository: rulesets ---
# ruleset-default-branch: <reason>
# ruleset-version-tags: <reason>
# legacy-branch-protection: <reason>
# --- Repository: hygiene & surface ---
# description: <reason>
# homepage: <reason>
# topics: <reason>
# issues: <reason>
# wiki: <reason>
# projects: <reason>
# discussions: <reason>
# forking: <reason>
# pages: <reason>
# community-health-files: <reason>  # a fork keeping upstream's security policy, say
# outside-collaborators: <reason>
# webhooks: <reason>
# deploy-keys: <reason>
# actions-secrets: <reason>
# environments: <reason>
# agents-team: <reason>
# renovate-processing: <reason>  # self-hosted Renovate without a dashboard, say
# --- Organization (only read by `limen github … -org <name>`) ---
# org-two-factor-requirement: <reason>
# org-default-repository-permission: <reason>
# org-members-create-public-repositories: <reason>
# org-members-fork-private-repositories: <reason>
# org-members-change-repository-visibility: <reason>
# org-members-delete-repositories: <reason>
# org-members-create-public-pages: <reason>
# org-web-commit-signoff: <reason>
# org-admins: <owner logins>  # the roster declaration: every actual owner login must appear here
# org-actions-enabled-repositories: <reason>
# org-actions-allowed: <reason>
# org-actions-sha-pinning: <reason>
# org-actions-workflow-permissions: <reason>
# org-actions-approve-pull-requests: <reason>
# org-actions-fork-pr-approval: <reason>
# org-actions-self-hosted-runners: <reason>
# org-code-security-configuration: <reason>
# org-dependabot-security-updates: <reason>  # Dependabot raises the fix PRs here, not Renovate, say
# org-installed-apps: <reason>
# org-renovate-installed: <reason>  # Renovate is self-hosted from <repo>, say
# org-webhooks: <reason>
# org-actions-secrets: <reason>
# org-teams: <reason>
# org-agents-team: <reason>
# org-personal-access-tokens: <reason>  # read by GitHub App tokens only: declared where the audit runs with a personal token
# org-profile-description: <reason>
# org-community-health-repo: <reason>
# org-community-health-content: <reason>
```

A few checks are **opt-in**: listing them declares a *stricter* floor, never an exemption.
Today that is `code-scanning`: the baseline does not require CodeQL (the SAST posture is
golangci plus govulncheck), but a repo that parses untrusted input can require it of itself,
and `limen github fix` then configures default setup. What default setup analyses is CodeQL's
own list of languages (C/C++, C#, Go, Java/Kotlin, JavaScript/TypeScript, Python, Ruby, Rust,
Swift, and GitHub Actions workflows:
[about code scanning with CodeQL](https://docs.github.com/en/code-security/code-scanning/introduction-to-code-scanning/about-code-scanning-with-codeql)).
A repository whose code is in another language, Objective-C or shell, gets its workflows and
whatever it carries in those languages analysed, a JavaScript test helper say, and nothing
else, so a green `code-scanning` check there covers less than the code; the opt-in is worth
declaring only where the code is on that list.

## What the baseline asserts

- **Security features on.** Secret scanning with push protection, Dependabot alerts, private
  vulnerability reporting: GitHub's own defenses, and no repository for which "off" is right.
  Code scanning is deliberately not required ([linting Go](./linting-go.md)); a repo may opt
  in through the exceptions file.
- **One dependency bot.** Dependabot *alerts* stay on, as the vulnerability signal Renovate
  consumes; Dependabot *security updates*, the toggle that has Dependabot open PRs, is
  **off**. Two bots do not coordinate (one advisory, two PRs), and Dependabot ignores every
  convention the repository sets: no release cooldown, no reading of the tools' manifests,
  its own branch and commit shape. The shared Renovate preset enables `vulnerabilityAlerts`
  explicitly, which makes Renovate's fix PRs reach `// indirect` Go modules too, so nothing
  Dependabot would have caught goes unraised. The preset also runs lock file maintenance
  weekly, one pull request per repository regenerating every lock Renovate supports
  (`Cargo.lock`), so a transitive crate does not wait for a direct bump; Go has no such lock
  in Renovate, so an indirect Go requirement moves with the direct bump that re-resolves it
  and with the alerts. A repository that wants Dependabot's PRs anyway declares
  `dependabot-security-updates`.
- **Renovate is processing the repository**, not merely installed on the organization. Every
  configuration check can be green while Renovate skips a repository: it skips forks by
  default under an all-repositories installation, decided from `renovate.json` before any
  preset resolves — four forks once sat silent for three weeks with every audit passing. The
  proof is the open **Dependency Dashboard** issue the app keeps on every repository it
  manages, present whether or not anything is pending; the shared preset turns the dashboard
  on explicitly. A failing verdict with no fix: nothing in the API starts a Renovate job, so
  the message carries the remedy (trigger one from the Mend Developer Portal; for a fork,
  confirm `forkProcessing` and that the job is not disabled). A repository whose first run
  has not happened yet fails too: not yet true and false deserve the same red. A self-hosted
  Renovate that keeps no dashboard declares `renovate-processing`.
- **Actions hardened, and on.** The default workflow token is read-only, workflows cannot
  approve pull requests, and the allowed-actions policy is restricted: GitHub-owned actions
  plus an allowlist, never "all". Outside farcloser the allowlist names limen's reusable
  workflows (`farcloser/limen/.github/workflows/*@*`), which the lanes are called from and
  which a restricted policy admits from the owner's own organisation alone; the pattern
  applies to public repositories, GitHub's rule. Whatever else a repository allows stays.
  Actions switched off at the repository fails the same check: the required checks can then
  never run, and a pull request waits on an empty check suite with nothing naming the cause
  (forkcloser/go-xz, two hours of it). This mirrors the canonical workflows' own construction:
  one SHA-pinned first-party action, everything else through hermetic and `just`.
- **A secret stays behind an environment.** A repository or organisation secret is one every account
  with write access reads (why: the tree's [`secrets`
  rule](./mandatory-files.md#the-secrets-rule--a-secret-stays-behind-an-environment), which holds
  the workflows' side, the `environment:` on the job). So a repository secret is an advisory naming
  the move (`gh secret set … --env …`, then the delete), an organisation secret the same in the
  organisation audit, and the `environments` check holds GitHub's side: every environment the
  default branch's workflows deploy to exists, admits some refs rather than every branch, and holds
  the secrets its jobs read, the finding naming the `gh secret set` that is missing. The signing
  policy's `release` environment is held to its shape, custom deployment policies with the one `v*`
  tag policy, a required reviewer and no administrator bypass ([releasing](./releasing.md)): `fix`
  creates or reconciles it,
  the organisation's owners (or the user the repository belongs to) as reviewers when it has none,
  and never touches a value.
- **Features off unless used, issues on.** Wiki, projects, discussions off: documentation
  lives in the repository, issues are the tracker — so issues themselves must be on, or
  `SUPPORT.md` and the org-wide issue forms point at nothing. An exception either way is
  declared.
- **A repository is what it declares.** The description, the homepage and the topics GitHub
  shows are held to the repository's `.repository.yaml`
  ([the `repository` rule](./mandatory-files.md#the-repository-rule--what-a-repository-says-it-is)),
  read from the default branch: what is shown follows what was merged, never a branch being
  edited. A difference fails, and `fix` copies the declaration: it is reviewed text, so
  copying it changes nothing a human did not write. A homepage the file leaves out is
  removed. The topics are compared as a set and written as the whole list; a public
  repository that declares none gets an advisory and keeps the ones it has. A file that is
  not the shape is compared with nothing, and nothing is written from it: the three checks
  are advisories naming the line. A repository without the file gets, here, the older,
  weaker judgment, an advisory for an empty description and for a public repository without
  topics, its homepage not looked at: the missing file is the `repository` rule's failure,
  in the repository's own CI, and a repository being created has none yet when the fixer
  first runs.
- **The agents team has write.** Coding agents contribute through a dedicated account that
  holds write on every repository through the organization's `agents` team
  ([identity and keys](./identity.md#per-repository)). A repository created without the
  grant is one the agents can read but not push to, and nothing says so until a push fails
  on a 403. `check` reports it; `fix` grants it — the one team grant the baseline applies
  itself, additive only: write for the canonical team, never a removal, never a person. The
  team and its members stay human work: a missing team is a failing verdict with the
  commands printed, never a fix.
- **The default branch is `main`.** The canonical workflows read the default branch where
  they can: the cache saves, the fuzz corpus and the cache budget's prune take it from the
  event or the API, never from the name. They cannot in an `on:` filter, which takes no
  expression: `ci`, `security` and the cache budget trigger on pushes to `main` by name, and a
  repository whose default branch is named otherwise runs them on no push at all: no
  push-triggered scan, no cache saved, no prune, and nothing saying so (forkcloser/go-licenses,
  on `master` from its fork until renamed). So the name is the floor: `check` fails it, and
  `fix` renames the branch (GitHub retargets the open pull requests and redirects the old
  name; a clone re-points with `git remote set-head origin --auto`). The audit is the one
  place that says it: everything else, the lanes included, works on whatever the default
  branch is called, and a repository that drifts loses only what the three filters gate until
  the next `limen github check`.
- **One mechanism protects the default branch.** The rulesets are it. Classic branch
  protection left on the same branch is a second set of rules that nothing reconciles, and
  the two drift apart: a required check renamed in the ruleset and not in the classic rule
  blocks every merge with nothing in the ruleset to explain it. An advisory verdict: deleting
  protection is a human's act, done once `limen:main` is active. The audit reads the default
  branch alone.
- **The owner's security policy and contribution terms apply.** They live once, in the
  owner's `.github` repository (below), and GitHub serves a repository's own copy in their
  place. A repository carrying its own `SECURITY` or `CONTRIBUTING` file (at the root, under
  `.github/` or under `docs/`, whatever its extension and case: GitHub reads
  `CONTRIBUTING.rst` and `contributing.md` alike) therefore answers a reporter with something
  else, and a fork with upstream's: upstream's contacts, upstream's terms. A directory GitHub
  lists only in part, at its ceiling of a thousand entries, is `unverifiable`. An advisory verdict: the file goes
  in a pull request, or the check is exempted when the copy is deliberate.
- **The merge doctrine and the rulesets**, below.

## Mainline doctrine: pull requests always

The decided merge model, enforced by the repository settings and the `limen:main` ruleset:

- **Merge commits are allowed, and linear history is not required.** This reverses the
  original rule ("merge commits are disallowed, history reads as a sequence of reviewed
  changes"), which lost the argument to a GitHub constraint: GitHub's rebase merge
  *recreates* commits, rewriting committer and SHA, so it always produces unsigned commits,
  and GitHub disables that button on a branch requiring signatures. Linear history forbids
  merge commits. Squash was all that remained, and it collapses every multi-commit pull
  request to one commit. Of the three methods, exactly one preserves a pull request's
  history:

  | Method | Commits | Signatures |
  |---|---|---|
  | Squash | destroyed | one new commit, GitHub-signed |
  | Rebase | preserved | **destroyed** — rewritten, unsigned |
  | Merge | **preserved verbatim** | **preserved** — nothing is rewritten |

  A merge rewrites nothing: the branch's commits land with their own SHAs and their author's
  signature, under a merge commit GitHub signs itself. Braided history is the price, and the
  cheaper one: bisect still works, and the claim that every mainline commit was individually
  CI-tested was never quite true under rebase merges either. `rebase` stays in the allowed
  list, inert while signatures are required. If the bubbles become unreadable, the mitigation
  is `strict_required_status_checks_policy` (branches up to date before merging:
  semi-linear history at the cost of serializing every merge behind a rebase), off by default
  for exactly that reason.
- **Pull requests, always, and one required approval.** The approval is not about review
  quality on a solo project; it is what makes "a bot cannot land code on `main`" true rather
  than written down. Every write-level identity — the agent account, and every GitHub App,
  since `contents: write` is the permission GitHub's merge endpoint takes — can otherwise
  open a pull request, wait for its own green gate, and merge it with no second party.
  GitHub refuses to let an author approve their own pull request, so one required approval
  means no single identity both proposes and lands. The repository-admin bypass keeps the
  cost off the human, who cannot get their own pull request approved on a solo project;
  admin is a role no App and no write-only account holds. **An approval covers the head it
  was given on**: the ruleset dismisses it on the next push, since an approved pull request
  merges itself and a push after the human looked would otherwise land unread; the new head
  goes through the review again. The same holds for Renovate's branches, which the preset
  rebases on every `main` commit: each rebase drops the project manager's approval, and the
  sweep gives it again at the rebased head. Force pushes and branch deletion on the
  default branch are blocked.
- **Merges wait for green CI.** The `limen:main` ruleset carries required status checks,
  without which auto-merge (and a hasty human) would merge on red. A fresh ruleset requires
  `gate` — the job in the canonical `ci.yaml` that `needs` the shared lanes (the `limen`
  call to limen's reusable `limen-verify.yaml`: every verify leg, fuzz, race and tools) and
  any job the project adds, and fails unless all succeeded — and, where the default branch
  carries `security.yaml`, the `security` check beside it (**Security**, below): what the
  canonical workflows report, read from the default branch, never assumed from the seed. The
  check names stay project-owned, so reconciliation preserves what a repository declared,
  with one exception: canonical names follow the workflows. A ruleset still naming the
  matrix legs (`verify (…)`) on a repository whose `ci.yaml` carries the gate job is drift,
  and `limen github fix` moves it onto `gate`: a leg the matrix dropped is a check nothing
  reports, and the pull request waits on it forever. `gate` alone on a repository whose
  default branch carries the security lane is moved onto `gate` and `security`, and
  `security` required where no lane reports it is moved back. A repository without the gate
  job keeps its legs, and gets no fresh `limen:main` until it has one: the fixer never
  creates a ruleset that requires a check nothing reports (a pre-gate repository reached by
  the `-all-repos` sweep was exactly that, and every pull request on it waited forever).

  The single gate is deliberate. Branch protection names contexts as *strings*, so requiring
  the matrix legs directly would bake one repository's runner list into every ruleset; a
  project with a different matrix then waits on checks nothing will report, and the symptom
  is the worst kind: "Expected — Waiting for status to be reported" with nothing red to fix.
  One stable name decouples them. The gate job is written with `if: always()` and asserts
  `needs.limen.result == 'success'`, and each project job's, explicitly: without `always()`
  a failed dependency *skips* the gate rather than failing it, and a skipped required check
  does not block a merge.

  <a id="what-the-matrix-proves"></a>
  **What the matrix proves.** CI verifies that everything works on every platform, which is
  two things. The *code* is verified for every platform by the per-platform analysis legs,
  which cross-compile every GOOS/GOARCH pair from whichever host runs them; one leg would
  cover that half. The *commands* that do the verifying work on every platform — `just lint`
  and `just test`, whole, under git-bash on windows, on arm64 and x64, with the pinned tools
  resolving natively — and that half is what the matrix exists for. So a lane is never
  skipped on a host where its tool is slow, emulated or awkward: a windows leg that runs
  shellcheck emulated at six times linux's time is proving the developer environment works
  there; one that skips it has stopped proving anything about windows. Speed comes from
  caches, never from proving less. The runner images are part of what is proven, so they are
  not dependencies to bump: the shared Renovate preset turns off the runner-image proposals
  (`ubuntu-24.04` to `26.04`, `macos-15` to `26`); the matrix moves when a platform target
  moves, as a reviewed change to the canonical seed, while the actions the workflows call
  keep being bumped like any dependency.

  <a id="fuzz"></a>
  **Fuzz.** The shared lanes carry a `fuzz` job: one linux leg running `just do test go
  fuzz`, a short coverage-guided fuzz of every `Fuzz*` target ([recipes](./recipes.md)).
  One leg, not the matrix: fuzzing explores the same code from the same corpus wherever it
  runs. The job caches the generated corpus between runs (`GOCACHE/fuzz`, keyed on the fuzz
  sources) so a short budget compounds into depth, uploads any crasher under `testdata/fuzz/`
  as an artifact, and feeds `gate`, so a crasher blocks a merge like a failing test. Safe
  everywhere: the recipe reports "no Fuzz* targets" and passes where there are none.

  <a id="race"></a>
  **Race.** The shared lanes carry a `race` job: one linux leg running `just do test go
  race`, the unit tests under the race detector ([testing Go](./testing-go.md)). One leg:
  the detector finds the same races on any platform it runs on, and the verify legs run the
  suite without it. It feeds `gate`, so a race blocks a merge like a failing test. Safe
  everywhere: the recipe says "no go.mod" and passes where there is none.

  <a id="security"></a>
  **Security.** The verdicts that move without the tree are not in `ci.yaml` at all: the
  vulnerability scans, and the link check, whose verdict is the web's. A canonical
  `security.yaml`, a content-pinned caller of limen's reusable `limen-security.yaml`, runs
  the project's `just security` (the shared `do::security::default` plus whatever scans the
  project adds) on one linux leg, on every push and pull request and once a day, and asserts
  it in a `security` job, the check the ruleset requires. Apart on purpose: a linter's
  verdict is a function of the tree, a scan's of a database that moves without it, so inside
  `ci.yaml` a new advisory would turn `gate` red on a pull request that changed nothing near
  it. In its own lane the red is one check that says what it is, the schedule is how `main`
  learns of an advisory between pushes, and the answer is the dependency bump Renovate
  opens, never a code change on whichever pull request was open. The check is required in
  its own name where the lane exists: a vulnerability reachable from a pull request blocks
  its merge, and a red inherited from `main` is explained on the pull request until the bump
  lands. Safe everywhere: the recipe says "no go.mod" and passes where there is no Go module.

  <a id="tools"></a>
  **Tools.** No job installs every tool to prove the pins. A lock records each platform's
  file by digest when hermetic writes it, every platform resolved and held to the evidence
  the manifest names, so a file missing from a release, or failing its evidence, never
  reaches a lock; a job then fetches the tools it runs, each held to that lock at its first
  call. What a source serves today is checked against the lock by the `lint` lane's `tools`
  recipe (`hermetic verify`), which writes nothing. (The Go-built tools are
  `.limen/tools/go.mod` directives; the verify legs build them.)

  **Caches on the verify legs.** Each leg restores the tools as hermetic downloaded them,
  per architecture since they are native binaries, and the Go build, module and linter
  caches keyed on the pinned go's version and every `go.sum`; the per-platform analysis legs
  otherwise compile the whole module graph five times, cold, on every run. Fallback keys are
  taken: the build cache is content-addressed, the module cache checksum-verified,
  and a restored tool's file is hashed against the lock before it is unpacked, while one a
  bump moved is fetched and held to it, so a stale restore only costs what it cannot reuse.
  The one restore that takes none is the tools' on the default branch, the run that saves
  them: it fetches the lock's files from their sources, so an entry never carries the
  generations before it.

  <a id="cache-budget"></a>
  **The cache budget.** GitHub keeps 10 GB of Actions caches per repository and evicts the
  least recently used beyond it, the current entries included, so a repository over budget
  runs cold at random: a Windows leg measured at 8 minutes took 22 twice in one night
  because its image had been evicted. Two things spend the budget for nothing. A cache a
  pull request run saves is scoped to that pull request's merge ref and restorable by
  nothing else, not the base branch, not another pull request; measured, those were half of
  several repositories' budget. And every pin or `go.sum` change starts a new generation of
  every key while the old one lingers until eviction; two generations of the Windows images
  and the Go caches are over budget on their own. So the canonical lanes restore everywhere
  and save on `main` only, on a miss (`actions/cache/restore` and `actions/cache/save`,
  never the combined action, whose post step saves wherever it ran). One content-pinned
  composite action, `.github/actions/cache`, keeps a job's caches in three calls: `attach`
  before setup-hermetic (on Windows the Go caches live in one disk image whose paths the
  steps after it read, so it is attached first), `restore` right after setup-hermetic,
  before the job runs a tool (the tools first, on every system, then on
  Linux and macOS the Go caches as files: resolving their paths runs `go`, which the tools'
  cache holds) and `save` at the end. Of hermetic's root the tools' cache holds the files it
  downloaded alone (`store/blobs`), keyed by the two lock files: each is one plain file
  named by its digest, which hermetic hashes against the lock before it unpacks it, so the
  cache decides nothing, and nothing else of the root is ever restored. Never the unpacked
  trees: a tree holds links, the tar `actions/cache` runs on Windows is Git's, an MSYS2
  program whose default [writes a copy of the target](https://www.msys2.org/docs/symlinks/)
  where a link is asked for, and hermetic refuses a tree that is not what its listing
  says; the Windows jobs failed at their first tool once the cache existed. The tools are
  saved by `restore` itself, on a miss, right after `hermetic install`: at the job's end
  the store also holds every other platform's files, which the `tools` lint lane fetched,
  several times what the host runs. A workflow names no platform and no cache mechanism; what differs between jobs
  is an input (`go`, `linter-cache`), not a copy of the steps that drifts apart unseen,
  which is how the verify and security lanes came to share a Go key over different paths;
  the Go cache with the linter's is now `go-lint-`, the one without it `go-`. A repository
  that pins a Rust toolchain (`rust-toolchain.toml`) gets a `rust-` cache too, with no
  input: what the Rust lanes install under `.build/` (rustup with the toolchain, cargo's
  caches, zig's), keyed on the toolchain file and every `Cargo.lock`; on Windows those
  directories are junctions into the image, as the linter's cache is. Each mode is called
  once per job: attach and restore leave what save needs in the job's environment, and a
  second call fails. A key is never overwritten, so the caches that accumulate (Go's build
  cache, the fuzz corpus, the Windows image that holds the Go caches) carry the UTC day in
  their key: without it `main` would keep the first build of a `go.sum` forever and the
  corpus would never grow, with it `main`'s first run of a day refreshes them. A
  content-pinned `caches.yaml` keeps one generation per key on the default branch, which it
  reads from the repository, never assumes by name: after each `ci` run there, and once a
  day, every entry under a canonical prefix that is not the newest of its family is deleted,
  through GitHub's own token with `actions: write` on that one job. A family is the key
  without its day, content hash and Go version, plus the entry's version, which GitHub
  derives from the cached paths: two entries under one key over different paths are two
  families, never each other's older generation (the verify and security Go caches were
  exactly that until `go-lint-` split them, and a family on the key alone had each delete
  the other in turn). A project's own caches are pruned the same way when their key starts
  with `project-` and ends as the canonical ones do, in the content hash, the day, or both:
  `project-downloads-<os>-<arch>-<hash>` keeps its newest entry and loses the one a changed
  pin superseded. Under any other name an entry is left alone, and lingers until GitHub
  evicts something. A pull request restores `main`'s caches through the fallback keys and
  pays for what its change touched, which is what a pull request should pay for.

  The Go cache is the one that matters. Measured on primordium's verify job at one commit,
  three runs each: 545 s on Linux with no cache and 253 s with the Go caches alone (608 and
  393 s on macOS, where the runs are noisier). Restoring the Go caches costs 13 to 23 s on
  Linux and 28 to 53 s on macOS.

- **A repository with `Fuzz*` targets runs them in CI.** `ci.yaml` is the project's own, so
  the fuzz job is adopted by hand from the canonical workflow: a repository with `Fuzz*`
  targets and no fuzz job is running its fuzzers nowhere.
- **Every commit is signed.** The `limen:main` ruleset requires signatures, so an unsigned
  commit cannot land on the default branch. Not the same guarantee as the DCO:
  `git-validation` checks that a `Signed-off-by` trailer is present, and a trailer is a line
  anyone can type under any name; a signature binds the commit to a key. Both are required —
  the trailer is the legal assertion, the signature the proof — and we sign with SSH keys
  backed by hardware tokens.
- **Every author is listed.** `.lint-signers` names everyone who authors commits in the
  repository, email and SSH key, in git's allowed-signers format, and `lint commits` fails a
  commit in its range not signed by a key listed for its committer. Not a security boundary
  (a pull request can edit the file) but a forcing function: an author lists themselves in
  their first pull request. Merges author nothing and are skipped, as are GitHub Apps'
  commits (Renovate, the relock workflow), which GitHub signs. A commit made in the web
  UI is signed by GitHub too, and fails: editing in a browser is not a way to contribute.
- **Squash commits default to the pull request title and body**, merged branches are
  deleted automatically, auto-merge is allowed (the project manager arms it at the reviewed
  head, [coding agents as contributors](./agents.md)), and web-UI commits require sign-off — belt
  and braces for a path `lint commits` already refuses.

Requiring signatures has two sharp edges:

- **GitHub refuses a squash merge of a pull request you did not author** into a
  signature-required branch: it signs the squash commit on the author's behalf, and only for
  the author. A bot-authored pull request is merged by that bot (Renovate merges its own
  through the API, which is why auto-merge keeps working).
- **Every commit on a pull request branch must itself be signed.** The merge commit lands
  the branch's commits *verbatim*, so the signatures rule judges each; rebase is disabled
  while signatures are required, and squash is refused to everyone but the author. One
  unsigned commit — a workflow's plain `git commit` fix-up on a bot branch — leaves a pull
  request with no merge path at all. Renovate's commits are safe (GitHub's API signs), and
  the canonical `relock` workflow commits through the GraphQL
  `createCommitOnBranch` mutation for exactly this reason: GitHub signs the mutation's
  commits, where a token-authenticated `git push` signs nothing.

The `limen:tags` ruleset restricts `v*` tag creation, update and deletion to repository
admins: the tag push is the release button ([releasing](./releasing.md)), and the ruleset
names who may press it.

Both rulesets are canonical objects owned by limen: created when missing, reconciled when
drifted, recognized by name. Local weakening is drift and gets reset by `limen github fix`.
The bypass list is compared too, and must be exactly the repository admins: with none, the
admins' own release tag push and merges are refused; with another actor, that actor can
press the button. GitHub shows the list only to an admin's token, so under any other the
check reports it unverifiable rather than guessing.

## Fix semantics

`limen github fix` prints the full plan first — one line per change, current → desired — and
applies only on consent (interactively, or `-yes` for unattended use). Repairs are minimal
writes; the advisory class is never touched: nothing that could lock a person out or break a
credential is changed by a tool. After applying, it re-audits and reports the
**post-state**, not the intent. A change that applied without error and still fails on the
re-audit is a write GitHub accepted and ignored — a feature it gates by plan on that
repository, such as auto-merge on a private repository in a Free organization — and the
finding says so, with the ways out (visibility, plan, a declared exception). It stays a
failure. When the gate is known before the write (an organization whose plan the token can
read, and it is Free), the fixer does not plan the write at all: the check fails up front
and says why, and the plan never promises "→ compliant" for it; thirteen private
repositories in one Free organization once got that promise and the same thirteen failures
a second later.

## Authentication

The API is called in-process over HTTPS, every call on one connection, which is what makes an audit
a few seconds rather than a process and a TLS handshake per read. `gh auth` still owns identity: the
token is `GH_TOKEN` or `GITHUB_TOKEN` from the environment, as CI sets it, else what `gh auth token`
prints for the account the pinned `gh` is signed in as, asked once; limen stores no credential. gh
also stays the verifier of attestations (`gh attestation verify`, `gh release verify-asset`), the
one part worth not rewriting. Reading most of the security settings needs a token with repository
administration read access, listing secrets (the repository's, an environment's, the organisation's)
its secrets read, and writing an environment its administration write; below that, findings degrade
to `unverifiable`, which fails the check rather than faking compliance. A `fix` whose checks could
not be verified plans nothing and says so; "nothing to fix" is said only when every check was
answered. A run with no token fails up front naming the two ways in, instead of reporting every
check unverifiable; a rate limit is waited out once, for as long as GitHub asks, bounded.

The fine-grained permissions, by what the code calls (`internal/github`; a full audit's reads are
held to this table by `TestAuditEndpointFamilies`, so a new read moves it): `check` needs the read
column, `fix` the write column, each on the repositories audited or the organization. A permission
the token lacks fails nothing up front: the checks it serves answer `unverifiable`.

| Scope | Permission | `check` | `fix` | What it serves |
|---|---|---|---|---|
| repository | Metadata | read | read | the repository object, its rulesets, outside collaborators, the private vulnerability reporting flag; every repository permission grants it |
| repository | Administration | read | write | Actions permissions and allow-list, vulnerability alerts and automated fixes, code scanning default setup, teams, deploy keys; `fix` writes the repository's settings, its topics, its rulesets, the `release` environment and its deployment branch policies, and the agents team's grant |
| repository | Actions | read | read | the environments list |
| repository | Environments | read | read | an environment's secrets |
| repository | Secrets | read | read | the repository's Actions secrets |
| repository | Webhooks | read | read | the webhooks |
| repository | Pages | read | read | the Pages site |
| repository | Contents | read | write | the workflow files, the repository's declaration, the default branch's object, the community-health files in the tree; `fix` renames the default branch |
| repository | Issues | read | read | Renovate's open issues, the dashboard |
| organization | Administration | read | write | the Actions policy, code security configurations, app installations; `fix` writes the organization's settings, its Actions policy and its configurations |
| organization | Members | read | read | members, teams, a team's members and repositories; the agents team's grant is the repository's Administration write with this |
| organization | Secrets | read | read | the organization's Actions secrets |
| organization | Self-hosted runners | read | read | the runners |
| organization | Webhooks | read | read | the webhooks |
| organization | Personal access tokens | read | read | the fine-grained tokens granted access, an App token's only: GitHub serves this endpoint to no fine-grained personal access token, so under one the check is `unverifiable` |

`GET /orgs/{org}` and `GET /users/{login}` need no permission; the organization's governed
fields are in the response for an owner's token only (below). A classic token's scope is each
endpoint's own, not one per row: the organization's webhooks need `admin:org_hook`, the
collaborators list `read:org` beside `repo`, and the token inventory is read by no classic
token. `gh auth login`'s minimum scopes, `repo`, `read:org` and `gist`, read the repository
rows and leave the organization's governed fields unread.

## Organization level

`limen github check -org <name>` (and `fix -org <name>`) audits the organization's own
settings, the layer that decides what every *new* repository is born with. The same floor
semantics, verdict classes and exceptions file apply (org runs read the exceptions from the
working directory, canonically the org's `.github` repository). The order in which a new
organization meets each item is in
[creating and onboarding an organization](./organizations.md). The catalog:

- **Membership floor**: members' default repository permission capped at read, no
  member-created public repositories or public Pages sites, no forking of private
  repositories, org-wide web-commit sign-off (the DCO switch every repository inherits). All
  fixable in one consolidated update. Two floors the API can read but not write — members
  changing repository visibility or deleting repositories — report as advisories, and the
  2FA requirement is advisory by nature: enabling it evicts members without 2FA.
- **The owner roster** is a standing advisory until you declare who the owners are meant to
  be, in `.lint-github.yaml`:

  ```yaml
  org-admins: apostasie is the sole owner
  ```

  Despite living among the exceptions, this one is **not** an escape hatch: the reason is
  *parsed* — every login-shaped token in it is matched against the live roster on every run —
  so the declaration keeps enforcing after it is written. An owner not named in it re-raises
  the finding, which is the point: someone becoming an org owner is exactly the event to hear
  about. A reason that names nobody silences nothing. Removals only leave a stale name
  behind, which review catches on the next edit.
- **Org-wide Actions policy**: the org twin of the per-repository hardening, so new
  repositories are born hardened: Actions restricted to GitHub-owned (never "all"),
  SHA-pinned `uses:` required org-wide, read-only default workflow token, no PR approvals
  from workflows, fork-PR approval for all first-time contributors, a self-hosted-runner
  inventory (baseline: none).
- **Security configuration**: a default code security configuration exists for new
  repositories (the mechanism GitHub replaced the legacy per-org security fields with).
  An organization with none fails, and `fix -org` creates one named `limen` and sets it as
  the default: the dependency graph, Dependabot's alerts, secret scanning with push
  protection and private vulnerability reporting enabled, Dependabot's security updates
  disabled, code scanning left to each repository, enforced. It carries
  `advanced_security: enabled`, which GitHub requires beside secret scanning and refuses
  the request without, on a free plan too. An organization that already has a default of
  its own, under any name, passes as it is.
- **Standing inventories**: installed GitHub Apps, org webhooks (HTTPS + secret + TLS verification),
  org-level Actions secrets (names only, each an advisory naming the environment move), teams,
  fine-grained PAT grants — visible on every audit, so a grant nobody remembers making has nowhere
  to hide. The last is visible to a GitHub App's token alone: GitHub answers a personal token
  404 on that list, whatever the organization's token policy, so under one the check is
  `unverifiable` and no setting clears it. An organization audited with a personal token
  declares it, with that reason, and reads clean:

  ```yaml
  org-personal-access-tokens: read by GitHub App tokens only; audited with a personal token
  ```

  It is the one `unverifiable` a declaration covers, because it is the one no token of the
  audit's kind can ever read. A check left unanswered by a failed request, or by a scope the
  token lacks, stays `unverifiable` under any declaration.
- **The agents team, organization-wide**: the team exists, has members, and holds write on
  every repository that is not archived; the org view of the per-repository `agents-team`
  check, so one audit lists every repository created without the grant, and `fix -org`
  grants them in one run. A missing or empty team is reported, never created or filled.
- **Renovate installed**: the one GitHub App the baseline depends on. Every governed
  repository carries a seeded `renovate.json` and the content-pinned checksum-refresh
  workflow; without the app on the organization none of it runs, and every pin silently
  stops moving. A failing verdict, never auto-fixed: installing a GitHub App is a
  browser-only consent flow. A self-hosted Renovate is declared in `.lint-github.yaml`.
- **The org `.github` repository**: exists, public (GitHub silently ignores a private one as
  a fallback source), and carries the canonical community-health set: `SECURITY.md`,
  `CONTRIBUTING.md` (the DCO terms, where contributors look) and the org profile README.
  Advisory verdicts: creating repositories and authoring policy is human work, and the
  repository's own compliance is `limen check` inside it.

One deliberate absence: **org rulesets**. The per-repository `limen:main` / `limen:tags`
rulesets remain authoritative; migrating them to org-level rulesets comes with the
scheduled drift audit (https://github.com/farcloser/limen/issues/507; the catalog is
[`design/LIMEN-GITHUB.md`](../design/LIMEN-GITHUB.md)). Org reads need an owner-scoped
token: the governed fields are absent from anonymous responses, and absent classifies as
`unverifiable`, never as passing.

## Watching an organization

Watching is the one thing about an organization that is an account's and not the
organization's: GitHub keeps it per account and per repository, and has no setting that
watches the repositories an organization gains. `limen github watch -org <name>` (the flag
may be given several times) subscribes the account the token belongs to, to all activity in
every repository of the organization that it has no subscription to, as the Watch button's
"All Activity" does: the plan first, then consent, as `fix`. A repository already watched
is counted and left; one the account ignores is named and left, since that is somebody's
choice where no subscription is only the default; archived ones are passed over. Run again,
or on a schedule with `-yes`, it picks up what was created since. The account is whoever
the token is, and a session's token is the bot's: `-as <login>` refuses to run as anyone
else, which is what a scheduled run carries. The token needs the `notifications` scope:
without it GitHub answers a subscription's read with the 404 of a repository nobody
watches, so every repository reads as unwatched, and the command takes a 404 on its first
write for the missing scope, says so, and stops.

## Enforcement

`limen github check [-repo owner/name]` / `check -org <name>` — or, through the recipes,
`just do lint github [args]` and `just do fix github [args]` — verifies all of the above
against the live target and exits non-zero on any failure, advisory or unverifiable finding.
The same command on a laptop and in CI. Settings drift *back* when humans click, so the end
state (in the design plan) is a scheduled audit. See [`../cmd/limen/`](../cmd/limen).

<a id="creating-a-repository"></a>
## Creating a repository

The order matters: two of the rules above are traps for whoever goes first, both hit on the
two repositories created in one day.

1. **Create it empty.** `gh repo create <org>/<name> --private` (or public), no README, no
   license: the files come from `limen bootstrap`, not GitHub's templates.
2. **Run the fixer before anything is pushed:** `limen github fix -repo <org>/<name>`, as
   the human. A fresh repository grants the `agents` team nothing — the bot's effective
   permission is *pull*, and its first push is refused with "correct access rights" — and
   the fixer grants it, with the feature toggles, vulnerability reporting and the
   `limen:tags` ruleset. `limen:main` is the one thing it defers: the ruleset requires the
   `gate` check, an empty repository has no workflow to report it, and the fixer never
   requires a check nothing reports.
3. **The bot creates `main`: one empty, signed commit, pushed first.** `Birth` as its
   subject, no tree, signed and signed off as the bot (`git commit-tree -S` on the empty
   tree, or `git commit --allow-empty -S -s`), pushed as `<sha>:refs/heads/main`. Whoever
   pushes first sets the default branch, so this push comes before any branch: a bot
   branch pushed first becomes the default, has to be moved off with `gh repo edit
   --default-branch main`, and cannot be deleted until it is. The commit carries nothing
   because the content is the next step's pull request: a bootstrap pushed straight to
   `main` would be the one change in the repository's history nobody reviewed. This is the
   one push the bot ever makes to `main` ([coding agents as
   contributors](./agents.md#the-workflow)): until `main` exists there is nothing to open a
   pull request against. Before the fixer deferred `limen:main`, a ruleset created on the
   empty repository refused this very push as a pull request into a `main` that did not
   exist; only the bypass actor could create `main`.
4. **The bootstrap is the first pull request.** The bot's branch, cut from that `main`,
   carries the `limen bootstrap` tree, the project's own files, and `.lint-signers`. **The
   bootstrap is run by the current limen release**, checked first with `limen version`:
   outside a repository `limen` is the machine's toolset, as old as its last
   `limen-install` ([project tooling](./tooling.md)), and what a bootstrap seeds once is the
   bootstrapping release's own, the Go toolchain pin among it. Moving
   the tree to a newer release afterwards (`just do tools set limen <version>`,
   then the pinned `just do fix limen`) brings the limen pin and the content-pinned files
   forward and leaves those seeds where the older release put them: a repository
   bootstrapped by an old limen starts on that limen's Go, security advisories included.
   A name resolves by the directory it is typed in, so standing in a repository that
   pins the current release runs it without touching the machine; reinstalling the toolset
   is the other way. `limen bootstrap` does not seed `.lint-signers`, since the keys
   are the human's to publish; the bot copies it from a sibling repository, where the same
   human and the same bot sign ([identity and keys](./identity.md)), so `lint commits`
   verifies the pull request's own commit. Reviewed and merged like any other.
5. **Run the fixer again.** With the canonical `ci.yaml` on `main`, it now creates
   `limen:main`, and from then on everything is pull requests. Until this run `main` is
   unprotected: do it right after the bootstrap merges.
6. **Description, homepage and topics come from the bootstrap.** `limen bootstrap` is
   given them (`-description`, which it requires, `-homepage`, `-topics`) and writes
   `.repository.yaml`, which the first pull request carries; once it has merged the fixer
   copies it to GitHub. That
   write takes administration, which the bot does not have (`gh repo edit` answers it 404):
   the human's run of the fixer, the one of step 5, is the one that sets them.

Then the bot works as everywhere: its own branches, pull requests, the fixer's rulesets in
force from the first one.
