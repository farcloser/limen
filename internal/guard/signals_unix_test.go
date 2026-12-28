//go:build darwin || linux

package guard_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen/internal/guard"
)

const (
	// grace is what the guard gives a group it has asked to quit. A guard
	// that ended sooner did not wait it out, however slow the machine: the
	// one bound these tests put on a guard's end.
	grace = time.Second
	// parentGone is the time given a parent to answer a request to quit and
	// exit, before the test goes on.
	parentGone = 150 * time.Millisecond
	// reached is how long a test waits for a signal to have had its effect
	// on a process, which it reads and does not time.
	reached = 10 * time.Second
)

// apart has a command start in a session of its own: out of the group of
// whoever starts it.
func apart(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// What the guard does with a signal sent to it, read from outside: the guard
// is a process of its own here, since a test cannot stop or quit the process
// it runs in.

// guardProcess is the guard as a process of its own, with a part as its
// command, and the file its command and it write to.
type guardProcess struct {
	cmd    *exec.Cmd
	output string
	// done is closed when the guard has ended.
	done chan struct{}
}

// startGuard starts the guard as a process a test can signal, and returns
// once its command has announced its process identifier, with it.
func startGuard(t *testing.T, part string, env ...string) (*guardProcess, int) {
	t.Helper()

	if !guard.Supported() {
		t.Skip("no memory guard on this platform")
	}

	name := filepath.Join(t.TempDir(), "output")

	output, err := xos.Create(name)
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0])

	// A part that names its guard is taken as it is; any other is guarded
	// by the plain one.
	if !strings.HasPrefix(part, pipedGuardOf) {
		part = guardOf + part
	}

	cmd.Env = append(append(os.Environ(), helperEnv+"="+part), env...)

	// The guard writes to a pipe this test copies to the file. Given the
	// file, it would hand its command a pipe of its own, and the two ways
	// a guard learns that its command has ended, which both plays, would
	// be one.
	cmd.Stdout = notAFile{output}
	cmd.Stderr = cmd.Stdout

	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}

	started := &guardProcess{cmd: cmd, output: name, done: make(chan struct{})}

	go func() {
		// How the guard ended is the test's to read from what it wrote,
		// all of which is in the file when the wait is over.
		_ = cmd.Wait()
		_ = output.Close()

		close(started.done)
	}()

	t.Cleanup(func() {
		// Whatever the test left: the guard takes its group with it.
		_ = cmd.Process.Signal(syscall.SIGTERM)
	})

	deadline := time.Now().Add(10 * time.Second)

	for {
		first, _, _ := strings.Cut(started.read(t), "\n")

		if pid, err := strconv.Atoi(strings.TrimSpace(first)); err == nil {
			return started, pid
		}

		if time.Now().After(deadline) {
			t.Fatalf("the guarded command never announced itself:\n%s", started.read(t))
		}

		time.Sleep(20 * time.Millisecond)
	}
}

// read is what the guard and its command have written so far.
func (started *guardProcess) read(t *testing.T) string {
	t.Helper()

	written, err := xos.ReadFile(started.output)
	if err != nil {
		t.Fatal(err)
	}

	return string(written)
}

// wait is the guard's end, or the test's if it does not come.
func (started *guardProcess) wait(t *testing.T) {
	t.Helper()

	select {
	case <-started.done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the guard did not end:\n%s", started.read(t))
	}
}

// A guard asked to quit passes the request on: the stacks printed are the
// command's, the command ends, and the guard with it. A guard that took the
// request for itself would die on it and leave its command running in a
// group no terminal signals.
func TestARequestToQuitGoesToTheCommand(t *testing.T) {
	t.Parallel()

	started, pid := startGuard(t, "announced linger")

	if err := started.cmd.Process.Signal(syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}

	started.wait(t)
	waitGone(t, pid)

	written := started.read(t)
	if strings.Count(written, "SIGQUIT: quit") != 1 {
		t.Errorf("want one set of stacks:\n%s", written)
	}

	if !underRace && !strings.Contains(written, "guard_test.play") {
		t.Errorf("the stacks are not the command's:\n%s", written)
	}

	if strings.Contains(written, "guard.Run") {
		t.Errorf("the stacks are the guard's own:\n%s", written)
	}
}

