# Rust

The Rust lanes (`just do lint rust`, `just do fix rust`, `just do test rust`, `just do build
rust`) run cargo from a toolchain the repository pins in two halves, and never from the
machine's.

## cargo is pinned through rustup, never ambient

cargo is not brew: brew is the subject under test and substitutes for nothing, which is why
it alone is captured from the ambient PATH. A rustup-managed cargo in `~/.cargo/bin` is
exactly the machine tool the hermetic PATH exists to hide, and, unlike brew, it has a pin
story. The toolchain is pinned in two halves:

- **rustup itself through the toolset.** `rust-lang/rustup` is fetched from the project's
  own static host: the sourcing ladder's rung 2 without the signature, since rustup
  publishes none for the installer, so its entry says which protection it gives up, and
  why, and a bump is verified by hand like every other pin with no signature. The entry
  lives in the Rust repository's own `.hermetic/hermetic.toml` (`just do tools add`), not in
  the baseline: no other repository pays for it. What it provides is `rustup-init`.
- **The toolchain through `rust-toolchain.toml`.** rustup reads it from the working tree, so
  the channel and components are a committed, reviewed file, the same shape as `go.mod`'s
  `go` line, and rustup verifies what it downloads against the release manifest. The
  `channel` is an exact version, never a channel name (`stable` moves under the build);
  `components` names `clippy` and `rustfmt`, which the lint lanes run; `targets` names every
  target the repository cross-builds, so each `rust-std` is fetched and verified the same
  way; `profile` is `minimal`. A lane refuses to run without the file.

On Windows the host triple is the GNU one, `x86_64-pc-windows-gnu` and
`aarch64-pc-windows-gnullvm`, set on rustup by the lane: rustup's own default there is the
msvc triple, whose host builds (build scripts, proc-macros, the tests `cargo test` runs) link
through the runner image's Visual Studio, which nothing pins. The GNU hosts link with the
toolchain's own `rust-mingw` component, its linker and C runtime, so the pinned toolchain
is the whole build on both legs and no runner-image tool and no zig is in a host build. On
x64 that is rustc's default for the triple; on arm64 the gnullvm host's default linker is a
MinGW clang it expects on PATH and does not ship, and rustc does not fall back to its own,
so the lane names `rust-lld` in cargo's linker variable for that target, which links with
`rust-mingw`'s runtime (rustc's platform-support page for the windows-gnullvm targets). The
cross builds link through zig either way, the host's own triple included: there that
variable goes to cargo's `[host]` table for the build scripts and leaves the target, since
cargo-zigbuild sets a target's linker only where none is set, and a product linked by
`rust-lld` on one host and by zig on the others is not one product.

On macOS and Linux a host build, the binaries of `build rust` included, links through the
host's C compiler, which nothing pins
([the execution environment](./recipes.md#the-execution-environment-is-hermetic), the host's
C compiler). On Linux that is `cc`, rustc's default, which the baseline names among the
host's programs as one a host may lack. On macOS the lane names the linker itself, in
cargo's linker variable for the host triple: the clang `CC` points at, the selected developer
directory's own. rustc's default there is the `cc` of `PATH`, which the sealed `PATH` does
not have, and which on the host is the `/usr/bin` shim `CC` is there to avoid. The cross
builds treat that variable as they do on Windows.

## What a lane does

Every Rust lane starts the same way (`rust_env` in `.limen/just/lib.just`). rustup's and
cargo's homes are `.build/rustup` and `.build/cargo`, under the checkout like the linter cache,
so a checkout owns what it runs and nothing lands in `~/.cargo` or `~/.rustup`. The first
lane installs rustup from the pinned `rustup-init` there with no toolchain, and the first
cargo call installs the toolchain `rust-toolchain.toml` names. On Windows the two homes are
given to rustup as native paths and hermetic's link resolves `rustup-init` to the `.exe`. A
repository without a `Cargo.toml` passes every lane vacuously, so a lane can sit in a
project's default.

- `lint rust`: `cargo fmt --check` and `cargo clippy` with warnings denied, every target and
  feature. `fix rust`: the same two, mutating.
- `test rust`: `cargo test`, every feature.
- `build rust`: the release binaries for this host, in cargo's own `target/release/`,
  linked as every host build is: on macOS and Linux by the host's C compiler, which nothing
  pins. They are to run here, and are not what ships.
  `build rust targets <triple>…`: what ships, a release build per target into
  `target/<triple>/release/`, linked through the project's pinned zig (`ziglang/zig` in
  `.hermetic/hermetic.toml`) by the project's pinned cargo-zigbuild
  (`rust-cross/cargo-zigbuild`): one C toolchain for the C and
  the Rust builds, so a crate with a C dependency builds the same way, and a macOS or
  Windows target links from any host (zig ships the libSystem stubs and the MinGW-w64 CRT).
  cargo-zigbuild maps the triple to a zig target and keeps the list of linker arguments
  rustc means for GNU ld that zig's lld refuses, a list that moves with rustc and zig; the
  lane carries no wrapper of its own, which would be a copy of that list, behind. The one
  thing it adds is the unwind library's name for the `*-windows-gnullvm` targets, which
  rustc stopped naming and neither zig nor cargo-zigbuild supplies
  ([known upstream bugs](./upstream.md#zig-cc-and-cargo-zigbuild-drop-rustcs---unwindliblibunwind-windows-gnullvm-targets)).
  Both pins are the Rust repository's, next to rustup's.

In CI the canonical cache action keeps what the lanes install under `.build/` (rustup with
the toolchain, cargo's caches, zig's) when the repository carries a `rust-toolchain.toml`,
keyed on that file and every `Cargo.lock` ([github](./github.md)); nothing to configure.

Every cargo call carries `--locked`: `Cargo.lock` is the crate pin, committed, and a lane
never rewrites it; a dependency moves by a pull request that changes the lock, from Renovate's
`cargo` manager, which moves the exact pin in `Cargo.toml` and the lock together. The shared
preset groups the compatible bumps in one pull request per repository (`rust crates`, as
`go modules` is for Go) and leaves a breaking one alone, since code may have to move. Breaking
is Cargo's reading, a change of the left-most non-zero component: a `0.Y.Z` crate breaks when
`Y` moves and a `0.0.Z` crate on every release, as `X.Y.Z` does when `X` moves. The group is
selected on that and never on the update type, which calls the first a minor and the second a
patch. A lock the tree
does not have yet is made once, by hand, with `cargo generate-lockfile` from the lane's cargo
(`.build/cargo/bin`). The transitive crates in the lock move too: the shared preset's lock
file maintenance regenerates every lock in the repository weekly, in one pull request the
lanes prove like any other; between those, a transitive crate moves only with a direct bump or
a vulnerability alert. The toolchain moves as Go's does: Renovate's `rust-toolchain` manager
bumps `channel` to the exact new version, alone and with no cooldown, since a point release is
the compiler and standard-library fix the pin exists to receive without delay.
