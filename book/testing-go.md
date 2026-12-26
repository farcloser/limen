# Testing — Go

The Go form of [testing](./testing.md). That chapter says what a test is for and what a
package's tests establish; this one says where each of those lives in a Go repository, and
which tool holds it.

In short:

- **Four test files a package, one per outcome**, so a reader finds the contract without
  reading the suite ([the files](#the-files)).
- **A test is in `package foo_test`.** The lint baseline holds it there, with every test
  linter on ([what the lint enforces](#what-the-lint-enforces)).
- **`just test` runs `unit`, `race` and `cover`.** CI runs `fuzz`, and `race` again, as
  jobs of their own; benchmarks are run by hand ([the lanes](#the-lanes)).
- **A dependency only the tests need goes in a test module**, `internal/<name>/go.mod`,
  never in the library's `go.mod` ([a test module](#a-test-module)).
- **Each rule has one Go shape**: the second process is the test binary, a service is an
  `httptest.Server`, the truth comes from a wider type
  ([the shape of the rules in Go](#the-shape-of-the-rules-in-go)).

The cases that set the rules are beside the rules, in [testing](./testing.md), each marked
**Example**.

## The files

A package's tests are four files, one per outcome:

| File | Holds |
|---|---|
| `contract_test.go` | The contract as a comment at the top, from its sources, each rule cited; the tests of every exported behaviour and error class against it. |
| `bounded_test.go` | The walk within the bound: every class edge, option combination and size around a boundary; call sequences against a model. |
| `fuzz_test.go` | The `Fuzz*` targets past the bound, seeded from it. A crasher lands under `testdata/fuzz/<Target>/` and is committed. |
| `bench_test.go` | The benchmarks, where the package exists for speed. |

A hand-written case remains where no walk reaches, with a comment saying which: a platform
path (a device name, a path past `MAX_PATH`), a contract across processes, a crash inside a
window. An example stays when it catches what a property cannot.

## What the lint enforces

The baseline enables every test linter golangci-lint ships; none is in its disable list
([one lint baseline](./linting-go.md#one-lint-baseline-per-project-carve-outs-lint-goyaml)).

| Linter | What it wants |
|---|---|
| `testpackage` | A test in `package foo_test`: the boundary behind the black-box rule. |
| `paralleltest`, `tparallel` | `t.Parallel()` on tests and subtests. |
| `thelper` | `t.Helper()` first in a helper. |
| `usetesting` | `t.TempDir`, `t.Setenv` and `t.Context` over their hand-rolled forms. |

A `_test.go` file differs from the rest of the tree in two ways:

- **Exempt there:** gocognit, goconst, gosec, varnamelen and wrapcheck. So a `#nosec` in a
  test is dead, and rejected ([silencing a finding](./linting-go.md#silencing-a-finding)).
- **Still on:** `err113`. A dynamic error is right in a test fixture only, compared by
  identity, and a project that wants that carve-out states it in its own `.lint-go.yaml`.

## The lanes

Each is `just do test go <lane>`, but for the benchmarks.

| Lane | What it runs | Set by |
|---|---|---|
| `unit` | gotestsum, `-count=1`. | `TEST_GO_TIMEOUT`, from the root `.justfile`. |
| `race` | The same under the detector: cgo forced, external linkmode. A platform without a detector says so and passes. | |
| `cover` | A per-function summary and an HTML report under `.build/coverage/`. | `TEST_GO_COVER_MIN`: a gate when the project sets it. |
| `fuzz` | Every `Fuzz*` target, under `limen guard`. | `TEST_GO_FUZZ_TIME`, ten seconds by default; `TEST_GO_FUZZ_WORKERS`; `TEST_GO_FUZZ_MEMORY`. |
| `just do perf go bench` | The benchmarks, with allocation statistics. | |

- **The aggregate is the project's.** A project's `test` aggregate names `unit`, `race` and
  `cover`. The bare `just do test go` default is `unit` alone and is not an aggregate. CI's
  own `race` and `fuzz` jobs each run their lane on one leg.
- **A lane's verdict is gotestsum's count**, not `go test`'s status alone. A test binary
  that ends with status 0 before its tests are done is `ok` to `go test`, and the lane fails
  on the tests gotestsum saw start and never finish
  ([known upstream bugs](./upstream.md#gotestsum-exits-0-on-a-run-in-which-it-counted-failures)).
- **The fuzz verdict is a new file under `testdata/fuzz/`**, not the exit code.
- **The fuzz time is spent fuzzing.** The fuzzer's minimization of an input that takes a
  new branch, and of a crasher, is bounded to a hundred executions. Its default of a minute
  an input outlasts the lane and leaves a target with seeds of a few KiB all but unfuzzed.
- **A fuzz run is bounded in memory.** It runs `TEST_GO_FUZZ_WORKERS` workers, four by
  default or the machine's processors when it has fewer, under `limen guard`, which ends any
  process of the run that holds more than `TEST_GO_FUZZ_MEMORY` MiB, 2048 by default
  ([the bounds on a fuzz run](./testing.md#the-bounds-on-a-fuzz-run)).
- **A passing test's output is hidden twice**, by `go test` without `-v` and by gotestsum's
  format. `GOTESTSUM_FORMAT=standard-verbose just do test go` shows it.

## A test module

Tests that need a dependency the library must not have live in a module of their own,
`internal/<name>/go.mod`: a conformance suite judged with another project's generated
types, a differential test against the upstream a fork replaces. What only the tests import
then stays out of the library's `go.mod`, where every consumer would inherit it as a
version floor and as `go.sum` lines. The tests lose nothing: they are black-box already, a
`package <name>_test` that imports the library by its path.

- **Where.** `internal/<name>/`, one level, any name, as many as a repository needs. The
  lanes find it by its place, as they find `cmd/<name>/go.mod`: nothing declares it, so
  nothing can forget to, and a suite that no lane enters is a suite that never runs.
  Under `internal/`, no other module can import it.
- **It never names its parent.** No `require` of the parent, no `replace`
  ([no replace, ever](./dependencies-go.md#no-replace-ever)): the tests are of this tree,
  and a requirement would name a published version. Alone, the module does not build, which
  is the truth about it.
- **A workspace, written at run time.** Every lane runs the module's commands under a
  `go.work` of the root and the module that it writes into `.build/work/<name>/`: nothing
  committed says where a module is built from. A project recipe that builds in the module
  (a test binary run as root, say) depends on `do::test::go::_go-work` and sets
  `GOWORK="$LIMEN_BUILD/work/<name>/go.work"`, and never writes a workspace of its own.
- **Tidy, the parent aside.** `go mod tidy` does not read a workspace: run plainly in the
  module, it adds the parent at whatever version is published. The module's `go.mod` and
  `go.sum` are what tidy writes with the parent supplied from the tree, less the parent;
  `just do lint go mod` holds them to that and `just do fix go mod` writes it, so a plain
  tidy, a person's or Renovate's, is repaired by the fix. Renovate's is a plain one on every
  Go module bump, and nobody is there to run the fix: on its branches the checksum workflow
  does, and commits the two files
  ([files derived from a pin](./tooling.md#files-derived-from-a-pin-converge)).
- **Every lane enters it.** `lint go` (golangci-lint on the module's own rendered
  configuration, vet, tidiness, licenses, NilAway), `fix go`, the vulnerability scan, and
  `test go`: `unit`, `race` and `fuzz` run the root, then each test module; a fuzz target's
  corpus is beside its package, in the test module.
- **One coverage figure.** `cover` measures the root module by every test there is of it:
  its own run, and each test module's run with the root's packages as what is measured.
  `TEST_GO_COVER_MIN` gates the two together, so moving a suite into a test module moves
  no figure.
- **The parent is another module to the formatter.** gci groups the parent's import with
  the owner's other modules, not as the local module: `just do fix go` regroups a file
  moved from the root.

## The shape of the rules in Go

- **The second process is the test binary**, started again in a child mode
  ([below](#the-second-process-in-detail)).
- **A service is a local stand-in.** An `httptest.Server` plays the remote and records what
  the code sent; the test reads what arrived, not what the client logged.
- **A drop-in runs beside its original.** Each call of the wrapper and of its namesake, on
  the same filesystem state, compared on the error's kind and text, what was read, what is
  on disk and its mode.
- **The truth is exact.** `math/big` for a parser's arithmetic; `float64` accumulation for
  float32 lanes, with a budget of one float32 ulp per term on the sum of the terms'
  magnitudes.
- **A skip names the capability.** `t.Skip` only for what the host cannot do: no
  pseudo-terminal in the sandbox, no `SIGTERM` on Windows, no race detector on
  windows/arm64. The message says which.
- **The mutation score, by hand.** Single-point mutants (an operator swapped, a condition
  negated, an integer literal incremented, `break` and `continue` exchanged) are applied one
  at a time to the package's files, and each suite is run with `go test -run` against every
  mutant. The result is killed over total per suite, with the survivors listed and read.
  Before and after; a test file is removed only on it. No lane carries it yet
  ([measuring a mutation score](./testing.md#measuring-a-mutation-score)).

### The second process, in detail

`TestMain` reads an environment variable and, when it is set, runs a child mode instead of
the suite: hold a lock, grow the index, install a signal handler, exit with a code. The
parent starts `os.Args[0]` with that variable.

The shape needs no shell, so the Windows legs run it. It also tests a startup
precondition's panic
([boundaries](./boundaries-go.md#a-precondition-the-program-must-meet-at-startup-panics-when-missed)).

What it takes to get right:

- **The parent synchronises on something observable**, a readiness line on the child's
  stdout or a file's existence, never a sleep.
- **A dying holder is killed at the moment the contract is about.** The parent kills the
  child then, and skips, saying so, when the kill landed too late to show what the test is
  for.
- **A long operation runs inside a bounded wait**, so a hang fails the test instead of
  stalling CI.
- **A handle is closed only after the operation returned.** A `Close` under a spinning
  `Get` unmaps the word it spins on.
- **A peer that must wait through another's recovery is a goroutine on a second handle**,
  checked after the main assertions. A lock protocol tested from one handle never exercises
  the waiter.
- **A "live PID that is not me" is the parent's**, `os.Getppid()`, never 1, whose start
  time another user cannot read on linux.
