# Limen

The single source of truth for how we build software at Farcloser.

This repository exists for two audiences at once: the **humans** who write our code and
the **coding agents** who increasingly write it alongside us. Everything here is meant to
be read by both — prose that explains *why* we do things a certain way, and tooling that
*enforces and verifies* that we actually did.

## What lives here

The engineering book, the prose and rationale behind every rule and its canonical statement,
is its own repository: [farcloser/regula](https://github.com/farcloser/regula). If a rule is
real, it is written down there first. This repository is what enforces it.

| Directory | Purpose |
|-----------|---------|
| [`cmd/limen/`](./cmd/limen), [`internal/`](./internal) | Devtools, in Go (one module, rooted here). The executable counterpart to the book: `limen` checks, fixes, and bootstraps a repository against the rules. *Limen* — Latin for "threshold": nothing crosses into our codebases without passing it. |
| [`skills/`](./skills) | AI agent skills — packaged instructions that let a coding agent apply our practices directly. `contribute` is the workflow: its own branch in its own worktree, signed commits, green before pushing, a pull request it owns. How an agent gets to *commit and push* at all — its own account, an enclave-bound key, the sandbox — is [`book/identity.md`](https://github.com/farcloser/regula/blob/main/book/identity.md). |

## The operating principle

> Every rule is **written**, **verifiable**, and **enforceable**.

- **Written** — it has a page in the book explaining what and why. No tribal knowledge.
- **Verifiable** — `limen` can decide, mechanically, whether a repository complies.
- **Enforceable** — the same check runs in pre-commit, in CI, and in an agent's workflow,
  so the answer is identical no matter who (or what) is asking.

A rule that cannot be verified is a guideline, and lives in the book as advice. A rule
that *can* be verified gets a `limen` check and becomes policy.

## Requirements

`limen` and its shared `just` recipes run a small set of programs that are **not** among the
pins — they must already be on the system:

| Binary | Used for |
|--------|----------|
| **hermetic** | [forkcloser/hermetic](https://github.com/forkcloser/hermetic): resolves the pinned tools, holds each to its lock, and runs them sealed; `limen fix` runs `hermetic lock` when a repository has no lock yet, and bootstrap then `hermetic install`. hermetic **cannot install itself** — [`limen-install`](https://github.com/farcloser/limen-install) sets it up once per machine (see [`book/tooling.md`](https://github.com/farcloser/regula/blob/main/book/tooling.md)). |
| **git** | `git init` on bootstrap, and the `git ls-files` / `git diff` / `info` recipes. |
| **bash** (≥ 3.2), **sh**, **awk**, **sed**, **grep**, **find**, **diff**, **cmp**, **getconf**, **ssh-keygen**, and on macOS what signs | the programs of the host the recipes run by name, each named with the one file it is, per operating system, under `[system.<os>]` in [`.limen/hermetic.toml`](./.limen/hermetic.toml). Nothing else of the system is on a recipe's `PATH`. |

Everything else the recipes use — `go`, `just`, and the whole lint/test/release toolbelt
(`shellcheck`, `golangci-lint`, `yamlfmt`, `anchorite`, `jq`, `gotestsum`, `goreleaser`,
`cosign`, and `limen` itself) — is pinned and installed **by hermetic**, so it is not a manual
prerequisite; [`.hermetic/hermetic.toml`](./.hermetic/hermetic.toml) and the baseline it
includes, [`.limen/hermetic.toml`](./.limen/hermetic.toml), are the authoritative list. Every
Go-built tool
(`git-validation`, `godolint`, `dot`, and the source analyzers `deadcode`, `govulncheck`,
`go-licenses`) is a `tool` directive in [`.limen/tools/go.mod`](./.limen/tools/go.mod), built by the pinned
`go` itself (see [`book/tooling.md`](https://github.com/farcloser/regula/blob/main/book/tooling.md#go-built-tools-are-gomod-tools)).

## Using `limen`

Machine setup is one bootstrap: [`limen-install`](https://github.com/farcloser/limen-install)
installs hermetic and, through the pins in its root, `limen` itself — both globally available
afterward (see [`book/tooling.md`](https://github.com/farcloser/regula/blob/main/book/tooling.md)):

```bash
brew install farcloser/brews/limen    # or run the limen-install script directly
```

(For hacking on limen itself, build it from your clone with `just do build go`, which writes
`.build/limen`: the checkout you are working on, built by the pinned `go`.)

```bash
limen check [path]            # check the repo at path (default ".")
limen check -json [path]      # machine-readable findings
limen fix [path]              # remediate an existing repo (create/overwrite/merge)
limen bootstrap -description <text> <path>
                              # new compliant repo (git init, write everything, install tooling)
limen github check            # audit the repo's GitHub settings against the baseline (via gh)
limen github fix              # repair the fixable settings, plan-then-apply
```

`check` reports; `fix` repairs what it safely can and flags the rest as advisories — for the
tools rule that includes seeding `.hermetic/hermetic.toml` when there is none and having
hermetic write its lock (`hermetic lock`) when that is missing; a manifest or a lock that
exists is the project's, and never rewritten. `bootstrap` is `fix` on an empty directory, and
finishes by fetching the pinned tooling (`hermetic install`); `hermetic allow`, once in the
clone, is then what lets its tools be typed by name.
Add `-json` to any of them. `bootstrap` writes a `Closed-source`
`LICENSE` by default (`-license <id>`, `-holder <name>`), and the repository's
`.repository.yaml` from `-description`, which it requires, `-homepage` and `-topics a,b`.

Exit codes: `0` success (all passed / all resolved) · `1` a rule failed or needs manual
attention · `2` usage error.

## How a coding agent uses this repo

1. Read the relevant chapter of the book to understand intent.
2. Apply the practice (write the file, structure the package, …).
3. Run `limen check` to confirm the result complies — and rely on the same command in CI
   as the backstop.

## Status

Early. We are bootstrapping from the ground floor:

- [x] Repository shape and operating principle (this README)
- [x] **Common / mandatory files** — every repo must be a git repository and carry a
      recognized `LICENSE`, an `.editorconfig` and `.gitignore` matching the shared baselines,
      a `README`, and a root `.justfile` carrying the shared-baseline import plus the canonical
      `.limen/just/` modules. See
      [`book/mandatory-files.md`](https://github.com/farcloser/regula/blob/main/book/mandatory-files.md) and [`cmd/limen/`](./cmd/limen).
- [x] **Per-language rules** — conditional checks that fire only when a language is present:
      shell → `.limen/.shellcheckrc`, and YAML → `.limen/.yamlfmt`. See [linting](https://github.com/farcloser/regula/blob/main/book/linting.md).
- [x] **Project tooling** — every repo pins its build/CI tooling through hermetic: a committed
      `.hermetic/hermetic.toml` that includes limen's baseline, plus the committed
      `.hermetic/hermetic.lock` hermetic resolved it to. See
      [`book/tooling.md`](https://github.com/farcloser/regula/blob/main/book/tooling.md) and [`cmd/limen/`](./cmd/limen).
- [x] **GitHub settings** — repository configuration audited and repaired like any other
      rule: merge doctrine, rulesets, Actions hardening, security features. See
      [`book/github.md`](https://github.com/farcloser/regula/blob/main/book/github.md) and `limen github check|fix`.
- [ ] Further rules, one chapter and one check at a time.

## Layout conventions

`limen` is itself a Farcloser repository and is expected to pass its own rules — we
dogfood `limen` against this tree.
