package guard_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.farcloser.world/xos"

	"github.com/farcloser/limen/internal/guard"
)

// The guarded commands are this test binary itself, started with helperEnv
// set: TestMain then plays the named part instead of running the suite.
const helperEnv = "LIMEN_GUARD_HELPER"

// answerEnv names the file a helper's child writes its answer to, where a
// part gives its child one.
const answerEnv = "LIMEN_GUARD_ANSWER"

const (
	mebibyte = 1 << 20
	// limit is what a guarded process may hold in these tests: well above
	// what a Go test binary holds at rest, the race detector's own memory
	// included, and well under what the hog takes.
	limit = 256 * mebibyte
	// hogSize is what the hog ends up holding. It is also the most a test
	// costs the machine if the guard does nothing: the hog stops there.
	hogSize = 1024 * mebibyte
	// hogStep is what the hog takes between two pauses, so that the guard
	// reads it on the way up.
	hogStep  = 64 * mebibyte
	hogPause = 20 * time.Millisecond
	pageSize = 4096
	// survived is what a hog prints when nothing stopped it.
	survived = "the hog took all it wanted"
	// lingerFor is how long a process left behind stays, unless it is killed.
	lingerFor = 30 * time.Second
	// countEvery is the counter's pace.
	countEvery = 10 * time.Millisecond
	// crowd is more processes than the guard's first listing of a group holds.
	crowd = 80
	// afterItsParent is how long a late answer waits once its parent has
	// gone: several of the guard's readings of the group, and a fraction of
	// the grace the group is given.
	afterItsParent = 200 * time.Millisecond
	// parentAnswered and lateAnswer are what the two processes of a late
	// answer write, each once, on a request to quit.
	parentAnswered = "the parent answered"
	lateAnswer     = "answered after its parent had gone"
	// alternated is how many lines the alternating part writes, one on each
	// of its two streams in turn.
	alternated = 400
	// guardOf starts the name of a part that is the guard itself, and
	// pipedGuardOf that of one whose command writes to it through a pipe.
	guardOf      = "guard of "
	pipedGuardOf = "piped guard of "
)

func TestMain(m *testing.M) {
	if part := os.Getenv(helperEnv); part != "" {
		// A helper's exit code is its part's, not a suite's.
		os.Exit(play(part))
	}

	m.Run()
}

// say writes one line on the helper's standard output.
func say(words ...any) {
	_, _ = fmt.Fprintln(os.Stdout, words...)
}

