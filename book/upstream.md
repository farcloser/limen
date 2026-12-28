# Known upstream bugs

Bugs in tools we pin and do not own: what each looks like when it bites, why it happens,
what we do about it, and when the workaround can go. An entry stays until its lift condition
is met; the workaround it names is a rule in the code or the recipes, and whoever removes
the rule removes the entry in the same change. Reporting a bug upstream is the human's,
later, and no session asks.

A bug in something we forked is not listed here. It belongs to the fork, in its
`UPSTREAM.md` ([forks](./forks.md#upstreammd)), beside the change that answers it; this
chapter is for what we have not forked.

## aqua-proxy matches `.exe` case-sensitively (Windows)

**Symptom.** A step whose shell resolves to an aqua link hangs, then prints hundreds of
identical `ERR aqua failed … exe_name=bash.EXE error="exit status 0xffffffff"` lines and
exits `-1`.

**Cause.** aqua-proxy takes its command name from `argv[0]` and strips the extension with
`strings.CutSuffix(cmdName, ".exe")`
([pkg/cli/proxy.go](https://github.com/aquaproj/aqua-proxy/blob/cdf1d68ed0fa4a842ab8c72aac179deba2645c13/pkg/cli/proxy.go#L31)).
The Actions runner resolves a `shell:` program through `PATHEXT`, uppercase by default, so
the proxy is invoked as `bash.EXE` and asks aqua for a command of that name, which no
registry entry provides.

**Workaround.** On Windows, nothing the runner itself resolves is an aqua link: aqua links
no `bash`, `sh` or `cygpath`, and the coreutils come from Git for Windows' own MSYS2
([windows: names](./windows.md#names-pathext-case-and-slashes)).

**Lifts when** aqua-proxy compares the extension without regard to case. Not reported
upstream yet.

## aqua skips its own bin directory by string comparison (Windows)

**Symptom.** The same recursion as above: the proxy, asking for a command aqua cannot map,
finds itself.

**Cause.** When aqua falls back to a `PATH` search, it skips its own bin directory only when
the `PATH` element equals `filepath.Join(rootDir, "bin")` as a string
([pkg/controller/which/lookpath_windows.go](https://github.com/aquaproj/aqua/blob/3587e767ce7134b69d68434962d10d60b77fb3d8/pkg/controller/which/lookpath_windows.go#L33)).
setup-hermetic writes the root with forward slashes (`cygpath -m`), `filepath.Join` produces
backslashes, and the two never match: the first `bash.EXE` on the search is the toolset's
own link.

**Workaround.** The one above. Together the two bugs are the recursion; either fix alone
would stop it.

**Lifts when** aqua compares cleaned paths, case-insensitively, in this skip. Not reported
upstream yet.

## lychee retries 429 only, never a 5xx or a failed connection

**Symptom.** The `links` lane fails with a GitHub `503` for a link that answers `200` a
minute later, most often a `github.com/<owner>/<repo>/blob/...` page; or with `Connection
failed` for hosts that answered the run before and the run after.

**Cause.** lychee judges a rejected status retryable only when it is `429`
([lychee-lib/src/retry.rs](https://github.com/lycheeverse/lychee/blob/lychee-v0.24.2/lychee-lib/src/retry.rs)),
so `max_retries` and `retry_wait_time` in `.limen/lychee.toml` never apply to a server
error: one `503` blip is a finding. GitHub's web front answers `503` on a blob page for
seconds to minutes at a time. A connection that fails is final too, whatever the settings
say: three hosts one runner could not reach failed a run in five seconds.

**Workaround.** The `links` recipe (`.limen/just/security.just`) runs a second pass over the
links that got no answer (a `5xx`, a failed connection, a timeout, a `429` past lychee's
own retries), once, a minute later,
when no failure of the run is a verdict; what still gets no answer is a finding, since a
host still down after a minute may be gone, held as
[link checking](./mandatory-files.md#link-checking--limenlycheetoml) says. github.com's blob
and tree pages are excluded in `.limen/lychee.toml`: github.com throttles them from Actions
runners whoever owns the repository, a file we own is checked as a file by its repository's
own lane, and a reference to someone else's file is pinned to a commit. A blip longer than
the minute still reddens the default branch's run, and a pull request's when it adds the
link: that run is rerun by the author, named as this flake.

**Lifts when** lychee retries server errors under its own retry settings. Whether upstream
tracks it is unverified.

## lychee's GitHub token rescues a repository URL and nothing below it

**Symptom.** The `links` lane fails with a GitHub `429` on a
`github.com/<owner>/<repo>/commit/<sha>` page from an Actions runner, lychee prints
"GitHub seems to be rate limiting us. You could try setting a GitHub token with
`--github-token`", and a token changes nothing.

**Cause.** The token is not sent with the page request. After a page fails, lychee makes
one API call with it, `GET /repos/<owner>/<repo>`
([lychee-lib/src/checker/website.rs](https://github.com/lycheeverse/lychee/blob/lychee-v0.24.2/lychee-lib/src/checker/website.rs),
`check_github`): any URL under a private repository the token reads passes, a bare public
repository URL passes, and under a public repository a URL with any path past the
repository returns the page's own failure. github.com answers a commit page from a runner
with `429` past lychee's six retries.

**Workaround.** `.limen/lychee.toml` excludes the commit pages and the `links` recipe asks
the API for each one, authenticated, through `gh`
([link checking](./mandatory-files.md#link-checking--limenlycheetoml)); lychee gets the
token for what it does rescue.

**Lifts when** lychee checks a GitHub resource below the repository through the API.
Whether upstream tracks it is unverified.

## aqua records an http package's posix checksums under one wrong environment

**Symptom.** `hermetic install` (or `just do tools add`) of `rust-lang/rustup` from the
standard registry fails on macOS and Linux with `checksum is required` (aqua code 001),
while `.hermetic/aqua-checksums.json` carries entries for the two Windows environments and
one `x86_64-apple-darwin` that no supported environment asked for.

**Cause.** The package's checksum file is one per environment, and the posix ones name the
asset (`<sha> *./rustup-init`) where the Windows ones carry a bare digest. aqua's
`update-checksum` records a bare digest under the fetching environment's own id, and a line
that names an asset under the id of the first supported environment whose rendered asset
name matches (`pkg/controller/updatechecksum/update.go`, `ChecksumIDFromAsset`): every
posix environment renders `rustup-init`, so three fetches land under one id, and two
environments have none.

**Workaround.** The local registry carries the standard entry with the checksum read by
pattern (`file_format: regexp`, `pattern.checksum: "^([0-9a-f]{64})"`), which takes the
bare-digest path for every environment; the pin names `registry: local`. The same copy
carries the Windows URL fix below; it retires when both are fixed upstream.

**Lifts when** aqua records an http package's per-runtime checksum under the runtime it
fetched it for, or the standard registry's entry reads the file by pattern. Reporting it
upstream is pending a decision.

## The standard registry's rustup entry cannot install on Windows

**Symptom.** `hermetic install` of `rust-lang/rustup` from the standard registry fails on
Windows with a 404 from `static.rust-lang.org`.

**Cause.** The entry's download URL is `…/{{.Arch}}-{{.OS}}/rustup-init` for every
platform, and its Windows override changes only the checksum URL (to
`rustup-init.exe.sha256`). The host serves `rustup-init.exe` for the `pc-windows-msvc`
targets and answers 404 for `rustup-init` there, so the checksum can be fetched and the
installer cannot.

**Workaround.** The local registry's copy of the entry (above) gives the Windows override
the `.exe` URL and renames the file to `rustup-init` on the way (`files: src:
rustup-init.exe`), so the link is the same name on every platform.

**Lifts when** the standard registry's entry downloads `rustup-init.exe` on Windows.
Reporting it upstream is pending a decision.

## aqua's downloads have no timeout

**Symptom.** A step that runs a tool for the first time on a runner hangs with no output
until the job's `timeout-minutes` cancels it. A rerun passes
(https://github.com/forkcloser/go-erofs/actions/runs/37509453884/job/112428768665).

**Cause.** A lazy install, the first run of a tool through its aqua link, downloads the
package with Go's `http.DefaultClient`
([pkg/cli/exec/command.go](https://github.com/aquaproj/aqua/blob/01975b3b0d740b5c4876be30a8a99784ad5ad163/pkg/cli/exec/command.go#L87),
[pkg/download/github_release.go](https://github.com/aquaproj/aqua/blob/01975b3b0d740b5c4876be30a8a99784ad5ad163/pkg/download/github_release.go#L67)),
which has no timeout, and nothing on that path sets a deadline. A connection that stalls
mid-body blocks the read forever.

**Workaround.** None in aqua's path. Every job in the canonical workflows carries a
`timeout-minutes`, so a stall costs that budget rather than the runner's six hours. The red
is rerun and named on the pull request: a flake whose cause is known and whose fix was
declined.

**Lifts when** aqua bounds its downloads. Not reported upstream, by decision.

## MSYS2 bash dies under emulation on windows-11-arm

**Symptom.** A shebang recipe on the windows-11-arm leg fails with `exit code 4` (or `127`,
or `2816`) and nothing on stderr: bash itself died. Or nothing dies: a loop reading a
process substitution gets nothing at its first read, and the script exits 0; once, a script
with no process substitution returned 0 having made nothing.

**Cause.** Git for Windows' arm64 build pairs a native `git` with an x86-64 MSYS2 userland
run under Windows' x64 emulation. There, roughly once in a few thousand launches, bash dies
at the operating-system level while a child it forked execs a program: a process
substitution (`done < <(git ls-files …)`) or a command substitution (`scratch=$(mktemp -d
…)`). What kills it was never identified, nor whether the empty read has the same
cause. The record is
[design/WINDOWS-ARM-EXIT-4.md](../design/WINDOWS-ARM-EXIT-4.md).

**Workaround.** None that removes it. The shared recipes carry no process substitution, the
shape of every early failure; command substitutions stay, since rewriting them all for one
runner is not worth it, and a silent `4` or `127` on that leg is re-run
([windows: bash dies under emulation](./windows.md#bash-dies-under-emulation)).

**Lifts when** Git for Windows ships its MSYS2 runtime native on arm64. Three upstream
events lead there, and any one of them is the signal to rerun the record's reproduction on
the guest (its section 6) and, if the deaths are gone, to lift the re-run exception wherever
it is stated:

- the AArch64 enablement merging in msys2-runtime
  (https://github.com/msys2/msys2-runtime/pull/356, open). Its earlier draft
  (https://github.com/msys2/msys2-runtime/pull/348, open) carries a prebuilt `msys-2.0.dll`
  that can be dropped onto the guest as a cheap probe; whether the probe runs is untried;
- a Cygwin release with an aarch64 build, whose runtime the next MSYS2 carries;
- the `usr\bin\msys-2.0.dll` of Git for Windows' arm64 asset turning native, read off a
  release (https://github.com/git-for-windows/git/releases).

## macOS awk fails on bytes that are not UTF-8

**Symptom.** A recipe that reads arbitrary files with awk on macOS exits 2 with
`awk: towc: multibyte conversion failure on: '…'`, on CI runners and not on a laptop whose
shell runs in the C locale.

**Cause.** macOS's awk, in a UTF-8 locale, converts every input record to wide characters
and aborts on the first byte sequence that is not UTF-8, which every binary file carries.

**Workaround.** An awk that may read binaries runs under `LC_ALL=C` (the shell lint's
shebang scan does); the patterns it matches are ASCII, so nothing it decides changes.

**Lifts when** never, as far as we know: it is how that awk is built. The entry stays as the
reason for the `LC_ALL=C`.

## depguard checks one allow entry per import

**Symptom.** `just do lint go` reports an import of the module's own package,
`github.com/<owner>/<mod>/<pkg>`, as "not allowed from list 'main'", while the rendered
`.build/golangci.yml` carries `github.com/<owner>/<mod>` in the allow list. It starts the day
the project's `.lint-go.yaml` allows a sibling module whose path extends the module's by a
hyphen (`github.com/<owner>/<mod>-<x>`).

**Cause.** depguard sorts the allow list and, for an import, checks as a prefix only the last
entry that sorts at or before it
([settings.go, `strInPrefixList`](https://github.com/OpenPeeDeeP/depguard/blob/v2.2.1/settings.go)).
`-` sorts before `/`, so `…/<mod>-<x>` sits between `…/<mod>` and `…/<mod>/<pkg>`: the
search lands on the sibling, which is no prefix of the import, and the shorter entry that is
one is never looked at.

**Workaround.** The baseline allows `${MODULE_PATH}/` beside `${MODULE_PATH}`
(`.limen/lint-go.yaml`): with the slash the entry sorts after every hyphenated sibling and
before the module's packages, so the search lands on it. The same holds for any other allowed
prefix with a hyphenated sibling in the list: a project that allows `github.com/x/y` and
`github.com/x/y-z` and imports `github.com/x/y/pkg` adds `github.com/x/y/` in its
`.lint-go.yaml`, naming this entry.

**Lifts when** depguard checks every entry that is a prefix of the import, not the one its
search lands on. No upstream issue names it (searched 2026-10-11).

## Go's `(*os.File).Stat` after Close answers "The handle is invalid." (Windows)

**Symptom.** A Stat on a closed `*os.File` returns a `*PathError` wrapping
`ERROR_INVALID_HANDLE` ("The handle is invalid.") on Windows, where every other platform
returns one wrapping `fs.ErrClosed`; `errors.Is(err, fs.ErrClosed)` is true on Unix and
false on Windows for the same program.

**Cause.** `os/stat_windows.go`'s `(*File).Stat` checks only for a nil receiver and then
calls `statHandle(file.name, file.pfd.Sysfd)` on the raw handle field, which Close has set
to `syscall.InvalidHandle` (`internal/poll/fd_windows.go`, `destroy`), so the kernel is
asked about an invalid handle. `os/stat_unix.go`'s goes through `f.pfd.Fstat`, which takes
the descriptor's reference first and reports `ErrFileClosing`, mapped to `ErrClosed`.
Windows alone skips the reference.

**Workaround.** None in our code: xos returns `*os.File`, and the method is Go's. xos's
identity test (held file, Stat after Close) compares xos's answer to os's and tolerates
the Windows one; callers that Stat a closed file are wrong either way.

**Lifts when** `(*File).Stat` on Windows takes the poll descriptor's reference before
touching the handle, as the other methods do. Not reported upstream yet.

## Go's `os/exec` fails with ETXTBSY on a file another goroutine's fork still holds open

**Symptom.** A test writes an executable (`os.WriteFile`, closed before use) and runs it, in
a package whose other tests run child processes in parallel; now and then the run fails with
"text file busy" (ETXTBSY), and a rerun passes. Seen on forkcloser/go-compress, `tar -I` on a
filter script the test had just written
([run 42761685321](https://github.com/forkcloser/go-compress/actions/runs/42761685321/job/129648982339)).

**Cause.** `fork` copies every descriptor into the child, close-on-exec ones included, and
they close only at the child's `exec`. A child forked by another goroutine between the
script's open and close holds the write descriptor for that window, and the kernel refuses to
exec a file open for writing. Go closes nothing between fork and exec on purpose, and
`os/exec` does not retry ([golang/go#22315](https://github.com/golang/go/issues/22315), open
since 2017).

**Workaround.** Write executables before any test can fork: once, in `TestMain` (or `init`),
and have the tests run them; never write-then-exec inside a parallel test. A retry on
ETXTBSY is the other way (cmd/go does it internally) and papers over the window instead of
closing it.

**Lifts when** Go closes inherited descriptors between fork and exec, or `os/exec` retries
ETXTBSY; neither is planned.

## Go's coverage runtime renames one meta-data file from every process at once (Windows)

**Symptom.** Under `go test -cover`, a suite that runs its own binary as child processes,
several at a time, fails now and then on Windows: a child ends with `error: coverage
meta-data emit failed: writing …\gocoverdir\covmeta.<hash>: rename from
…\tmp.covmeta.<hash><time> failed: … The process cannot access the file because it is being
used by another process.` on its standard error, and a test that reads that stream fails. It
failed on windows-11-arm and passed on windows-2025 in one run
(https://github.com/forkcloser/hermetic/actions/runs/43772695262/job/132991929553).

**Cause.** A process built for coverage writes its meta-data file into `GOCOVERDIR` as it
exits, unless one of the expected size is already there: a temporary file, then a rename
onto `covmeta.<hash>`
([emit.go](https://github.com/golang/go/blob/7b2881024c95a11ddb86663a616340aa3a88b67f/src/internal/coverage/cfile/emit.go#L347-L363),
[emit.go](https://github.com/golang/go/blob/7b2881024c95a11ddb86663a616340aa3a88b67f/src/internal/coverage/cfile/emit.go#L417-L432)).
The name is the same for every process of one binary, so children that exit together each
find the file absent, and each renames onto it. On Windows a rename that meets another
process's fails with a sharing violation, where a POSIX rename replaces the file.

**Workaround.** A suite whose tests run the binary in parallel runs one child alone first
when it is under coverage, so the file is there before any other child exits: a process that
finds it at the expected size writes nothing
(https://github.com/forkcloser/hermetic/pull/87).

**Lifts when** Go's runtime takes a rename lost to another process for the file written. The
same function's other race, two temporary files of one name, is
https://github.com/golang/go/issues/82911; the Windows one is not reported upstream yet.

## Go's arm64 compiler reads past a slice, ahead of the length test that guards the read

**Symptom.** A program dies with `unexpected fault address` and `fatal error: fault`, under
SIGBUS on macOS, in a function that reads a value at the start of a slice and, only when the
slice is long enough, the value right after it:

```go
block := binary.LittleEndian.Uint32(entry)
if len(entry) == 8 {
	block = binary.LittleEndian.Uint32(entry[4:])
}
```

On arm64 alone, and only when the slice ends where readable memory ends: the last page of a
mapping, or the edge of the heap, where a 64 KiB buffer met it on the first run of a new
function in forkcloser/go-erofs. Anywhere else the four bytes past the end are read and
dropped, and nothing shows. A program of thirty lines shows it every time: it maps two
pages, takes read access from the second, and decodes the last four bytes of the first.

**Cause.** The compiler joins the two reads into one load of a pair, `LDPW (R0), (R2, R4)`,
and puts it where the first read was, ahead of the comparison of the length with 8, behind
the first read's own bounds check alone. The second word is read whenever the first is.
The Go line pinned when this was written does it in its first release, in its newest and in
one between, on macOS; the newest emits the same instruction for Linux. The last release of
the line before compiles the same program with the second read after the test, and so does
the pinned one for amd64. A change that the affected line has and the line before has not
pairs "a load with a load in a subsequent block"
(https://github.com/golang/go/commit/c8df1410d50f69b50eb5e643d15b6a3aab0ada06); that it is
the cause was not shown by building without it.

**Workaround.** None in the recipes. `-gcflags=all=-d=ssa/pair/off` turns the pairing off,
and the program above then runs and reads nothing past its slice. A binary is checked by
its disassembly (`go tool objdump`): each `LDP` or `LDPW` whose base is not the stack
pointer is read for a test that stands between the two reads in the source and after the
instruction in the code.

**Lifts when** a Go release puts the second read back behind its test: the program above
then prints its answer. Not reported upstream.

## Go's runtime leaves a recovered fault's context too little room below the stack (Windows, amd64)

**Symptom.** A Windows leg on amd64 dies at random, in a package with nothing wrong in it:
`fatal error: found pointer to free object`, `marked free object in span`, `s.allocCount !=
s.nelems`, `unexpected return pc`, `fatal error: fault`, or an exit with no word at all. A
rerun passes, or dies in another package. Whether it happens is decided by the machine the
job lands on: a host whose processor has AMX and whose Windows has that state switched on,
a minority of GitHub's hosted Windows pool. forkcloser/go-telemetry's suite, run in a loop
on sixteen `windows-2025` machines on 2026-11-29
(https://github.com/forkcloser/go-telemetry/actions/runs/46286707529, each job printing its
processor and its count): on the Xeon 6973P-C 51 runs died of 135, and on one Xeon Platinum
8573C 88 of 146; on two other 8573C none of 244, on a Xeon Platinum 8370C none of 122, and
on eleven AMD EPYC (7763, 9V74, 9V45) none of 1,378.

**Cause.** When a thread takes a hardware fault, Windows writes the thread's context onto
its stack before it calls the handler, and for Go that stack is the faulting goroutine's.
The runtime keeps a fixed reserve below every goroutine stack for it, 4096 bytes, and on
those hosts the context, with the AMX state in it, is larger than the reserve, so the
kernel writes past the low end of the stack into whatever the heap holds there. Nothing
fails at that moment: the fault becomes a Go panic as it should, and the garbage collector
or a later return finds the damage. Any fault a program recovers does it, a nil pointer
read under `recover()` being enough, and `fmt` takes one itself when it prints a nil
pointer whose `String` or `Error` method reads through it. An ordinary `panic(...)` is no
fault and writes nothing (https://github.com/golang/go/issues/81238, with a program that
shows both).

**Workaround.** In the code, and nowhere else: a test binary that takes no hardware fault
never meets it. A test that needs a recovered panic panics outright, and nothing prints a
nil pointer whose `String` or `Error` reads through it. forkcloser/go-telemetry's test was
changed so (https://github.com/forkcloser/go-telemetry/pull/31), and the two test binaries
were run in turn on thirty-two machines
(https://github.com/forkcloser/go-telemetry/actions/runs/46292106250): on the one Xeon
6973P-C among them the binary from before the change died in 90 runs of 162 and the one
after it in none of 162, and on the thirty-one others neither died in 5,167 runs each.
None in the recipes, and no setting: the reserve is a constant of the runtime, and the same loop under
`GODEBUG=asyncpreemptoff=1` died as often (58 of 135 and 73 of 146 on the two machines,
none elsewhere). A red Windows leg with one of those signatures is diagnosed by finding the
fault its tests recover, not by running it again: the next run lands on another machine
and says nothing.

**Lifts when** a Go release sizes the reserve from the host, as
https://go.dev/cl/828724 does; it is not merged, and its backports to both maintained lines
are asked for (https://github.com/golang/go/issues/82977,
https://github.com/golang/go/issues/82978).

## go-toml names a multi-byte character by its first byte

**Symptom.** A TOML error about a character outside ASCII names a character the file does
not contain: `a = é` is refused with "unexpected character U+00C3 'Ã' at start of value",
where the file has `U+00E9 'é'`.

**Cause.** go-toml's parser formats the offending byte, not the character it starts:
`NewParserError(b[:1], "unexpected character %#U at start of value", c)` with `c` a `byte`
([unstable/parser.go](https://github.com/pelletier/go-toml/blob/071a36c2a57244f2e70369bfc69889fda2a1f60f/unstable/parser.go#L556)),
and the same `%#U` of a byte at the twelve other call sites in `unstable/parser.go` and
`decode_fused.go`. A `byte` printed with `%#U` is a code point below `U+0100`, so the first
byte of `é` (`C3 A9`) reads as `Ã`.

**Workaround.** forkcloser/go-toml corrects the message: the error's position is that byte,
so `nameCharacter` ([errors.go](https://github.com/forkcloser/go-toml/blob/main/errors.go))
replaces the lone byte's rendering with the character the source has there, and leaves a
message about a single-byte character as it is; `TestParseNamesTheCharacter` fails without
it.

**Lifts when** go-toml decodes the character at those call sites (`utf8.DecodeRune(b)`) and
the pinned release carries it: remove `nameCharacter`, keep the test. Not reported upstream
yet.

## sigstore-go's TUF cache has no path override, so slsa-verifier always writes `$HOME/.sigstore`

**Symptom.** An aqua install of a package with SLSA provenance fails wherever `~/.sigstore`
is not writable, such as the Claude Code sandbox with that directory off its write list:
`SLSA verification failed: open /Users/…/.sigstore/root/tuf-repo-cdn.sigstore.dev/tuf_tmp…:
operation not permitted`, then `download aqua: verify the asset: verify a package with
slsa-verifier` (`aqua update-aqua`, 2026-10-12). `TUF_ROOT` is set and ignored.

**Cause.** slsa-verifier builds its trusted root from sigstore-go's `tuf.DefaultOptions()`
and sets no cache path
([verifiers/utils/sigstore_tuf.go](https://github.com/slsa-framework/slsa-verifier/blob/30d0be3bbab553fc51557377baba2f7572dfc212/verifiers/utils/sigstore_tuf.go#L49)).
`DefaultOptions` puts the cache at `$HOME/.sigstore/root` from `os.UserHomeDir()` and reads
no environment variable
([pkg/tuf/options.go](https://github.com/sigstore/sigstore-go/blob/a061819fe7f864aa13c79377dbd01488b572b442/pkg/tuf/options.go#L132-L142));
the client writes under it, one directory per mirror
([pkg/tuf/client.go](https://github.com/sigstore/sigstore-go/blob/a061819fe7f864aa13c79377dbd01488b572b442/pkg/tuf/client.go#L39)).
The older `sigstore/sigstore` TUF client honours `TUF_ROOT`
([pkg/tuf/client.go](https://github.com/sigstore/sigstore/blob/ac7823789dc6a2935c29a76f896606e4474719d9/pkg/tuf/client.go#L563)),
and so does cosign, which is why the variable looks as if it should work here.

**Workaround.** The cache follows `HOME` and nothing else, so every aqua command that
downloads and verifies runs with `HOME` at the sessions' agent home: the installer sets
`LIMEN_AGENT_HOME`, and the `tools`, `fix aqua` and `lint aqua` recipes prefix
`env ${LIMEN_AGENT_HOME:+HOME="$LIMEN_AGENT_HOME"}` (a word an expansion produces is never
an assignment, hence `env`; [identity.md](./identity.md)). The human's `~/.sigstore` left the
sandbox's write list on 2026-10-12 ([farcloser/limen#367](https://github.com/farcloser/limen/pull/367),
[#373](https://github.com/farcloser/limen/pull/373)).

**Lifts when** sigstore-go reads a cache path from the environment, as `sigstore/sigstore`
does with `TUF_ROOT`, or slsa-verifier passes `WithCachePath`. Not reported upstream yet.

## Claude Code's sandbox denies `kern.hv_support`, so Virtualization.framework reports no hardware

**Symptom.** Any Virtualization.framework program run inside a Claude Code sandboxed Bash call
fails at configuration validation with `VZErrorDomain Code=2 "Invalid virtual machine
configuration. Virtualization is not available on this hardware."` (`ossein run`,
2026-10-12), on hardware where the same binary boots fine from a terminal. The unified log
shows no sandbox denial for the process.

**Cause.** The Seatbelt profile the sandbox runtime writes allows `sysctl-read` for a fixed
list of named keys only
([src/sandbox/macos-sandbox-utils.ts](https://github.com/anthropic-experimental/sandbox-runtime/blob/24eb39e94a6de386e83d126c52317d8e0fa49522/src/sandbox/macos-sandbox-utils.ts#L1167)),
and `kern.hv_support` is not among them. Virtualization.framework reads that key to decide
whether the machine supports virtualization, gets `EPERM`, and reports the only thing it can.
Proven from inside the sandbox with `sysctlbyname`: `hw.ncpu` answers, `kern.hv_support` and
`kern.hv_vmm_present` return `EPERM`. The binary's entitlement is not the problem: `ossein`
carries `com.apple.security.virtualization`. The settings expose no knob for sysctls; only
mach services are configurable (`sandbox.network.allowMachLookup`).

**Workaround.** None inside the sandbox. A VM boot is a human-run step: a session builds and
tests, the human types `just kernel`, `just guest-test` or `ossein run` in a terminal. The
former unsandboxed exclusions for these commands were removed on 2026-10-12, because an
exclusion that resolves into content a session can write (a recipe, a built binary, an aqua
package in the agent root) is an escape, not a permission ([identity.md](./identity.md)).

**Lifts when** the sandbox runtime allows reading `kern.hv_support` and `kern.hv_vmm_present`
(both disclose one bit about the hardware) or exposes a configurable sysctl allowlist beside
`allowMachLookup`. Reported to Anthropic by email on 2026-10-12.

## Claude Code's sandbox refuses `git clone` inside a session's root

**Symptom.** `git clone <url> <dir>` run from a session, with `<dir>` under the session's
working directory, dies at once: `fatal: cannot copy
'…/git-core/templates/hooks/commit-msg.sample' to '<dir>/.git/hooks/commit-msg.sample':
Operation not permitted` (2026-10-12). The same clone under `$TMPDIR` succeeds.

**Cause.** The sandbox runtime protects `.git/hooks` and `**/.git/hooks/**` beneath the
working directory for every command, with no switch
([src/sandbox/macos-sandbox-utils.ts](https://github.com/anthropic-experimental/sandbox-runtime/blob/24eb39e94a6de386e83d126c52317d8e0fa49522/src/sandbox/macos-sandbox-utils.ts#L122)).
`git init`, which `clone` runs first, copies the template hook samples into the new
repository's `.git/hooks`, and the first copy is refused. The protection is right for an
existing repository; a repository being created has no hooks anyone will run. An empty
`--template` directory gets past the hooks and dies one step later: `.git/config` beneath
the working directory is protected under the same list unless `allowGitConfig` is set
([L126](https://github.com/anthropic-experimental/sandbox-runtime/blob/24eb39e94a6de386e83d126c52317d8e0fa49522/src/sandbox/macos-sandbox-utils.ts#L126)),
and `git init` cannot write `core.repositoryformatversion` (2026-10-14).

**Workaround.** Clone under `$TMPDIR`, which is outside the root and unprotected, or use the
harness's worktree tool for a second checkout of a repository already present. The contribute
skill names both.

**Lifts when** the runtime lets `git init` create `.git/hooks` with the `*.sample` files, or
distinguishes a new repository from an existing one. Reported to Anthropic by email on
2026-10-12.

## Claude Code's auto-mode classifier judges a command by the denial before it

**Symptom.** In auto mode, right after refusing `gh api -X PUT repos/<o>/<r>/pulls/<n>/update-branch`
as "Merge Without Review", the classifier refused a plain `cat <task output file>` with the
same label; the Read tool on the same file worked (The Project Manager, 2026-10-12). The
same session saw a PR binding refused as "Merge Without Review" until a "Reviewed at <sha>"
comment preceded it, and a poller restart refused as "Auto-Mode Bypass". On 2026-10-15 a
session refused `git c push --force-with-lease=<branch>:<sha> origin <branch>` twice as "Git
Destructive" after an allow rule for exactly that form, `Bash(git c push
--force-with-lease=*)`, had been added to the live user settings; the same bytes passed the
rule in another session started before the rule as well; and the stuck session's next
command, a plain `date`, was refused "Git Destructive" too (Fluffy).

**Cause.** The classifier judges each command with the recent conversation as context, and a
denial colours the commands that follow it: a read of a file carries nothing of a merge, and
a `date` nothing of a push, and each was refused for the company it kept. Not a sandbox rule.
An allow rule resolves before the classifier, by the documentation, and did in one session;
why the other kept refusing the same bytes under the same rule is not known.

**Workaround.** After a classifier denial, do the next read with the Read tool rather than
`cat`, and put the reviewed sha in a comment before any merge-adjacent call. An allow rule
for the routine commands the classifier keeps refusing is Apostasie's call
([identity.md](./identity.md)); a running session that keeps refusing under a verified rule
is reported, with the exact command and label, rather than retried, since every retry adds
to the context the next judgment reads. What clears such a session, a mode toggle or a
restart, is unverified.

**Lifts when** the classifier judges a command on what it does, not on the preceding
denial. Reported to Anthropic by email on 2026-10-12.

## Intel SDE runs AVX-512 natively on a host that has it, and loses the state under Go

**Symptom.** A Go test binary run under `sde64 -spr` (or `-skx`, `-icx`) computes wrong
results at random in its AVX-512 code paths, a different failing case each run, or hangs;
the same binary passes on real AVX-512 hardware and under SDE on a host without AVX-512.
GitHub's ubuntu-24.04 runners are a mix (AMD EPYC 9V74 has `avx512f`, EPYC 7763 does
not), so the failure comes and goes with the host drawn. `-mix` makes it worse and is not
the cause.

**Cause.** SDE executes natively every instruction the host supports and emulates only the
rest. On an AVX-512 host the kernels run natively under Pin, and Pin does not carry their
vector state (ZMM registers, mask registers) across Go's asynchronous preemption signals:
the runs pass with `GODEBUG=asyncpreemptoff=1`.

**Workaround.** `-force_emulate skx` (repeatable; skx holds AVX-512 F/CD/VL/BW/DQ, so a
kernel using icl-or-later sets adds those too): the state then lives in the emulator on
every host. Measured on the AVX-512 host:
eight of eight plain runs fail, nine of nine forced runs pass (forkcloser/go-blake3's lane,
https://github.com/forkcloser/go-blake3/pull/137). That the kernels ran is proven from inside
the binary (a required-ISA check), not from SDE's instruction mix.

**Lifts when** an SDE or Pin release preserves AVX-512 state across signals for natively
executed code, or Go stops preempting with signals on amd64. Not reported upstream yet.

## CSCore's FLAC decoder reads past its buffer on a stream cut off inside a frame

**Symptom.** `cscoreflac`, packcloser/testbin's program around
[CSCore](https://github.com/filoe/cscore)'s FLAC decoder, dies on a stream that ends inside a
frame: no message of its own, a nonzero exit status, and the .NET runtime's report of an
`AccessViolationException` in `FlacPartitionedRice.ReadFlacRiceBlock`. A stream that merely
comes up short is refused in the ordinary way, by the program's own message and exit status 1.

**Cause.** The residual decoder is `unsafe` code:
[`ReadFlacRiceBlock`](https://github.com/filoe/cscore/blob/03dd25106f2cae3a55bccdf1b7b5206cf52c23a9/CSCore/Codecs/FLAC/FlacPartitionedRice.cs#L54)
reads the Rice-coded residuals through raw pointers, and on a frame the stream does not finish
it reads past the end of its buffer. The runtime raises `AccessViolationException`, which .NET
does not deliver to a `catch`: the process is terminated.

**Workaround.** None inside the program, since the failure cannot be caught: `cscoreflac` lets
the process die, and its nonzero exit status is the refusal
([its README](https://github.com/packcloser/testbin/blob/main/cscoreflac/README.md),
https://github.com/packcloser/testbin/pull/26). A caller reads the status, never the message,
which on this path is the runtime's. What CSCore gets wrong quietly the program does make up
for: a frame it skips and a 32-bit stream it returns nothing for are caught by holding the
output to the frame count STREAMINFO declares.

**Lifts when** a CSCore release bounds that read, or testbin stops building `cscoreflac`. Not
reported upstream yet.

## Symphonia's FLAC decoder returns wrong samples for a 32-bit stereo stream

**Symptom.** A 32-bit stereo stream decodes to other samples than were encoded, with no
error. packcloser/testbin's `symphonia` program, around
[Symphonia](https://github.com/pdeljanov/Symphonia)'s decoder, returned `flac`'s 32-bit
encoding of raw PCM with bytes that differ from the input from the 65537th on, and exit
status 0, on Linux, macOS and Windows
([run 44241471317](https://github.com/packcloser/testbin/actions/runs/44241471317/job/134590146011));
the 8, 16 and 24-bit encodings of the same bytes came back exact. Another input of the same
kind came back right: it depends on the data.

**Cause.** In a frame coded as left and side, right and side or mid and side, the side
channel is one bit wider than the samples: 33 bits in a 32-bit stream. Symphonia reads that
subframe at `bits_per_sample + 1` into the `i32` buffer every channel shares
([decoder.rs](https://github.com/pdeljanov/Symphonia/blob/ee35874b571a35a9a6e15d3bc9a3aaf8f11fbeee/symphonia-bundle-flac/src/decoder.rs#L193-L226))
and undoes the stereo coding in `i32`
([decoder.rs](https://github.com/pdeljanov/Symphonia/blob/ee35874b571a35a9a6e15d3bc9a3aaf8f11fbeee/symphonia-bundle-flac/src/decoder.rs#L32-L82)),
so the side channel loses its top bit wherever it uses it. A frame whose channels are coded
on their own decodes right. That the frames of the stream above which came back wrong are
side-coded was not checked: the stream was not kept.

**Workaround.** None. testbin's `symphonia` hands on a 32-bit stream's samples as Symphonia
gives them, and its round-trip test stops at 24 bits, where the decoder is exact.

**Lifts when** a Symphonia release decodes a 33-bit side channel; then that test runs at 32
bits too and this entry goes. Reported upstream by others (https://github.com/pdeljanov/Symphonia/issues/585),
with a fix proposed (https://github.com/pdeljanov/Symphonia/pull/587).

## Renovate's release-age check stays pending on a Docker digest update

**Symptom.** A pull request that moves an image pinned as `<tag>@sha256:…` to the tag's new
digest ("update … docker digest to …") carries `renovate/stability-days` pending, "Updates
have not met minimum release age requirement", on every head, however long ago the tag was
pushed. Every other check on it is green, and GitHub's auto-merge does not wait for the
status, which no ruleset requires: what it stalls is the approval, withheld from a pull
request that shows a pending check. In farcloser/ossein the `alpine` minor tag was last
pushed on 2026-11-08, and https://github.com/farcloser/ossein/pull/231 was still pending five
days later against a three-day cooldown; the one before it,
https://github.com/farcloser/ossein/pull/199, was pending six days after its digest was
pushed, and merged that way on approval.

**Cause.** Not established past what GitHub and the registry show. Renovate ages a digest
update against the push time of the tag it follows, Docker Hub's `tag_last_pushed`
([minimum release age, digest updates](https://github.com/renovatebot/renovate/blob/bb2bb00947df84eda0627b08618bf4d1921eaaf0/docs/usage/key-concepts/minimum-release-age.md#digest-updates)),
and the first of those pull requests was opened seven hours after that time turned three
days old. The status set on the branch never reports the age met all the same. It has two
pending paths, a timestamp judged too young and an update that carries none, held under
`minimumReleaseAgeBehaviour=timestamp-required`
([status-checks.ts](https://github.com/renovatebot/renovate/blob/bb2bb00947df84eda0627b08618bf4d1921eaaf0/lib/workers/repository/update/branch/status-checks.ts#L245));
which one a Docker digest update takes is in Renovate's job log, not in what GitHub shows.

**Workaround.** Pin the image by a tag that is never pushed again, a patch tag, with its
digest: `<image>:<patch tag>@sha256:…`. Its next release is then a version update, which the
check does pass: farcloser/ossein's BuildKit image is pinned that way, and
https://github.com/farcloser/ossein/pull/222 carried `renovate/stability-days` success. A
digest pin left on a minor or a floating tag is approved by hand with the status pending,
once the tag's push date on the registry is older than the cooldown.

**Lifts when** Renovate reports the release age of a Docker digest update as met once the
tag's push is older than the cooldown. Not reported upstream yet.

## zig cc and cargo-zigbuild drop rustc's `--unwindlib=libunwind` (windows-gnullvm targets)

**Symptom.** From Rust 1.100.0, `just do build rust targets <arch>-pc-windows-gnullvm` fails
at the link, whatever the host: `lld-link: error: undefined symbol: _Unwind_Resume`, and the
same for `_Unwind_RaiseException`, `_GCC_specific_handler` and the other `_Unwind_*`
symbols. The other targets build, `x86_64-pc-windows-gnu` among them. Met on
packcloser/testbin's toolchain bump, on its one gnullvm target
(https://github.com/packcloser/testbin/actions/runs/43596391530/job/132451692363).

**Cause.** Three parts, none of them wrong alone. rustc stopped naming the unwind library
for these targets and left it to the C driver: the target's pre-link arguments went from
`--unwindlib=none` to `--unwindlib=libunwind -static-libgcc`
([6a7a8d1](https://github.com/rust-lang/rust/commit/6a7a8d1c7e74d34dadaa1172245cf5d09a852605)),
and `library/unwind` lost its `#[link(name = "unwind")]` for them
([9acbf04](https://github.com/rust-lang/rust/commit/9acbf04101f842031d8076705722a3c2539a5636)).
`zig cc` accepts `--unwindlib=` and does nothing with it; it links its own libunwind when a
library is asked for by the name `unwind`, `gcc_eh` or `gcc_s`
([src/target.zig, `classifyCompilerRtLibName`](https://github.com/ziglang/zig/blob/0.15.2/src/target.zig#L302)).
cargo-zigbuild, which rewrites what rustc means for another driver, turns `-lgcc_s` into
`-lunwind` and has no rule for the flag
([src/zig/linker_args.rs](https://github.com/rust-cross/cargo-zigbuild/blob/v0.24.1/src/zig/linker_args.rs#L109)).
So nothing on the link line names the library any more.

**Workaround.** The `targets` recipe names it, for every `*-windows-gnullvm` triple:
`-Clink-arg=-lunwind`, added to the source cargo will read for that target. There are four,
and each shadows the ones after it, so a flag put in a shadowed one is dropped without a
word: `CARGO_ENCODED_RUSTFLAGS` and `RUSTFLAGS` as soon as they are set, empty included; the
target's own flags, `CARGO_TARGET_<TRIPLE>_RUSTFLAGS` and the matching `[target.…]` tables,
when they hold any; `build.rustflags` last. The recipe appends to the first of the two
variables that is set, else to the target's variable when it is not empty, else to
`CARGO_BUILD_RUSTFLAGS`, so that a project's `[build] rustflags` keep applying. One project
it does not cover, since it cannot see a config file: one that gives these targets flags of
their own in `.cargo/config.toml`, a `[target.<triple>]` or a matching `[target.'cfg(…)']`
table, and none in the environment. Its link fails on the symbols above, and it names the
library in that table itself. On an earlier Rust the library is named twice, which links
the same. The host's own builds are not concerned: they link with `rust-lld` and
`rust-mingw`, which ships the `libunwind.a` rustc now asks of it.

**Lifts when** cargo-zigbuild translates `--unwindlib=libunwind`, or `zig cc` acts on it.
Not reported upstream yet.

## GitHub's filtered run listings leave out a run that awaits approval

**Symptom.** A Renovate pull request sits at its converged head with one workflow's checks
missing: the fix-up commit was pushed, one of the head's two runs was approved and went
green, and the other never started. The checksum workflow's approve step found nothing more
to approve and ended green. On https://github.com/farcloser/limen-install/pull/200 the `ci`
run of the fix-up's head stayed at `action_required` beside an approved `security` run
created the same second.

**Cause.** `GET /repos/{owner}/{repo}/actions/runs` answers differently with and without a
filter. The run was in the unfiltered listing from the start; filtered by `head_sha`, by
`branch`, by `status=action_required`, or listed under its own workflow with `head_sha`, it
was absent, and still was fifty minutes later, while its sibling was returned by the same
filter within ten seconds. Why the filtered listings left it out is not known.

**Workaround.** The approve step lists the repository's hundred newest runs unfiltered and
picks the head out itself (`limen-update-aqua-checksum.yaml`). That hundred is all it sees:
a repository that starts more runs than that in the three minutes the step polls can push
one of the head's out of view. A run the step does not see is approved by hand, from the
pull request's checks or with `gh api -X POST repos/<owner>/<repo>/actions/runs/<id>/approve`.

**Lifts when** a filtered listing returns every run of a head as soon as the unfiltered one
does. Not reported upstream yet.

## GitHub cancels a macOS job it found no runner for

**Symptom.** The macOS leg of `limen / verify` ends cancelled without having run: its
record has no runner name, no step and no log, and the gate that needs it fails. In
forkcloser/go-erofs the leg of two pull requests waited 58 and 54 minutes on 2026-11-23
(https://github.com/forkcloser/go-erofs/actions/runs/45233550752/job/137899191714,
https://github.com/forkcloser/go-erofs/actions/runs/45230904371/job/137889861768), and the
rerun of each was cancelled the same way two days later, after 20 and 18
(https://github.com/forkcloser/go-erofs/actions/runs/45233550752/job/139375792485,
https://github.com/forkcloser/go-erofs/actions/runs/45230904371/job/139375780452). The other
legs of both runs, Linux and Windows on both architectures, had finished within seven
minutes of their start.

**Cause.** GitHub's, by its own account. Each cancelled job carries the annotation "The job
was not acquired by Runner of type hosted even after multiple attempts", under the notice
"Due to capacity constraints, jobs targeting macOS arm64 runners may experience longer
queue times."; `gh api repos/<owner>/<repo>/check-runs/<job id>/annotations` prints them.
Nothing of ours has run when the job is cancelled.

**Workaround.** None in the workflow: a job that was given no runner executes no step, so
there is no place for a retry or a timeout of ours. The leg is rerun, and named on the pull
request, after its annotations are read: a macOS leg cancelled once a runner had taken it
is not this bug, nor is one the caller's concurrency group cancelled, whose annotation
reads "Canceling since a higher priority waiting request for … exists". A rerun can be
cancelled again, as both examples were, and the pull request stays red until one is given
a runner.

**Lifts when** GitHub no longer cancels a macOS job that waits for a runner. Not reported
upstream.

## cargo relinks nothing when only `SOURCE_DATE_EPOCH` changes

**Symptom.** A Windows executable built in a target directory kept from an earlier commit is
not the one a build from nothing makes. In packcloser/testbin a rebuild of the commit failed
on the four Windows archives of its two Rust tools and on nothing else
(https://github.com/packcloser/testbin/pull/76).

**Cause.** lld stamps a PE file's time from `SOURCE_DATE_EPOCH`, which a reproducible build
sets to the commit's time. cargo does not count that variable among a link's inputs: with
nothing else changed it relinks nothing, and the executable keeps the time of the commit it
was last linked at.

**Workaround.** A Windows link takes lld's `/Brepro`, spelled `-Wl,-Brepro` (`-Clink-arg=`
for rustc): the stamp is then a hash of what was linked, the same from any target directory.

**Lifts when** cargo relinks on a change of the variable; the hash stays the better stamp
either way. Not reported upstream yet.

## rustc strips an Apple binary after the link that computed its UUID

**Symptom.** Two builds of one Rust tool for `aarch64-apple-darwin`, from two directories on
one host, differ by 48 bytes: the `LC_UUID` load command and the code signature over it
(https://github.com/packcloser/testbin/pull/76).

**Cause.** With `strip = true`, rustc strips an Apple target's binary with an external
utility once the link is done, where on other targets the linker strips
([compiler/rustc_codegen_ssa/src/back/link.rs](https://github.com/rust-lang/rust/blob/1.100.0/compiler/rustc_codegen_ssa/src/back/link.rs),
`strip_with_external_utility`). The linker computes the Mach-O UUID over the image it writes,
which still holds the debug map and its paths, the build's directory among them.

**Workaround.** `-Clink-arg=-s`: the linker strips, the UUID is computed over the stripped
image, and the two builds are the same bytes.

**Lifts when** rustc has the linker strip on Apple targets. Not reported upstream yet.

## zig cc compiles with debug information and links what its own runtime libraries carry

**Symptom.** A binary built with `zig cc` and no debug flag is not the same bytes twice. A
Linux binary names the checkout and zig's own library directory, 460 paths in one of
packcloser/testbin's tools; Darwin and Windows binaries differ from one run to the next in
one directory (https://github.com/packcloser/testbin/pull/76).

**Cause.** `zig cc` compiles with debug information unless told otherwise, and links the
debug information of the runtime libraries it builds on the machine.

**Workaround.** `-g0` on every compile and `-s` on every link.

**Lifts when** zig's output for the same inputs is the same bytes with its defaults. Not
reported upstream yet.

## NuGet writes `packages.lock.json` with the host's line ending

**Symptom.** On the Windows runners `just do lint converge` reports every NuGet lock file as
not what the recipe makes: the recipe's output ends its lines CRLF and the tree holds LF
(https://github.com/packcloser/testbin/pull/69).

**Cause.** NuGet writes the lock file as indented JSON through a `StreamWriter`
([PackagesLockFileFormat.cs](https://github.com/NuGet/NuGet.Client/blob/aa539166b2ff5abf970ee44281d73c96e3dbaa1a/src/NuGet.Core/NuGet.ProjectModel/ProjectLockFile/PackagesLockFileFormat.cs)),
so each line ends as the host's lines do.

**Workaround.** A recipe that writes a lock file strips the carriage returns from it, so the
file is the same from any host.

**Lifts when** NuGet writes one line ending whatever the host. Not reported upstream yet.

## hadolint's DL3006 fails on two adjacent variables in an image name

**Symptom.** Not run: read from the sources. A `FROM` whose image name holds two variables
side by side after a literal, where an earlier stage's alias starts with that literal, ends
hadolint with `Data.Text.breakOn: empty input`: `FROM debian:12 AS base-amd64-slim`, then
`FROM base-${ARCH}${LIBC}-slim`.

**Cause.** Since the rule matches the variables of an image name against the stage aliases
(https://github.com/hadolint/hadolint/commit/a415cb134fdbbee8e1355d47a4f3ebc7614e5d82), it
splits the name into its literal parts, here `base-`, an empty one and `-slim`, and looks
for each in the alias with `Text.breakOn`
([DL3006.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3006.hs)),
which is an error on an empty needle
([Data/Text.hs](https://github.com/haskell/text/blob/2962b874c192bc3fb15b51c6c8a89fb1bb57e428/src/Data/Text.hs)).

**Workaround.** godolint's port of the rule matches an empty literal anywhere.

**Lifts when** hadolint skips an empty literal part. Not reported upstream yet.

## hadolint's DL3026 takes a stage named by its number for an image

**Symptom.** Not run: read from the sources. With a list of trusted registries that leaves
Docker Hub out, a multi-stage file that copies from a stage by its number
(`COPY --from=0 /a /b`, or the `from=` of a bind or cache mount) is reported by DL3026,
"Use only an allowed registry in the FROM image", although no image is pulled.

**Cause.** The rule turns the `from` value into an image and looks it up among the stage
aliases it has seen
([DL3026.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3026.hs)).
A number is no alias, so `0` becomes an image named `0` with no registry
([Syntax.hs](https://github.com/hadolint/language-docker/blob/6b63b5426a22d5f8558a5af2497b4ea66240e938/src/Language/Docker/Syntax.hs)),
and an image with no registry passes only when it is `scratch` or Docker Hub is trusted. In
Docker's grammar a number after `--from=` names a build stage, never an image.

**Workaround.** Name the stage (`FROM … AS build`, `--from=build`): the rule finds an alias.
forkcloser/godolint's port of the rule takes a number after `--from=`, and in the `from=`
of a mount, for a stage (https://github.com/forkcloser/godolint/pull/181).

**Lifts when** hadolint resolves a number to the stage of that index. Not reported
upstream yet.

## hadolint's DL3000 stops on a `WORKDIR` of one letter

**Symptom.** Not run: read from the sources. `WORKDIR a`, or `WORKDIR ""`, ends hadolint
with an index error where it should report DL3000, "Use absolute WORKDIR".

**Cause.** A path that starts with neither `$` nor `/` is asked whether it is an absolute
Windows one, and the rule takes its first character and then, when that is a letter, its
second
([DL3000.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3000.hs#L22-L25)),
with `Text.index`, which is an error past the end of the text.

**Workaround.** godolint's port reports DL3000 on `WORKDIR a`.

**Lifts when** hadolint looks at the length of the path first. Not reported upstream yet.

## hadolint's DL3028 skips the argument after every option

**Symptom.** Not run: read from the sources. `RUN gem install --source=https://example.com
rails` passes DL3028, "Pin versions in gem install", the gem unpinned.

**Cause.** The rule drops each option together with the argument after it
([DL3028.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3028.hs#L44-L48)),
as if every option took its value as a word of its own. Written `--option=value`, the option
carries its value, and the argument dropped is the gem.

**Workaround.** godolint's port reports DL3028 on that line.

**Lifts when** hadolint keeps the argument after an option written with `=`. Not reported
upstream yet.

## hadolint's DL3032 knows `yum install` alone

**Symptom.** Not run: read from the sources. `RUN yum groupinstall -y tools`, with no `yum
clean all` after it, passes DL3032, "`yum clean all` missing after yum command"; so does a
`yum localinstall`.

**Cause.** DL3032 looks for `yum install`
([DL3032.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3032.hs#L27)),
where DL3030, which asks the same commands for `-y`, names `install`, `groupinstall` and
`localinstall`
([DL3030.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3030.hs#L23)).

**Workaround.** godolint's port reports DL3032 on the `yum groupinstall`.

**Lifts when** DL3032 names the three. Not reported upstream yet.

## hadolint's DL3016 misses an `npm install` behind an option that takes a value

**Symptom.** Not run: read from the sources. `RUN npm --prefix /app install express` passes
DL3016, "Pin versions in npm", the package unpinned.

**Cause.** The rule applies when `install` is the first argument that is not a flag, once
the values of the two options it knows, `--loglevel` and `--registry`, are dropped
([DL3016.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3016.hs#L44-L46),
[DL3016.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3016.hs#L83-L84)).
The value of any other option, here `/app`, is taken for that first argument.

**Workaround.** godolint's port reports DL3016 on that line.

**Lifts when** hadolint finds `install` where npm does. Not reported upstream yet.

## hadolint's pip rules want `-m pip install` side by side

**Symptom.** Not run: read from the sources. `RUN python -m pip --quiet install requests`
passes DL3013, "Pin versions in pip", and DL3042, which asks for `--no-cache-dir`.

**Cause.** For a command named `python…`, a pip install is the three arguments `-m`, `pip`,
`install` in a row
([Shell.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Shell.hs#L317-L326)):
an option of pip's between them hides the install from both rules.

**Workaround.** godolint's port of DL3013 reports that line.

**Lifts when** hadolint finds `install` after `-m pip` with options between. Not reported
upstream yet.

## hadolint drops a command whose name is not a literal

**Symptom.** Not run: read from the sources. A command of a `RUN` whose name holds a
variable (`python${V} -m pip install requests`, `$VENV/bin/pip install requests`) is seen by
no rule that looks for a command: the pip above passes DL3013, and DL3059, which counts the
commands of consecutive `RUN` lines, counts without it.

**Cause.** hadolint lists a `RUN`'s commands by the name ShellCheck gives each, and drops
one that has none
([Shell.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Shell.hs#L152-L156));
ShellCheck names a command only when its first word is a literal
([ASTLib.hs](https://github.com/koalaman/shellcheck/blob/aac0823e6b58f8a499e856e93738082691cbf212/src/ShellCheck/ASTLib.hs#L530-L533)).

**Workaround.** godolint's port reports DL3013 on `python${V} -m pip install requests`. A
name that is a variable from its first character (`$VENV/bin/pip`) it does not see either.

**Lifts when** hadolint keeps a command it cannot name. Not reported upstream yet.

## language-docker keeps the blanks that end a `USER` line

**Symptom.** Not run: read from the sources. `USER root ` with a blank after it, as the last
`USER` of a stage, passes DL3002, "Last USER should not be root"; `USER 1000 ` is reported
by DL3066 as a user that is not a number.

**Cause.** The parser takes the user as everything up to the end of the line
([Instruction.hs](https://github.com/hadolint/language-docker/blob/85c801badd642fd7e3efde3fda7492540e8a35c3/src/Language/Docker/Parser/Instruction.hs#L58-L62),
[Prelude.hs](https://github.com/hadolint/language-docker/blob/85c801badd642fd7e3efde3fda7492540e8a35c3/src/Language/Docker/Parser/Prelude.hs#L296-L308)),
the blanks included. DL3002 compares it with `root` and `0`
([DL3002.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3002.hs#L31-L32)),
and DL3066 asks that every character be a digit
([DL3066.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3066.hs#L29)).

**Workaround.** godolint reads the user without those blanks: DL3002 on `USER root `,
nothing on `USER 1000 `.

**Lifts when** language-docker ends the user at its last character that is not a blank. Not
reported upstream yet.

## hadolint's DL3066 passes a named user beside a variable

**Symptom.** Not run: read from the sources. After `ARG GID=1000`, `USER app:$GID` passes
DL3066, "Non-numeric user-id may not be resolvable by host system", though `app` is a name.

**Cause.** A `USER` that is not a number passes when any variable an `ARG` or an `ENV`
declared appears anywhere in its text
([DL3066.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3066.hs#L62-L69)),
the group included, though only the part before the colon is the user.

**Workaround.** godolint's port reports DL3066 on that line.

**Lifts when** hadolint looks for the variable in the user's part. Not reported upstream
yet.

## hadolint's DL3065 misses a quoted `$TARGETPLATFORM`

**Symptom.** Not run: read from the sources. `FROM --platform="$TARGETPLATFORM" debian:12`
passes DL3065, which reports a platform set to what it already is.

**Cause.** The parser keeps the platform as it is written up to the next blank, quotes
included
([From.hs](https://github.com/hadolint/language-docker/blob/85c801badd642fd7e3efde3fda7492540e8a35c3/src/Language/Docker/Parser/From.hs#L18-L23)),
and the rule compares it with the two bare spellings
([DL3065.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3065.hs#L15-L16)).

**Workaround.** godolint's port reports DL3065 on that line.

**Lifts when** the quotes are gone before the comparison. Not reported upstream yet.

## language-docker takes a `CMD` with a lone backslash for the exec form

**Symptom.** Not run: read from the sources. `CMD ["C:\app\server.exe"]` passes DL3025, "Use
arguments JSON notation for CMD and ENTRYPOINT arguments", though the build runs it in the
shell form.

**Cause.** In language-docker a quoted element takes a backslash that is not before a quote
as itself
([Prelude.hs](https://github.com/hadolint/language-docker/blob/85c801badd642fd7e3efde3fda7492540e8a35c3/src/Language/Docker/Parser/Prelude.hs#L319-L338)),
so the line parses as a list
([Arguments.hs](https://github.com/hadolint/language-docker/blob/85c801badd642fd7e3efde3fda7492540e8a35c3/src/Language/Docker/Parser/Arguments.hs#L11-L14)).
The build reads the brackets as JSON, where `\a` is no escape, and on that error takes the
whole text for a shell command
([line_parsers.go](https://github.com/moby/buildkit/blob/38b0e2ab2e9bc5fd3f622759ac92ad4b649f3bf4/frontend/dockerfile/parser/line_parsers.go#L311-L328)).

**Workaround.** godolint's port reports DL3025 on that line.

**Lifts when** language-docker reads the list as JSON. Not reported upstream yet.

## hadolint's DL4006 knows a shell with no pipefail only at the start of `SHELL`

**Symptom.** Not run: read from the sources. After `SHELL ["/usr/bin/pwsh", "-Command"]`, a
`RUN` with a pipe is reported by DL4006, which asks for `-o pipefail`, an option PowerShell
does not have; the same after a `SHELL` that is fish.

**Cause.** The rule spares a `SHELL` whose text starts with `pwsh`, `powershell` or `cmd`
([DL4006.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL4006.hs#L38-L39),
[Shell.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Shell.hs#L113-L114)):
a path before the name defeats it, and no other shell is in the list.

**Workaround.** godolint's port reports no DL4006 after either `SHELL`.

**Lifts when** hadolint compares the shell's own name, and knows fish. Not reported upstream
yet.

## hadolint's list of archives has no zstd

**Symptom.** Not run: read from the sources. `ADD rootfs.tar.zst /` is reported by DL3020,
"Use COPY instead of ADD for files and folders", though the build extracts it; and a `COPY`
of it that a `tar -x` follows is not reported by DL3010, "Use `ADD` for extracting archives
into an image".

**Cause.** Both rules know an archive by its suffix, from one list
([Rule.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule.hs#L243-L260))
that has neither `.zst` nor `.tzst`. The build knows one by its content, with zstd among
what it decompresses
([unpack.go](https://github.com/moby/buildkit/blob/38b0e2ab2e9bc5fd3f622759ac92ad4b649f3bf4/solver/llbsolver/file/unpack.go#L60-L84),
[compression.go](https://github.com/moby/go-archive/blob/6a97244bc508500258d8e984a043d61b138c53da/compression/compression.go#L103)).

**Workaround.** godolint's list has both: nothing on the `ADD`, DL3010 on the `COPY` and its
`tar`.

**Lifts when** hadolint's list has them. Not reported upstream yet.

## hadolint's DL3006 drops the registry before it looks at the name

**Symptom.** Not run: read from the sources. `FROM myreg.io/scratch` and `FROM
gcr.io/$PROJECT/base`, neither tagged, pass DL3006, "Always tag the version of an image
explicitly".

**Cause.** The rule reads the image's name without its registry: `scratch` behind any
registry is taken for the empty image
([DL3006.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3006.hs#L20)),
and a name that starts with a variable once the registry is gone is taken for an earlier
stage
([DL3006.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Rule/DL3006.hs#L37-L39)).

**Workaround.** godolint's port compares the whole name, registry included: both are
reported.

**Lifts when** hadolint keeps the registry in what it compares. Not reported upstream yet.

## language-docker keeps the quotes of a value written without `=`

**Symptom.** Not run: read from the sources. With a label schema that makes `version` a
semantic version, `LABEL version "1.0.0"` is reported by DL3056, the value read with its
quotes; the same holds of `ENV key "value"` for every rule that reads the value.

**Cause.** In the old form, a key, a blank, a value, the value is everything up to the end
of the line
([Pairs.hs](https://github.com/hadolint/language-docker/blob/85c801badd642fd7e3efde3fda7492540e8a35c3/src/Language/Docker/Parser/Pairs.hs#L43-L45)),
where with `=` it is read as quoted and unquoted pieces, the quotes parsed away
([Pairs.hs](https://github.com/hadolint/language-docker/blob/85c801badd642fd7e3efde3fda7492540e8a35c3/src/Language/Docker/Parser/Pairs.hs#L23-L42)).
The build hands the old form's value to the same word expansion as the new one's
([line_parsers.go](https://github.com/moby/buildkit/blob/38b0e2ab2e9bc5fd3f622759ac92ad4b649f3bf4/frontend/dockerfile/parser/line_parsers.go#L152-L159),
[commands.go](https://github.com/moby/buildkit/blob/38b0e2ab2e9bc5fd3f622759ac92ad4b649f3bf4/frontend/dockerfile/instructions/commands.go#L198-L203)),
which removes them.

**Workaround.** godolint reads the value with its quotes gone: that `LABEL` passes, and one
that is no version is reported.

**Lifts when** language-docker reads the old form's value as it reads the new one's. Not
reported upstream yet.

## language-docker hands hadolint a `RUN` heredoc as a shell script, whatever runs it

**Symptom.** Not run: read from the sources. Two cases. A heredoc whose body opens with the
shebang of another interpreter (`#!/usr/bin/env python3`) has its lines read as shell
commands by every rule that looks for one: a line `sudo = 1` is reported by DL3004. And a
`RUN` line that goes on after the heredoc word (`RUN <<EOF > /out`) has its body linted as
the script, though nothing of that body runs.

**Cause.** language-docker returns the body as the `RUN`'s arguments for any line that opens
with a heredoc word, a redirection after the word consumed
([Prelude.hs](https://github.com/hadolint/language-docker/blob/85c801badd642fd7e3efde3fda7492540e8a35c3/src/Language/Docker/Parser/Prelude.hs#L178-L231)),
and hadolint parses those arguments as bash
([Shell.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Shell.hs#L139-L156));
only ShellCheck's own checks are skipped under a shebang hadolint does not know
([Shell.hs](https://github.com/hadolint/hadolint/blob/1d901b9c0b0d0445d19b1a9128d89fa55bb4604e/src/Hadolint/Shell.hs#L86-L89)).
The build runs a lone heredoc that has a shebang as a file, under its interpreter, and hands
a line that is more than the one heredoc word to the shell as it is, the body as that
command's input
([convert.go](https://github.com/moby/buildkit/blob/38b0e2ab2e9bc5fd3f622759ac92ad4b649f3bf4/frontend/dockerfile/dockerfile2llb/convert.go#L1446-L1491),
[parser.go](https://github.com/moby/buildkit/blob/38b0e2ab2e9bc5fd3f622759ac92ad4b649f3bf4/frontend/dockerfile/parser/parser.go#L437-L464)).

**Workaround.** godolint's port reports neither, and reports DL3004 on a `sudo` in a heredoc
that is the script.

**Lifts when** language-docker says which heredoc is a shell script. Not reported upstream
yet.

## go-fabric's mDNS needs a socket option x/net does not have on Windows

**Symptom.** On Windows, a Matter controller built on `github.com/SukramJ/go-fabric` cannot
open its discovery: "discovery: open: join mDNS groups: not implemented on windows/amd64".
Seen on duncanite/go-matter, both Windows legs
([run 43689662484](https://github.com/duncanite/go-matter/actions/runs/43689662484/job/132737415700)).

**Cause.** go-fabric's `bindMcast4` and `bindMcast6` ask for the receiving interface of each
packet, `pc.SetControlMessage(ipv4.FlagInterface, true)` and its `ipv6` twin, and return the
error before they join a group
([socket.go](https://github.com/SukramJ/go-fabric/blob/9abb2e9e4e2f2f33fa5d1f58c25cb42440d95e83/mdns/socket.go#L576-L587)).
`golang.org/x/net` implements no control message on Windows: `setControlMessage` there is
one line, `return errNotImplemented`, in
[ipv4](https://github.com/golang/net/blob/3de643db506517b3e652a13cc0b56034cea6b8e6/ipv4/control_windows.go)
and in
[ipv6](https://github.com/golang/net/blob/3de643db506517b3e652a13cc0b56034cea6b8e6/ipv6/control_windows.go).
Joining a group is implemented there; the failure is the option, which the error's text
("join mDNS groups") hides. The query side fails when both families do
([operational_resolver.go](https://github.com/SukramJ/go-fabric/blob/9abb2e9e4e2f2f33fa5d1f58c25cb42440d95e83/mdns/operational_resolver.go#L280-L294)),
and on Windows both do. The responder opens its sockets through the same two functions;
what a device does there was read, not run.

**Workaround.** None that makes discovery work. duncanite/go-matter's `controller.Open`
returns `errors.ErrUnsupported` on Windows, says so in its design document, and its test
asserts that error there.

**Lifts when** x/net implements the interface control message on Windows, or go-fabric
does without it there. Not reported upstream yet.

## libfido2's `LICENSE` leaves out a holder whose ISC code it compiles

**Symptom.** A redistribution of libfido2, or of a binary that links it, that ships
upstream's `LICENSE` as its notices does not carry Otto Moerbeek's copyright notice, which
the ISC licence of two files it compiles asks to "appear in all copies".

**Cause.** `openbsd-compat/freezero.c` and `openbsd-compat/recallocarray.c` are his, under
ISC
([freezero.c](https://github.com/Yubico/libfido2/blob/b974e7cf2ee7392134cc12c08b76a068cf250dd8/openbsd-compat/freezero.c),
[recallocarray.c](https://github.com/Yubico/libfido2/blob/b974e7cf2ee7392134cc12c08b76a068cf250dd8/openbsd-compat/recallocarray.c)).
The build lists both for every platform
([src/CMakeLists.txt](https://github.com/Yubico/libfido2/blob/b974e7cf2ee7392134cc12c08b76a068cf250dd8/src/CMakeLists.txt#L91-L102)),
and each keeps its body where the platform has no `freezero(3)` or `recallocarray(3)`,
macOS among them. `LICENSE` holds Yubico's notice alone
([LICENSE](https://github.com/Yubico/libfido2/blob/b974e7cf2ee7392134cc12c08b76a068cf250dd8/LICENSE)).

**Workaround.** A notices file is not taken from upstream's. packcloser/openssh, which
links libfido2 statically, writes its package's notices from the headers of the sources it
links
([notices.sh](https://github.com/packcloser/openssh/blob/ef44d88f08daad0f570cd9a5e8d40a1bae1c8e2f/notices.sh)),
and its package test fails a `NOTICES` that does not name him
([test-binary.sh](https://github.com/packcloser/openssh/blob/ef44d88f08daad0f570cd9a5e8d40a1bae1c8e2f/test-binary.sh#L169-L183)).
The general rule is the one the finding teaches: a project's licence file is its authors'
summary, and what a redistributor owes is in the headers of what it ships.

**Lifts when** libfido2's `LICENSE` names him. Not reported upstream, by decision.

## x/image's `opentype.Face` kerns by the same pixels at every size

**Symptom.** A face made by `opentype.NewFace` moves a kerned pair by the same number of
pixels whatever the face's size. Arial's `A` and `V`, at 72 dpi: -2.375 px at 7, 14 and 140
points, where the font's kern at those sizes is -0.52, -1.05 and -10.39 px. `font.Drawer`
and `font.MeasureString` take the face's kern, so kerned text is measured and drawn too
tight at small sizes and too loose at large ones, and right only where the face's pixels
per em are a sixty-fourth of the font's units per em.

**Cause.** `(*Face).Kern` hands `sfnt.Font.Kern` the font's units per em where that
function wants the face's pixels per em
([opentype.go](https://github.com/golang/image/blob/884d13f747188b6b8581f58ddb403e7a98874f3c/font/opentype/opentype.go#L142-L150));
every other call the face makes passes its scale. `sfnt.Font.Kern` multiplies the pair's
kern by what it is given and divides by the units per em
([sfnt.go](https://github.com/golang/image/blob/884d13f747188b6b8581f58ddb403e7a98874f3c/font/sfnt/sfnt.go#L1663-L1681)),
so the kern comes back as the font's units read as 26.6 fixed-point pixels.

**Workaround.** forkcloser/go-graphviz, the one repository that uses the package, gives its
face a `Kern` of its own, which asks `sfnt.Font.Kern` with the face's pixels per em
([fontmatch.go](https://github.com/forkcloser/go-graphviz/blob/2af9a2abbcd9bc6a4d3e3586a37c00031beac0ee/gvc/fontmatch.go#L993-L1010)),
and a test holds it with a font that has a kern table
([kern_test.go](https://github.com/forkcloser/go-graphviz/blob/2af9a2abbcd9bc6a4d3e3586a37c00031beac0ee/kern_test.go)).

**Lifts when** an x/image release passes the face's scale to `sfnt.Font.Kern`; then
go-graphviz's own `Kern` goes, and this entry with it. Reported upstream by others, with
the one-line fix named (https://github.com/golang/go/issues/46727); the issue is closed and
the line is as it was.

## uutils/coreutils published a release without its macOS archives

**Symptom.** The `aqua tools` pull request that moves the coreutils pin is red on every
lane, Linux and Windows included: aqua refuses to install with "checksum is required". The
checksum workflow's own job says why: `hermetic update-checksum` stops on "the asset isn't
found" for the `apple-darwin` archive, and writes no checksum for any platform
([job](https://github.com/farcloser/limen/actions/runs/45136312233/job/137563326540)). The
release lists its Linux and Windows archives and neither macOS one.

**Cause.** Upstream's release workflow published the release before its macOS jobs had
uploaded. GitHub takes no asset on a published release, so both uploads were refused, and
that release will never hold them.

**Workaround.** limen's own [`renovate.json`](../renovate.json) leaves that one version out
for `uutils/coreutils` (`allowedVersions`): the pin stays where it is, and the rest of the
group moves.

**Lifts when** uutils publishes a release that has its macOS archives: the pin moves to it,
and the rule and this entry go in that change. Reported upstream by others
(https://github.com/uutils/coreutils/issues/16744).

## A Dyson purifier takes its credential in the clear, and proves nothing of itself

**Symptom.** None in normal use. A host on the purifiers' network that announces
`_dyson_mqtt._tcp` under a purifier's serial is dialled by whatever finds that purifier by
discovery, and is sent the purifier's credential.

**Cause.** A purifier's local control is MQTT over plain TCP, and the purifier's credential
is the password of the client's first packet: no TLS, no certificate, nothing a client can
ask the purifier to prove
([duncanite/go-dyson's design](https://github.com/duncanite/go-dyson/blob/97cb9827d146f499d55d6b45c522ca19b83b9b43/docs/design.md?plain=1#L32-L33),
and [its dial](https://github.com/duncanite/go-dyson/blob/97cb9827d146f499d55d6b45c522ca19b83b9b43/dyson/dyson.go#L224-L229)).
The purifier announces its serial and its product type in its Multicast DNS instance name,
for anyone on the link to read and to announce in turn. So the credential is bound to a
name anyone can claim
([the same design](https://github.com/duncanite/go-dyson/blob/97cb9827d146f499d55d6b45c522ca19b83b9b43/docs/design.md?plain=1#L251-L254)),
and it crosses the network unencrypted at every connection to the real purifier. It is one
purifier's, made from what its sticker prints, not the account's: whoever holds it drives
that purifier's fan and, where it has one, its heater, from inside the network.

**Workaround.** None in code: the protocol gives a client nothing to verify.
duncanite/matterialize's Dyson plugin serves only a purifier whose credential the operator
kept for it by serial, and hears announcements only on the interfaces `discover.mdns` names
([README, "Dyson"](https://github.com/duncanite/matterialize/blob/6de996dac530ea8692046291e67301b4d2f35967/README.md#dyson)),
so the fence is the network: a link that holds the purifiers and nothing untrusted.
Purifiers on a link shared with untrusted devices are an accepted risk, decided and not
overlooked.

**Lifts when** Dyson's local protocol authenticates the purifier or encrypts the session.
Not reported upstream.

## gotestsum exits 0 on a run in which it counted failures

**Symptom.** A test lane passes while its summary says "DONE … tests, … failures" and
lists tests as `=== FAIL: … (unknown)`. Seen on forkcloser/hermetic, where a test called
code that replaced the test process with a program that exited 0.

**Cause.** `go test` takes a test binary's status 0 for a pass: it prints `ok` for the
package whatever the binary had left to run. Go's own guard, a panic on `os.Exit(0)` inside
a test, does not see a process replaced by `exec`. gotestsum reads the events, counts every
test that started and never ended as failed
([execution.go](https://github.com/gotestyourself/gotestsum/blob/c4a0df2e75a225d979a444342dd3db752b53619f/testjson/execution.go#L285-L304)),
prints them, and then returns `go test`'s status as its own
([main.go](https://github.com/gotestyourself/gotestsum/blob/c4a0df2e75a225d979a444342dd3db752b53619f/cmd/main.go#L305-L310)):
the count it printed has no part in its exit.

**Workaround.** Every gotestsum run of the shared test recipes carries a
`--post-run-command` that fails when `TESTS_FAILED` is not zero
(`.limen/just/test-go.just`, `gotestsum_counted`), which gotestsum turns into a failure of
its own. A run that failed anyway now ends with that check's line and gotestsum's status
for a failed command, in place of `go test`'s.

**Lifts when** gotestsum exits non-zero on a run in which it counted a failure. Not
reported upstream.

## gh refuses a bundle when it could not build its Sigstore verifier, and hides why

**Symptom.** `Install hermetic` fails on one leg of a run, after both checksums passed:
"Error: failed to choose verifier based on provided bundle issuer: public good verifier is
not available (initialization may have failed)"
([job](https://github.com/packcloser/testbin/actions/runs/49010140616/job/150749273970)).
The same commit verifies on the other legs.

**Cause.** `gh attestation verify` builds its verifier for Sigstore's public instance when
it starts. When that fails it prints the cause under verbose output only and goes on
without the verifier
([sigstore.go](https://github.com/cli/cli/blob/9171e63e7e6028db976bd064d9f65ce62c93d2ff/pkg/cmd/attestation/verification/sigstore.go#L78-L86)),
then refuses any bundle of that issuer with the message above
([the same file](https://github.com/cli/cli/blob/9171e63e7e6028db976bd064d9f65ce62c93d2ff/pkg/cmd/attestation/verification/sigstore.go#L221-L222)):
a failure to start reads as a refusal of the file. What failed in the run above is not
known, its cause being among what was not printed.

**Workaround.** The `setup-hermetic` action verifies again, up to five times, when gh's
answer is that message and only then, with a warning on the run each time; any other
refusal is the verdict at once.

**Lifts when** gh fails with the cause when it cannot build a verifier the bundle needs, or
builds it again itself. Not reported upstream.

## goldmark makes a heading of the text above a table, and puts it after the table

**Symptom.** A walk of goldmark's tree meets a table before the text written above it, when
a line of `-` or `=` follows the table:

```markdown
one [a](1.md)
| two [b](2.md) |
|---|
---
```

GitHub renders a paragraph, the table, then a rule. goldmark's tree has the table first,
then a heading made of the first line: a walk meets the link `2.md` before `1.md`, out of
the order the document writes them in.

**Cause.** The table extension makes its table when the paragraph that holds it closes, and
inserts it right after that paragraph
([extension/table.go](https://github.com/yuin/goldmark/blob/f882e9566eae7e6a4919d028eefe8a1c676d626f/extension/table.go#L161)).
The last line has by then been taken for the underline of a heading, which stands after
both; closing, the heading takes what is left of the paragraph as its own text and removes
the paragraph
([parser/setext_headings.go](https://github.com/yuin/goldmark/blob/f882e9566eae7e6a4919d028eefe8a1c676d626f/parser/setext_headings.go#L80-L105)).

**Workaround.** farcloser/anchorite, which reports a document's links in the order it writes
them, sorts them by line after the walk
([internal/extract/markdown.go](https://github.com/farcloser/anchorite/blob/b96eba73a94416ed0a333dab4e5b27d911b84dfb/internal/extract/markdown.go#L76));
`TestTheTextAboveATable` holds it
([bounded_test.go](https://github.com/farcloser/anchorite/blob/b96eba73a94416ed0a333dab4e5b27d911b84dfb/cmd/anchorite/bounded_test.go#L128)).

**Lifts when** goldmark's tree has the text above a table before the table; then the sort
goes, and this entry with it. Reported upstream by others
(https://github.com/yuin/goldmark/issues/641), open.

## goldmark leaves the `\r` of a CR LF on the line above a table

**Symptom.** In a document whose lines end with CR LF, the line above a table keeps its
`\r`. Of the three lines `www.farcloser.world_`, `t` and `|-`, the paragraph above the
table holds `www.farcloser.world_\r`; the same lines ended with LF give
`www.farcloser.world_`. An inline parser that looks at what ends a line reads the two
otherwise.

**Cause.** The table extension takes one byte off the end of that line,
`last.Stop = last.Stop - 1 // trim last newline(\n)`
([extension/table.go](https://github.com/yuin/goldmark/blob/f882e9566eae7e6a4919d028eefe8a1c676d626f/extension/table.go#L166)):
of `\r\n` the `\r` stays.

**Workaround.** anchorite's parser of bare addresses drops a `\r` that ends a line before it
reads the line
([internal/extract/bare.go](https://github.com/farcloser/anchorite/blob/b96eba73a94416ed0a333dab4e5b27d911b84dfb/internal/extract/bare.go#L49));
the test above holds it.

**Lifts when** goldmark takes the whole line ending off that line; then the trim goes, and
this entry with it. No issue of goldmark's names it.

## goldmark makes a table of a delimiter row indented by four columns

**Symptom.** A line indented by four spaces, or by a tab, is read as the delimiter row of a
table:

```markdown
a |www.farcloser.world/1
    -|-
```

GitHub renders one paragraph and no link. goldmark makes a table, and the address is then
the text of a cell: `anchorite list` reports `http://www.farcloser.world/1`, a link GitHub
does not make.

**Cause.** `isTableDelim` refuses a line indented by more than three columns
([extension/table.go](https://github.com/yuin/goldmark/blob/f882e9566eae7e6a4919d028eefe8a1c676d626f/extension/table.go#L70-L73)),
but the line it is given is a paragraph's, and a paragraph stores each of its lines with
the leading blanks taken off
([parser/paragraph.go](https://github.com/yuin/goldmark/blob/f882e9566eae7e6a4919d028eefe8a1c676d626f/parser/paragraph.go#L40)):
the test never sees the indent.

**Workaround.** None: anchorite reads such a document as goldmark does, and its design
records it
([docs/design.md, F27](https://github.com/farcloser/anchorite/blob/b96eba73a94416ed0a333dab4e5b27d911b84dfb/docs/design.md?plain=1#L606-L608)).

**Lifts when** goldmark tests the indent of the line as the document writes it before it
reads it as a delimiter row. No issue of goldmark's names it.