// The request goes to every process of the group, not to its leader alone,
// and each is given the time to answer it: the leader's end does not cut the
// others short. The child here answers only once its parent has gone, and
// some of the guard's readings later.
//
// Twice, for the two ways a guard learns that its command has ended: at
// once, when the command writes to files, and when the last holder of its
// pipe has gone, when it writes to the guard.
func TestARequestToQuitGoesToTheWholeGroup(t *testing.T) {
	t.Parallel()

	for name, part := range both("parent of a late answer") {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			childAnswer := filepath.Join(t.TempDir(), "answer")
			started, pid := startGuard(t, part, answerEnv+"="+childAnswer)

			if err := started.cmd.Process.Signal(syscall.SIGQUIT); err != nil {
				t.Fatal(err)
			}

			started.wait(t)
			waitGone(t, pid)

			if written := started.read(t); strings.Count(written, parentAnswered) != 1 {
				t.Errorf("want the parent's answer, once:\n%.2000s", written)
			}

			answered, err := xos.ReadFile(childAnswer)
			if err != nil {
				t.Fatal(err)
			}

			if strings.Count(string(answered), lateAnswer) != 1 {
				t.Errorf("the child was ended before it had answered: it wrote %q", answered)
			}
		})
	}
}

// await is a condition a test reads until it holds, or the test's end if it
// does not come to.
func await(t *testing.T, otherwise string, holds func() bool) {
	t.Helper()

	for deadline := time.Now().Add(reached); !holds(); {
		if time.Now().After(deadline) {
			t.Fatal(otherwise)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// both is the two ways a guard's command writes, as parts' prefixes: to
// files, or to the guard through a pipe.
func both(part string) map[string]string {
	return map[string]string{"writing to files": part, "writing to a pipe": pipedGuardOf + part}
}

// A group whose leader answered the request and went, and in which a process
// did not, is killed when its grace is over, and the guard ends then: it
// does not stay behind a process nobody can reach for as long as it lives.
func TestAGroupAskedToQuitIsNotWaitedForBeyondItsGrace(t *testing.T) {
	t.Parallel()

	for name, part := range both("parent of a deaf linger") {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			started, pid := startGuard(t, part)

			if err := started.cmd.Process.Signal(syscall.SIGQUIT); err != nil {
				t.Fatal(err)
			}

			// The deaf process would stay half a minute.
			started.wait(t)
			waitGone(t, pid)
		})
	}
}

// A group that answers the request is not kept waiting for the rest of its
// grace: the guard ends when the group is empty.
func TestAGroupThatAnswersARequestToQuitEndsTheGuardAtOnce(t *testing.T) {
	t.Parallel()

	if underRace {
		t.Skip("a process built with the race detector does not always answer the request (underRace)")
	}

	for name, part := range both("parent of an announced linger") {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			started, pid := startGuard(t, part)
			asked := time.Now()

			if err := started.cmd.Process.Signal(syscall.SIGQUIT); err != nil {
				t.Fatal(err)
			}

			started.wait(t)
			waitGone(t, pid)

			// A guard that waited out the grace would take all of it.
			if took := time.Since(asked); took >= grace {
				t.Errorf("the guard ended %s after the request, with a group that had answered it", took)
			}
		})
	}
}

// A guard waiting out a group's grace still answers a signal that ends it.
func TestAGuardWaitingOutAGraceStillEndsOnASignal(t *testing.T) {
	t.Parallel()

	started, pid := startGuard(t, "parent of a deaf linger")

	if err := started.cmd.Process.Signal(syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}

	// Time for the parent to print its stacks and go, which leaves the guard
	// waiting for the deaf child.
	time.Sleep(parentGone)

	if err := started.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	started.wait(t)
	waitGone(t, pid)

	// Read, not timed: on a busy machine a guard that ended on the signal is
	// seen to have ended later than the grace. One that sat the grace out
	// ends without an error, and says nothing.
	if written := started.read(t); !strings.Contains(written, "the guard ended: guard: ended by a signal: terminated") {
		t.Errorf("the guard did not end on the signal:\n%s", written)
	}
}

// A command that does not answer the request passed on to it is killed a
// moment later, and the guard ends: asked to quit, it does not go on
// guarding a command nobody can reach.
func TestACommandThatIgnoresAPassedOnRequestIsKilled(t *testing.T) {
	t.Parallel()

	started, pid := startGuard(t, "deaf announced linger")

	if err := started.cmd.Process.Signal(syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}

	started.wait(t)
	waitGone(t, pid)
}