// play is this binary as a guarded command, and returns its exit code.
func play(part string) int {
	switch part {
	case "calm":
		say("calm")
	case "exit3":
		return 3
	case "hog":
		hog()
	case "deaf hog":
		signal.Ignore(syscall.SIGQUIT)
		hog()
	case "parent of a hog":
		// The hog is a grandchild of the guard: the parent reports how it
		// ended, and ends well itself.
		say("the child ended:", helper("hog").Run())
	case "leaves one behind":
		// Starts a process that outlives it, prints its identifier and ends.
		child := helper("linger")
		if err := child.Start(); err != nil {
			say(err)

			return 1
		}

		say(child.Process.Pid)
	case "leaves one outside":
		// Starts a process that leaves the group with the command's streams
		// in its hands, names it and ends.
		return leaveOutside()
	case "stays beside one outside":
		// The same, and stays.
		if code := leaveOutside(); code != 0 {
			return code
		}

		time.Sleep(lingerFor)
	case "linger":
		time.Sleep(lingerFor)
	case "announced linger":
		say(os.Getpid())
		time.Sleep(lingerFor)
	case "deaf announced linger":
		signal.Ignore(syscall.SIGQUIT)
		say(os.Getpid())
		time.Sleep(lingerFor)
	case "parent of an announced linger":
		// A parent and a child that both answer a request to quit at once.
		_ = helper("announced linger").Run()
	case "parent of a deaf linger":
		// A parent that answers a request to quit, and a child that does not.
		_ = helper("deaf announced linger").Run()
	case "parent of a late answer":
		// Two processes in the group, each taking the request itself: a
		// traceback is the runtime's to print, as fast as the machine
		// allows, and what these two do on a request has to be theirs. The
		// parent is silent until asked, then says so and goes at once,
		// leaving its child. The child's answer goes to a file of its own.
		asked := make(chan os.Signal, 1)
		signal.Notify(asked, syscall.SIGQUIT)

		answer, err := xos.Create(os.Getenv(answerEnv))
		if err != nil {
			say(err)

			return 1
		}

		child := helper("late answer")
		child.Stderr = answer

		if err = child.Start(); err != nil {
			say(err)

			return 1
		}

		select {
		case <-asked:
			say(parentAnswered)

			return 2
		case <-time.After(lingerFor):
		}
	case "late answer":
		// Asked to quit with its parent, it answers only once its parent
		// has gone, and a while after that: a guard that ended the group
		// with its leader would have ended it by then.
		parent := os.Getppid()

		asked := make(chan os.Signal, 1)
		signal.Notify(asked, syscall.SIGQUIT)
		say(os.Getpid())

		select {
		case <-asked:
		case <-time.After(lingerFor):
			return 1
		}

		for until := time.Now().Add(lingerFor); os.Getppid() == parent && time.Now().Before(until); {
			time.Sleep(time.Millisecond)
		}

		time.Sleep(afterItsParent)

		_, _ = fmt.Fprintln(os.Stderr, lateAnswer)
	case "counter":
		// One line every few milliseconds, for as long as nothing stops it.
		say(os.Getpid())

		for until := time.Now().Add(lingerFor); time.Now().Before(until); {
			say("tick")
			time.Sleep(countEvery)
		}
	case "names its streams":
		// What its two streams are, said on the second: the first may be
		// one nobody reads.
		_, _ = fmt.Fprintln(os.Stderr, streamKind(os.Stdout), streamKind(os.Stderr))
	case "alternates":
		// A line on each stream in turn, each a write of its own.
		for line := range alternated {
			stream := os.Stdout
			if line%2 == 1 {
				stream = os.Stderr
			}

			_, _ = fmt.Fprintln(stream, line)
		}
	case "crowd then hog":
		// More processes than the guard's first listing of a group holds,
		// and the leader over the limit among them.
		for range crowd {
			if err := helper("linger").Start(); err != nil {
				say(err)

				return 1
			}
		}

		hog()
	default:
		// "guard of <part>": this binary as the guard itself, a process a
		// test can signal, with another part as its command.
		// "piped guard of <part>": the same, the command's output reaching
		// the guard through a pipe, as it does when the guard's caller gives
		// it anything but a file. The guard then waits for the command until
		// the last process of its group holding the pipe has gone.
		var stdout, stderr io.Writer = os.Stdout, os.Stderr

		inner, isGuard := strings.CutPrefix(part, guardOf)
		if piped, isPiped := strings.CutPrefix(part, pipedGuardOf); isPiped {
			inner, isGuard = piped, true
			stdout, stderr = notAFile{os.Stdout}, notAFile{os.Stderr}
		}

		if !isGuard {
			say("no such part:", part)

			return 1
		}

		result, err := guard.Run(context.Background(), guard.Options{
			Limit:  limit,
			Stdout: stdout,
			Stderr: stderr,
			Report: os.Stderr,
		}, "env", helperEnv+"="+inner, os.Args[0])
		if err != nil {
			say("the guard ended:", err)
		}

		return result.ExitCode
	}

	return 0
}

// notAFile hides a file from os/exec, which hands a command a file as it is
// and anything else through a pipe.
type notAFile struct{ io.Writer }

// streamKind is what a helper's stream is: a file, a pipe or a device.
func streamKind(stream *os.File) string {
	info, err := stream.Stat()

	switch {
	case err != nil:
		return err.Error()
	case info.Mode().IsRegular():
		return "file"
	case info.Mode()&os.ModeNamedPipe != 0:
		return "pipe"
	case info.Mode()&os.ModeCharDevice != 0:
		return "device"
	default:
		return info.Mode().String()
	}
}

