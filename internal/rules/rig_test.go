// The rig every test in this package runs against: this test binary doubles
// as the fake hermetic, which is also the fake go (`hermetic exec -- go …`),
// copied under that name into a directory TestMain puts first on PATH.
// Dispatch is by the name the binary was invoked under, so nothing in the
// package under test is shaped for the tests; it resolves "hermetic" on PATH
// exactly as it does for a user.

package rules_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen/internal/rules"
)

// suiteGuardEnv marks the environment of the running suite. The test binary
// doubles as two stubs, so a child that is this binary and matches neither is
// a bug — and running the suite from inside the suite is a fork bomb. The
// guard turns that into an immediate failure.
const suiteGuardEnv = "LIMEN_TEST_SUITE_RUNNING"

func TestMain(m *testing.M) {
	// Invoked under a stub's name: play it. The stub's exit status IS its
	// contract, so these branches never reach the runner's exit handling.
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == hermeticStub {
		//revive:disable-next-line:redundant-test-main-exit
		os.Exit(runHermeticStub())
	}

	if os.Getenv(suiteGuardEnv) != "" {
		fmt.Fprintf(os.Stderr, "test binary re-executed as %q from inside the suite: refusing to recurse\n", os.Args)
		//revive:disable-next-line:redundant-test-main-exit
		os.Exit(1)
	}

	if err := os.Setenv(suiteGuardEnv, "1"); err != nil {
		fmt.Fprintln(os.Stderr, "arming the suite guard:", err)
		//revive:disable-next-line:redundant-test-main-exit
		os.Exit(1)
	}

	// Every test runs against the fakes: the gotools remediation shells out
	// on any repository lacking a directive, the tools one whenever a lock is
	// missing, and the real tools would reach the network from
	// dozens of parallel tests. Set once, before any test, so tests stay
	// parallel; the two that need a PATH without the tools set their own.
	dir, err := installStubs()
	if err != nil {
		fmt.Fprintln(os.Stderr, "installing the stubs:", err)
		//revive:disable-next-line:redundant-test-main-exit
		os.Exit(1)
	}

	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		fmt.Fprintln(os.Stderr, "putting the stubs on PATH:", err)
		//revive:disable-next-line:redundant-test-main-exit
		os.Exit(1)
	}

	// The runner exits with m.Run's status once TestMain returns; the stub
	// directory is removed on the way out.
	m.Run()

	_ = os.RemoveAll(dir)
}

// hermeticStub is the name TestMain plays the fake hermetic under.
const hermeticStub = "hermetic"

// installStubs copies (or links) this binary into a fresh directory under the
// name TestMain dispatches on, exactly `hermetic`, plus the extension Windows
// needs to execute it. Not the test binary's own extension: `rules.test`
// would yield `hermetic.test`, which TestMain does not recognize, and every
// child would then run the suite.
func installStubs() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}

	dir, err := os.MkdirTemp("", "limen-rules-stubs")
	if err != nil {
		return "", err
	}

	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}

	stub := filepath.Join(dir, hermeticStub+ext)
	if err = os.Symlink(self, stub); err == nil {
		return dir, nil
	}

	data, err := xos.ReadFile(self)
	if err != nil {
		return "", err
	}

	// 0o700, not 0o600: the stub must be executable.
	if err := xos.WriteFile(stub, data, 0o700); err != nil {
		return "", err
	}

	return dir, nil
}

// stubLock is what the fake hermetic writes for `lock`.
const stubLock = "# the fake hermetic's lock\n"

// runHermeticStub mimics the two invocations remediation makes, as the real
// one behaves: both act on the project HERMETIC_PROJECT names, whatever the
// working directory, and fail where that project has no manifest. `lock`
// writes its lock. `exec -- go …` is the fake go, run where it was started.
func runHermeticStub() int {
	args := os.Args[1:]

	project := os.Getenv("HERMETIC_PROJECT")
	if project == "" {
		fmt.Fprintln(os.Stderr, "hermetic stub: HERMETIC_PROJECT is not set")

		return 1
	}

	isGo := len(args) > 3 && slices.Equal(args[:3], []string{"exec", "--", "go"})
	if !isGo && (len(args) != 1 || args[0] != "lock") {
		fmt.Fprintf(os.Stderr, "hermetic stub: unexpected arguments %q\n", args)

		return 2
	}

	if _, err := os.Stat(filepath.Join(project, ".hermetic", "hermetic.toml")); err != nil {
		fmt.Fprintln(os.Stderr, "error: no project here")

		return 14
	}

	if isGo {
		return runGoStub(args[3:])
	}

	if err := xos.WriteFile(filepath.Join(project, ".hermetic", "hermetic.lock"), []byte(stubLock), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "hermetic stub: %v\n", err)

		return 1
	}

	return 0
}

// resolved reports whether an outcome's action counts as the rule resolved,
// the way AllResolved judges a whole set.
func resolved(action rules.Action) bool {
	return slices.Contains(
		[]rules.Action{rules.ActionNone, rules.ActionCreated, rules.ActionOverwrote, rules.ActionMerged},
		action,
	)
}

// fileExists reports whether path names an existing file or directory.
func fileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}