// Each of the signals that end a guard takes its command with it.
func TestASignalThatEndsTheGuardKillsTheGroup(t *testing.T) {
	t.Parallel()

	for _, sent := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sent.String(), func(t *testing.T) {
			t.Parallel()

			started, pid := startGuard(t, "announced linger")

			if err := started.cmd.Process.Signal(sent); err != nil {
				t.Fatal(err)
			}

			started.wait(t)
			waitGone(t, pid)

			if written := started.read(t); !strings.Contains(written, "the guard ended: guard: ended by a signal") {
				t.Errorf("the guard did not say what ended it:\n%s", written)
			}
		})
	}
}

// A guard that is stopped stops its command, and continues it when it is
// continued: stopped beside a running command it would be no guard.
func TestAStoppedGuardStopsItsCommand(t *testing.T) {
	t.Parallel()

	started, pid := startGuard(t, "counter")

	ticks := func() int { return strings.Count(started.read(t), "tick") }

	if err := started.cmd.Process.Signal(syscall.SIGTSTP); err != nil {
		t.Fatal(err)
	}

	// Both, and the guard too before it is continued: it stops its command
	// first, and a guard continued in between would pass that on and then
	// stop alone.
	await(t, "the command was not stopped with its guard", func() bool {
		return stopped(pid) && stopped(started.cmd.Process.Pid)
	})

	written := ticks()

	if err := started.cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}

	await(t, "the command did not continue with its guard", func() bool {
		return !stopped(pid) && ticks() > written
	})

	if err := started.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	started.wait(t)
	waitGone(t, pid)
}

// outsider is the process a part left outside its group, named on the first
// line the part wrote. It is nobody's to end but the test's, which fails
// when the guard took it for one of its own.
func outsider(t *testing.T, written string) {
	t.Helper()

	first, _, _ := strings.Cut(written, "\n")

	pid, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		t.Fatalf("no process identifier in %q", written)
	}

	if !alive(pid) {
		t.Errorf("process %d left the group, and was ended with it", pid)
	}

	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// A process that left the group holds the pipe its command wrote to, for as
// long as it lives, and the guard does not wait for it: it has what the
// command wrote and ends a moment after the command, whether the command
// ended by itself or the guard was told to end.
func TestAGuardDoesNotWaitForAProcessThatLeftTheGroup(t *testing.T) {
	t.Parallel()

	if !guard.Supported() {
		t.Skip("no memory guard on this platform")
	}

	for name, test := range map[string]struct {
		part      string
		cancelled bool
	}{
		"its command ended": {part: "leaves one outside"},
		"it was cancelled":  {part: "stays beside one outside", cancelled: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			output := openFile(t, filepath.Join(t.TempDir(), "output"))
			defer func() { _ = output.Close() }()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if test.cancelled {
				go cancelOnceWritten(ctx, cancel, output.Name())
			}

			started := time.Now()

			result, err := guard.Run(ctx, guard.Options{Limit: limit, Stdout: output, Stderr: output},
				"env", helperEnv+"="+test.part, os.Args[0])

			// The process outside would hold the pipe half a minute.
			if took := time.Since(started); took > lingerFor/2 {
				t.Errorf("the guard waited %s for a process that had left the group", took)
			}

			if test.cancelled != errors.Is(err, context.Canceled) || test.cancelled == (result.ExitCode == 0) {
				t.Errorf("result = %+v, err = %v", result, err)
			}

			written, err := xos.ReadFile(output.Name())
			if err != nil {
				t.Fatal(err)
			}

			outsider(t, string(written))
		})
	}
}

// cancelOnceWritten cancels a context when a file has its first line.
func cancelOnceWritten(ctx context.Context, cancel context.CancelFunc, name string) {
	for ctx.Err() == nil {
		if written, err := xos.ReadFile(name); err == nil && bytes.Contains(written, []byte("\n")) {
			cancel()
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// Nor does a guard ended by a signal: with the group killed, it would
// otherwise stay for as long as that process lives, and answer nothing.
func TestAGuardEndedByASignalDoesNotWaitForAProcessThatLeftTheGroup(t *testing.T) {
	t.Parallel()

	started, _ := startGuard(t, pipedGuardOf+"stays beside one outside")

	if err := started.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	started.wait(t)

	written := started.read(t)
	if !strings.Contains(written, "the guard ended: guard: ended by a signal") {
		t.Errorf("the guard did not say what ended it:\n%s", written)
	}

	outsider(t, written)
}