// hog takes memory in steps, touching every page, and holds it a while. The
// taking is another goroutine's and hog waits for it: asked to quit, a Go
// program prints the stack of a goroutine that waits, and "stack unavailable"
// for one running on another thread than the one the signal reached.
func hog() {
	blocks := make(chan int)

	go take(blocks)

	say(survived, <-blocks)
}

// take is the hog's taking, and sends how many blocks it ended up holding.
func take(blocks chan<- int) {
	var held [][]byte

	for taken := 0; taken < hogSize; taken += hogStep {
		block := make([]byte, hogStep)
		for at := 0; at < len(block); at += pageSize {
			block[at] = 1
		}

		held = append(held, block)

		time.Sleep(hogPause)
	}

	time.Sleep(time.Second)

	blocks <- len(held)
}

// leaveOutside starts a process that leaves the group, and so the guard,
// and holds the helper's two streams for as long as it stays. It writes that
// process's identifier, and returns the helper's exit code.
func leaveOutside() int {
	child := helper("linger")
	apart(child)

	if err := child.Start(); err != nil {
		say(err)

		return 1
	}

	say(child.Process.Pid)

	return 0
}

// helper is this binary playing a part, as a command a helper starts itself.
func helper(part string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])

	cmd.Env = append(os.Environ(), helperEnv+"="+part)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd
}

// outcome is what one guarded run returned and wrote.
type outcome struct {
	result guard.Result
	err    error
	// output is the command's two streams; report is the guard's own lines.
	output string
	report string
}

// guarded runs this binary playing a part, under the guard. The part reaches
// the binary through env(1), which becomes it: the tests run in parallel and
// cannot share the process's own environment.
func guarded(ctx context.Context, t *testing.T, part string) outcome {
	t.Helper()

	if !guard.Supported() {
		t.Skip("no memory guard on this platform")
	}

	var output, report bytes.Buffer

	result, err := guard.Run(ctx, guard.Options{
		Limit:  limit,
		Stdout: &output,
		Stderr: &output,
		Report: &report,
	}, "env", helperEnv+"="+part, os.Args[0])

	return outcome{result: result, err: err, output: output.String(), report: report.String()}
}

func TestAProcessPastTheLimitIsEnded(t *testing.T) {
	t.Parallel()

	got := guarded(t.Context(), t, "hog")
	if got.err != nil {
		t.Fatal(got.err)
	}

	if strings.Contains(got.output, survived) {
		t.Fatalf("the hog was left to take %d MiB under a limit of %d", hogSize/mebibyte, limit/mebibyte)
	}

	if got.result.Killed != 1 || got.result.ExitCode == 0 {
		t.Errorf("result = %+v, want one process ended and a failing exit code", got.result)
	}

	want := fmt.Sprintf("over the limit of %d MiB a process", limit/mebibyte)
	if !strings.Contains(got.report, "limen guard: ended process ") || !strings.Contains(got.report, want) {
		t.Errorf("the report does not name the process and the limit:\n%s", got.report)
	}

	// Asked to quit, a Go program prints its goroutines' stacks, and was left
	// the time to: the one that waits in hog is always among them.
	if !strings.Contains(got.output, "SIGQUIT: quit") {
		t.Errorf("the hog was not asked to quit before it was ended:\n%s", got.output)
	}

	if !underRace && !strings.Contains(got.output, "guard_test.hog(") {
		t.Errorf("the hog did not print its stacks on the way out:\n%s", got.output)
	}
}

// A process that does not answer the request is killed outright.
func TestAProcessThatIgnoresTheRequestIsKilled(t *testing.T) {
	t.Parallel()

	got := guarded(t.Context(), t, "deaf hog")
	if got.err != nil {
		t.Fatal(got.err)
	}

	if strings.Contains(got.output, survived) {
		t.Fatalf("a hog that ignores SIGQUIT was left to take all it wanted:\n%s", got.output)
	}

	if got.result.Killed != 1 || got.result.ExitCode == 0 {
		t.Errorf("result = %+v, want one process ended and a failing exit code", got.result)
	}
}

