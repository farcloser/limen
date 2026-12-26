# Testing

**A test is there to fail on the day the code stops keeping a promise.** A suite is good
when that failure is certain, and a green run is worth exactly that certainty.

Tests do not make a package good. A package is judged on its usefulness, its design and its
correctness first; its tests prove what those decided. Tests are also where discipline
slips: a weak test and a strong one look alike for as long as both pass.

So a package's tests are held to five outcomes:

1. **The promise is written down.** The contract is stated once, from the sources that
   define it, where a reader finds it without reading the code.
2. **A broken promise fails a test, and nothing else does.** Every test can be failed by a
   defect in this package. None fails by chance, and none can be failed only by the
   platform.
3. **The code pays nothing for its tests.** A test stands where a consumer stands, and
   production code has no seam that exists for a test.
4. **What is not tested is named.** A gap that is written down is a known risk; a gap under
   a green run is a false statement.
5. **A failing test harms nothing.** A suite can go red on any machine, on purpose, and
   leave that machine as it was.

This chapter holds for every language:

- [What a test is for](#what-a-test-is-for) gives the reasons.
- [What a package's tests establish](#what-a-packages-tests-establish) is the work.
- [When a test goes](#when-a-test-goes) and [flakes](#flakes) keep a suite honest.
- [Where the tests run](#where-the-tests-run) and [reporting](#reporting) are the practice.
- [The details](#details) hold the mechanisms, for whoever builds one.

The Go form, with the files, the lint and the lanes, is [testing — Go](./testing-go.md).
The reviewer's side is [reviewing code](./review.md); a fork's baseline and differential
checks are in [forks](./forks.md).

A rule is followed by the case that set it, where there is one, marked **Example**.

## What a test is for

### A test holds the code to its contract, never to itself

The contract comes from the sources that define it: the specification, the man page, the
platform's documentation, the package's own docs, the consumers' needs. It is written down
before the code is read. A table read off the code enshrines the code's bugs and passes by
construction; a rule taken from a source is one the code either meets or does not. Writing
the contract down is where the bugs are found.

The same reasoning decides who writes it. A tester who has read the implementation writes
it down again as tests, bugs included, however the prompt is worded. So the contract's
author, human or agent, works from the documented intent and the public surface alone:
`go doc -all`, every `--help`, the design notes. For an agent that is a worktree holding
nothing else, started under a sandbox profile that denies reading the rest. The profile is
the enforcement, and a session without one has only discipline: independence is structural
or it is not there.

> **Example.** Stating the contracts of one library's packages found seven bugs in a week,
> each a rule the code did not meet once the rule was written:
> [mycophonic/primordium#138](https://github.com/mycophonic/primordium/pull/138),
> [#139](https://github.com/mycophonic/primordium/pull/139),
> [#140](https://github.com/mycophonic/primordium/pull/140),
> [#143](https://github.com/mycophonic/primordium/pull/143),
> [#146](https://github.com/mycophonic/primordium/pull/146),
> [#147](https://github.com/mycophonic/primordium/pull/147),
> [#153](https://github.com/mycophonic/primordium/pull/153).

### A test is black-box, never bought with indirection

A test reaches what a consumer reaches: no private state, and no interface, function field
or other seam in production code whose only purpose is a test's fake. An interface is
defined by a real client ([principles](./principles.md)). A seam opened for a test is
design no consumer asked for, and it stays in the code that ships.

When the path is not reachable from outside, the question is how the test rig is modelled,
never whether to open the code.

A format the package documents is part of its contract. A test may write it, at the
documented offsets, to plant the state a case needs; it may not read an unexported layout.

> **Example.** A contract across processes needs a second holder, and the rig supplies it:
> the test binary, started again in a child mode
> ([mycophonic/primordium#205](https://github.com/mycophonic/primordium/pull/205)). The
> same shape made the Windows legs run tests they had never run
> ([mycophonic/primordium#200](https://github.com/mycophonic/primordium/pull/200)).

### A test earns its place by a change that would fail it

The change is one to the package. A test that checks what the standard library or the
runtime guarantees cannot fail short of a change to them: it reads as coverage of the thing
beside it, covers none of it, and rots.

The same holds for a change under review: a test that passes before and after proves
nothing about it ([reading the change](./review.md#reading-the-change)).

> **Example.** A package of sentinels and no logic carried 215 lines of tests only the
> standard library could fail, and two of its own lists missed a sentinel
> ([mycophonic/primordium#160](https://github.com/mycophonic/primordium/pull/160)).

### A property no test can observe gets no test

A fake that asserts a mock was called proves only that the code calls itself.

Less is unobservable than it first seems. A crash is observable: the nearest testable
neighbour of a power loss is a process killed inside the window the test is about, and the
test owns that process.

Only what no process boundary reaches goes untested, a torn sector or the kernel refusing a
call. Correctness there is by construction and by reading, and the gap is named. Injecting
such a fault is a separate, larger rig
([fault injection below the process](#fault-injection-below-the-process)).

> **Example.** Recovery under live peers is tested with a child killed between the journal
> write and the end of the grow
> ([mycophonic/primordium#212](https://github.com/mycophonic/primordium/pull/212),
> [#214](https://github.com/mycophonic/primordium/pull/214)).

### A test is safe to fail

A test fails the day the code breaks, and under a mutation run it fails on purpose, mutant
after mutant. What it then does must be harmless.

A test of a refusal that stands in front of a command with an effect on the machine (a
service booted out, a key deleted, a file removed outside the test's own directory) is
built so that the command cannot take effect when the refusal does not hold. It runs behind
a boundary the test owns: a child process with a home of its own, a stand-in first on
`PATH`, a temporary directory.

Where the only such boundary would be a seam opened in the code, the test is not written
and the gap is named.

> **Example.** The test of an installer's refusal of a relative path met that refusal
> broken, under a mutation run, and went on to run `launchctl bootout` on the user's own
> agent. Only the sandbox, which denies `launchctl`, stopped it. The test was not restored
> and the gap is named
> ([forkcloser/taciturn#98](https://github.com/forkcloser/taciturn/issues/98)).

### A number is measured, never chased

A percentage is not a contract. A gate on coverage pushes tests toward touching lines
rather than establishing properties, which is the opposite of what this chapter asks of a
test. A dashboard is an account and its upkeep for a number nobody acts on.

So coverage is measured, never managed. The lane prints the number. There is no fleet-wide
minimum and no coverage dashboard, hosted or published; the only floor is one a project
sets for itself ([where the tests run](#where-the-tests-run)).

A mutation score is held the same way: it pins what a suite catches, and never grades the
suite ([when a test goes](#when-a-test-goes)).

> **Example.** The coverage rule was decided once, after a fork's inherited coveralls step,
> never registered, came out.

## What a package's tests establish

The full pass, by default. Each item is done, or named as skipped with its reason; "done"
with an unnamed gap is not done.

### 1. The contract, stated once

Written from the documented intent and the consumers' needs, then checked against the
sources, each rule cited. It covers every exported behaviour, and every error class a
caller can act on.

> **Example.** A contract test found a deadlock: a reporter wrapping slog's built-in handler
> recursed through the log package
> ([mycophonic/primordium#201](https://github.com/mycophonic/primordium/pull/201)).

### 2. Every edge within a bound

- For each class the contract names: its boundary, one step past it and a member between.
- Every option combination.
- Sizes around every buffer and block boundary; zero, one, the largest.
- Every platform branch.
- For a stateful package, every sequence of calls up to a small length, held to a model
  after each ([the model of a stateful package](#the-model-of-a-stateful-package)).

The bound makes the check exhaustive; the contract keeps it small.

A pure function is not a state machine. It gets properties over its input and a
differential corpus against the reference it follows.

> **Example.** Formats × sizes across every block edge: the cut at the trailer found a
> decoder accepting a truncated stream as complete
> ([mycophonic/primordium#189](https://github.com/mycophonic/primordium/pull/189)).
>
> **Example.** A stateful wrapper held to a model: every sequence of up to four calls over
> three holders
> ([mycophonic/primordium#145](https://github.com/mycophonic/primordium/pull/145)).

### 3. Past the bound, fuzzed

Wherever there is an input space: bytes, names, text. The oracle is the contract: refused
or accepted, never a panic, and what is accepted round-trips. A crasher is kept as a
regression case.

> **Example.** A function is fuzzed over its input space even where every branch was
> already pinned
> ([mycophonic/primordium#186](https://github.com/mycophonic/primordium/pull/186)).

### 4. The test runs where the contract holds

- A promise across processes is tested with a real second process.
- A promise across platforms is tested on every leg the package claims.
- A promise about a service is tested with a local stand-in that records what arrived.
- A boundary runs for real on the leg with the tightest limit, where skipping it tests
  nothing.
- A bound on time is a contract rule like any other. "The first call after open returns
  within a limit" is how a lock left held is caught, since nothing else observes it from
  outside.

A test skips only for a capability the host lacks, never for a limit the host has, and says
which.

> **Example.** A cross-process contract was tested with the test binary as the other
> holder. Its 255-character key found a lock sidecar name too long for Windows
> ([mycophonic/primordium#205](https://github.com/mycophonic/primordium/pull/205),
> [#206](https://github.com/mycophonic/primordium/pull/206)).

### 5. A drop-in is checked beside the original

Call for call, on the same state: what the caller saw and what was left behind must match,
on every platform.

Where upstream ships a reference implementation, the fork's output over a corpus is
compared with it ([forks](./forks.md)). A generated artifact is built twice and compared
byte for byte.

> **Example.** A drop-in for `os` is held to `os`, call for call
> ([mycophonic/primordium#151](https://github.com/mycophonic/primordium/pull/151)).

### 6. The oracle is exact

A truth computed in the code's own arithmetic is the code again. An exact result comes from
a wider type, and a tolerance is derived from the arithmetic, never picked.

> **Example.** A scalar float32 loop held up as the truth was itself off at length 59. The
> SIMD lanes are measured against a float64 truth with a budget in ulps
> ([mycophonic/primordium#191](https://github.com/mycophonic/primordium/pull/191)).

### 7. A resource test asserts zero growth

Over enough rounds that one unit a round would show.

> **Example.** A page of slack hid 49 bytes per instance for weeks ([forks](./forks.md), the
> pitfalls table).

### 8. Speed is guarded where the package exists for it

A benchmark is kept beside the tests, on the shape the real consumer runs. It is read for
the regression a green test cannot show, and run before and after a change to the hot path.

A change that makes one shape faster is measured on the shapes beside it too, against the
base: a structure kept to spare one shape a walk is paid for by the shapes that never made
the walk.

A buffer size or a pool is chosen by that measurement, never by reflex.

> **Example.** A list kept to spare a walk of the tree took the removal of 16,000 linked
> files from 1.27 s to 3 ms. It was measured on the four shapes beside it, where taking a
> name out of the list would have cost the square of the names
> ([forkcloser/go-erofs#298](https://github.com/forkcloser/go-erofs/pull/298)).
>
> **Example.** A buffer sized by a benchmark: 32 KiB to 4 MiB within noise, 16 MiB slower,
> a pool no effect
> ([mycophonic/primordium#213](https://github.com/mycophonic/primordium/pull/213)).

## When a test goes

A test leaves on evidence that nothing is lost with it.

- **A suite is replaced under a mutation score.** Single-point mutants of the package (a
  flipped comparison, a dropped negation, an off-by-one, a deleted statement, an error made
  nil) are each run against both suites. The old suite goes when the new one catches every
  mutant the old one did, and an example stays when it catches what a property cannot. The
  score pins; it never grades.
- **A survivor is read by where it sits.** In a log field, a message string or a branch arm
  that does what the other does, it is equivalent and left. In a comparison, a bound or an
  error path, it is a missing edge in the walk, added before the old suite goes.
- **A test only the platform can fail goes.** A package that is a set of sentinels and no
  logic needs no test file; the coverage gate is on the module, not the package.

How a score is measured, and when it is believed, is in
[measuring a mutation score](#measuring-a-mutation-score).

> **Example.** A path validator held to each platform's documented rules, bounded and
> fuzzed, caught 281 of 305 mutants, every one the hand tables caught
> ([mycophonic/primordium#141](https://github.com/mycophonic/primordium/pull/141)).
>
> **Example.** A 1,789-line port of Go's own `os` tests was retired under the score: no
> mutant was caught by the port alone
> ([mycophonic/primordium#165](https://github.com/mycophonic/primordium/pull/165)).

## Flakes

**A flake is fixed when it is noticed.** A test that fails and then passes on a rerun is a
bug that came with its reproducer; the rerun found it and did not fix it.

The usual cause is a sleep standing in for synchronisation. A test waits on something
observable (a readiness line, a file's existence, a channel) inside a bounded wait, so a
hang fails the test instead of stalling CI.

The exceptions are the documented declined fixes
([coding agents as contributors](./agents.md), [known upstream bugs](./upstream.md)).

## Where the tests run

| What | Where | Its verdict |
|---|---|---|
| Unit, race, coverage | `just test`, the project's aggregate, on every CI leg | Fails the gate; coverage only under a floor the project set |
| Fuzzing | CI's own job, on one leg; not in the aggregate | Fails the gate, like a failing test |
| Benchmarks and profiles | `perf`, by hand, never in CI | None: reports that judge nothing |
| The mutation score | By hand; no lane yet | None: its numbers go in the pull request |

- **`just test` is the project's aggregate**, named in the root `.justfile`, and what CI runs
  on every leg ([the shared recipes](./recipes.md)). It names the unit, race and coverage
  lanes, every project alike: a race detector nobody runs finds nothing, and a coverage gate
  some repositories skip is not a gate.
- **A generated input is declared as `_test-prepare`.** The race and fuzz lanes call the
  shared recipes directly (`just do test go race`), not the aggregate. So a compile that
  needs a generated input (an embedded build product, codegen) declares it as
  `_test-prepare` in the root `.justfile`: every shared Go test recipe runs it first when it
  exists, and a project without it is unchanged.
- **The coverage lane prints the number.** A project that wants a floor sets its own
  (`TEST_GO_COVER_MIN`, in its `.justfile`), and the shared CI lane has no gate beyond what
  the project set ([a number is measured, never chased](#a-number-is-measured-never-chased)).
- **Fuzzing is CI's own job**, with the corpus cached between runs, feeding the gate like a
  failing test ([github](./github.md#fuzz)). A run is bounded in memory as it is in time:
  the lane counts its workers and runs under a guard that ends any process of the run past a
  limit ([the bounds on a fuzz run](#the-bounds-on-a-fuzz-run)).
- **The race detector runs on the host's C toolchain**, by a named exception: a diagnostic
  is never shipped, so a compiler difference there changes what a test finds, never what a
  consumer runs.

## Reporting

A test pass is reported as the eight items of
[what a package's tests establish](#what-a-packages-tests-establish): each with its evidence
(the file, the lane, the score, the command that ran) or skipped with its reason. On a pull
request that is the 🧪 section
([the shape of a pull request](./agents.md#the-shape-of-a-pull-request)).

## Details

Mechanisms behind the rules above. Each is read when the rule that points to it is being
built.

### The model of a stateful package

For a small stateful package, the model a sequence of calls is held to is plain Go.

A subsystem with concurrency, partial failure or time in its state may hold its model as an
executable specification; the toolchain pins one specification language. Then:

- the specification's simulator generates the sequences, and its state is the oracle;
- a driver maps each action to a call on the public surface and compares, nothing more;
- the cases come from the simulator, not from taste.

A specification is kept per subsystem, where a bug would cost a day to diagnose. A package
without one is a recorded choice, not a gap. For a pure function it is ceremony.

Every variable such a model holds is a projection of what an operator can read, a `status`
or `inspect` output. A variable with no projection is the model over-specifying internals,
or a command the product lacks. Both are findings, and neither is answered with a test-only
hook.

### Fault injection below the process

What no process boundary reaches needs a rig of its own. On Linux that rig sits at the
syscall boundary or below it: a Go binary built without cgo makes raw syscalls and reads
the clock from the vDSO, so `LD_PRELOAD`, libfaketime and libfiu touch nothing in it.

What works:

- **Filesystem faults:** syscall interposition, `strace --inject` or a seccomp user
  notification.
- **The rest:** the kernel's own fault-injection framework, `dm-flakey` and `tc netem`,
  inside a VM the project boots.
- **Time** is the hard case. A time namespace offsets only the monotonic clocks, in the
  vDSO as in the syscall, and the wall clock it cannot touch. A wall-clock fault needs the
  VM.

### The bounds on a fuzz run

A fuzz run is bounded in memory as it is in time. The fuzzer starts a worker process a core
and bounds none of them, and a target allocates what its input tells it to: a run left to
itself takes the machine's memory, and several at once all of it, long before a deadline
fires. So the lane counts its workers and runs under a guard that ends any process of the
run past a limit, the coordinator as well as a worker.

- **The guard asks a process to quit before it kills it.** A worker that exits leaves its
  input behind as a finding, with its goroutines' stacks; the fuzzer keeps nothing of a
  worker that was killed. The stacks say what was allocating, unless that goroutine was
  running on another thread than the one that took the signal, for which Go prints "stack
  unavailable".
- **A run whose output goes to a file writes to a pipe, and the guard to the file.** Go
  writes a traceback a few bytes at a time, and to a file on a busy disk that outlasts,
  many times over, the moment a process is given to answer.
- **The limit is what a process settles under**, not a ceiling on its last burst: the guard
  reads the processes on each tick.
- **The limit is a process's**, so a run's ceiling is the limit times the workers and the
  coordinator.
- **Where a platform gives the guard nothing to read, nothing is fuzzed there.**
- **A lane that plants defects** and runs the suite on each is held to the same two bounds.

The Go lane's settings are in [testing — Go](./testing-go.md#the-lanes).

### Measuring a mutation score

The score has no lane yet. It is run by hand with a single-point mutant harness, before and
after, and its numbers go in the pull request.

- **A score belongs to a commit.** It is written with the commit it was measured on, and is
  measured again, never carried, once the code or a test changes.
- **A mutant is one only when the program built from it differs.** A survivor is believed
  after that is shown, as any negative result is after its positive control
  ([verify live](./review.md#verify-live-never-from-memory)). The diff of the mutated tree
  shows that the edit was made; it does not show that the edit reached the binary.
- **A mutant planted to prove that a test sees a defect** is checked by the figures the test
  prints under it.

> **Example.** A score of 0.893, measured on a tree whose tests were then cut, stayed in the
> record while `main` stood at 0.798
> ([forkcloser/taciturn#98](https://github.com/forkcloser/taciturn/issues/98)).
>
> **Example.** A `sed` pattern that BSD `sed` does not know changed nothing, and the mutant
> it never made survived.
>
> **Example.** A leak planted as a `malloc` whose result nothing reads is removed by the
> compiler, under a diff that reads right.