func TestAProcessUnderTheLimitEndsAsItWould(t *testing.T) {
	t.Parallel()

	for part, code := range map[string]int{"calm": 0, "exit3": 3} {
		t.Run(part, func(t *testing.T) {
			t.Parallel()

			got := guarded(t.Context(), t, part)
			if got.err != nil {
				t.Fatal(got.err)
			}

			if got.result.ExitCode != code || got.result.Killed != 0 {
				t.Errorf("result = %+v, want exit code %d and nothing ended\n%s", got.result, code, got.output)
			}

			if got.report != "" {
				t.Errorf("the guard reported with nothing to end:\n%s", got.report)
			}
		})
	}
}

// The process over the limit is ended, not the command: a fuzz worker goes,
// and the coordinator that started it lives to record the input.
func TestAGrandchildPastTheLimitIsEndedAlone(t *testing.T) {
	t.Parallel()

	got := guarded(t.Context(), t, "parent of a hog")
	if got.err != nil {
		t.Fatal(got.err)
	}

	if strings.Contains(got.output, survived) {
		t.Fatalf("the hog was left to take all it wanted:\n%s", got.output)
	}

	// A Go program asked to quit exits 2 after its stacks; one that could
	// not print them is killed at the end of its grace.
	want := "the child ended: exit status 2"
	if underRace {
		want = "the child ended: "
	}

	if !strings.Contains(got.output, want) {
		t.Errorf("the parent did not outlive its child to report it:\n%s", got.output)
	}

	// The parent exits 0; a process ended under it is still a failure.
	if got.result.Killed != 1 || got.result.ExitCode != 1 {
		t.Errorf("result = %+v, want one process ended and exit code 1\n%s", got.result, got.report)
	}
}

func TestNothingOutlivesTheCommand(t *testing.T) {
	t.Parallel()

	started := time.Now()

	got := guarded(t.Context(), t, "leaves one behind")
	if got.err != nil || got.result.ExitCode != 0 {
		t.Fatalf("result = %+v, %v\n%s", got.result, got.err, got.output)
	}

	// What is left behind holds the command's output open: a guard that did
	// not kill it would have waited here until it ended by itself.
	if took := time.Since(started); took > lingerFor/2 {
		t.Fatalf("the guard waited %s for what the command left behind", took)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(got.output))
	if err != nil {
		t.Fatalf("no process identifier in %q", got.output)
	}

	waitGone(t, pid)
}

func TestCancellationKillsTheGroup(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	started := time.Now()

	got := guarded(ctx, t, "linger")
	if !errors.Is(got.err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the context's", got.err)
	}

	if got.result.ExitCode == 0 {
		t.Errorf("result = %+v, want a failing exit code", got.result)
	}

	if took := time.Since(started); took > lingerFor/2 {
		t.Errorf("the command ran %s after its context ended", took)
	}
}

func TestAZeroLimitRunsNothing(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer

	_, err := guard.Run(t.Context(), guard.Options{Stdout: &output}, os.Args[0], "-test.list", ".")
	if !errors.Is(err, guard.ErrLimit) {
		t.Errorf("err = %v, want ErrLimit", err)
	}

	if output.Len() != 0 {
		t.Errorf("the command ran without a limit: %q", output.String())
	}
}

func TestAPlatformWithoutAGuardRunsNothing(t *testing.T) {
	t.Parallel()

	if guard.Supported() {
		t.Skip("this platform has a guard")
	}

	var output bytes.Buffer

	_, err := guard.Run(t.Context(), guard.Options{Limit: limit, Stdout: &output}, os.Args[0], "-test.list", ".")
	if !errors.Is(err, guard.ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}

	if output.Len() != 0 {
		t.Errorf("the command ran unguarded: %q", output.String())
	}
}

// A command whose output is a file is waited for no longer than it runs:
// nothing in the watch sees its leader gone, and what it left behind is
// killed when the guard returns.
func TestNothingOutlivesACommandThatWritesToAFile(t *testing.T) {
	t.Parallel()

	if !guard.Supported() {
		t.Skip("no memory guard on this platform")
	}

	output, err := xos.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = output.Close() }()

	result, err := guard.Run(t.Context(), guard.Options{Limit: limit, Stdout: output, Stderr: output},
		"env", helperEnv+"=leaves one behind", os.Args[0])
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("result = %+v, %v", result, err)
	}

	written, err := xos.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(written)))
	if err != nil {
		t.Fatalf("no process identifier in %q", written)
	}

	waitGone(t, pid)
}

// The listing of a group larger than the room first given it is read again,
// whole: the process over the limit is found among the others.
func TestAProcessPastTheLimitIsFoundInACrowd(t *testing.T) {
	t.Parallel()

	got := guarded(t.Context(), t, "crowd then hog")
	if got.err != nil {
		t.Fatal(got.err)
	}

	if strings.Contains(got.output, survived) {
		t.Fatalf("the hog was left to take all it wanted among %d processes", crowd)
	}

	if got.result.Killed != 1 || !strings.Contains(got.report, "limen guard: ended process ") {
		t.Errorf("result = %+v, want the one process over the limit ended by name\n%s", got.result, got.report)
	}
}

// guardedInto runs this binary playing a part under the guard, its two
// streams the ones given, which the test closes.
func guardedInto(t *testing.T, part string, stdout, stderr *os.File) {
	t.Helper()

	// Before anything that ends the test: a directory with an open file in
	// it is not removed on Windows.
	t.Cleanup(func() {
		_ = stdout.Close()
		_ = stderr.Close()
	})

	if !guard.Supported() {
		t.Skip("no memory guard on this platform")
	}

	result, err := guard.Run(t.Context(), guard.Options{Limit: limit, Stdout: stdout, Stderr: stderr},
		"env", helperEnv+"="+part, os.Args[0])
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("result = %+v, err = %v, want a command that ended well", result, err)
	}
}

// openFile opens a file for writing, created when it is not there.
func openFile(t *testing.T, name string) *os.File {
	t.Helper()

	file, err := xos.OpenFile(name, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	return file
}

// openNoFile opens a stream that is no file, whatever name it is given.
func openNoFile(t *testing.T, _ string) *os.File {
	t.Helper()

	return openFile(t, os.DevNull)
}

// A command whose guard was given a file does not write to it: it writes to
// a pipe, and the guard to the file. A stream that is no file is the
// command's as it is.
func TestACommandIsHandedAPipeWhereItsGuardHasAFile(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		stdout func(t *testing.T, name string) *os.File
		want   string
	}{
		"two files":          {stdout: openFile, want: "pipe pipe"},
		"a file and no file": {stdout: openNoFile, want: "device pipe"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			said := filepath.Join(dir, "stderr")

			guardedInto(t, "names its streams", test.stdout(t, filepath.Join(dir, "stdout")), openFile(t, said))

			written, err := xos.ReadFile(said)
			if err != nil {
				t.Fatal(err)
			}

			if got := strings.TrimSpace(string(written)); got != test.want {
				t.Errorf("the command's streams were %q, want %q", got, test.want)
			}
		})
	}
}

// Two streams the guard has on one file reach it as one: what the command
// wrote on each in turn is in the file in the order it was written, where
// two pipes copied apart would mix it.
func TestTwoStreamsOnOneFileKeepTheirOrder(t *testing.T) {
	t.Parallel()

	name := filepath.Join(t.TempDir(), "output")

	guardedInto(t, "alternates", openFile(t, name), openFile(t, name))

	written, err := xos.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}

	var want strings.Builder
	for line := range alternated {
		want.WriteString(strconv.Itoa(line) + "\n")
	}

	if string(written) != want.String() {
		t.Errorf("the two streams did not reach the file as written:\n%.400s", written)
	}
}

// waitGone fails the test when a process is still there a few seconds on.
func waitGone(t *testing.T, pid int) {
	t.Helper()

	// Killed, a process is gone at once or a moment later, when whoever
	// inherited it reaps it.
	deadline := time.Now().Add(5 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still there", pid)
		}

		time.Sleep(20 * time.Millisecond)
	}
}
