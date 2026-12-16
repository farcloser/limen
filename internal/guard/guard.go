// Package guard runs a command and kills any process of it that holds more
// memory than a limit. A fuzz run starts one worker a core, each a process
// of its own, and nothing in `go test` bounds what a worker allocates: an
// input that makes the target allocate without end takes the machine's
// memory, swap first, long before any deadline fires.
//
// The command is started as the leader of a process group of its own, and
// every process of that group is read on each tick: the processes it starts
// and theirs, whoever their parent has become. A process that leaves the
// group (setsid, setpgid) leaves the guard; `go test` and its fuzz workers do
// not.
//
// A group of its own is also a group the terminal does not signal, so the
// guard passes on what the terminal sends it. An interrupt, a hangup or a
// request to terminate (SIGINT, SIGHUP, SIGTERM) kills the group. A request
// to quit (SIGQUIT, Ctrl-\) goes to the group, whose stacks are the ones worth
// reading, and the group is killed if it has not gone a moment later. A stop
// (SIGTSTP, Ctrl-Z) stops the group and then the guard, and the group
// continues when the guard does: a guard stopped beside a running command
// would be no guard. What the guard cannot do: answer a SIGKILL, or a SIGSTOP
// sent to it alone, either of which leaves its group running unwatched; or
// lend the command the terminal, so a command that reads the terminal is
// stopped by it.
//
// The command never writes to a file of the guard's: where a stream the
// guard was given is one, the command gets a pipe and the guard copies it
// (offFiles says why). The guard then has the command's end when the last
// process of the group that holds the pipe has gone. One that left the group
// holds it too, and is not waited for: the guard stops copying a moment
// after the command has ended (lastWords). What that process writes from
// then on is lost, and more: the pipe has no reader, so the write fails, and
// a process that does not handle that is ended by it (SIGPIPE).
//
// What is read is what the process costs the machine, not what it has in
// core: on macOS the physical footprint, which counts the pages the kernel
// compressed or swapped out, on Linux resident memory plus swap. Resident
// size alone shrinks under the very pressure the guard exists to stop.
package guard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"time"
)

// DefaultInterval is the time between two readings of the group. The guard
// polls, so a process is over its limit for up to one interval before it is
// seen, by whatever it touches in that time: a process that writes fresh
// memory as fast as the machine allows passes its limit by gigabytes in a
// tenth of a second, and still by hundreds of megabytes in a fiftieth. The
// limit bounds what a process settles at, not its last burst.
const DefaultInterval = 20 * time.Millisecond

// grace is what a process asked to quit is given before it is killed
// outright. A Go program asked to quit stops what it was doing, prints its
// goroutines' stacks and exits, and what it leaves by exiting (its stacks,
// and for a fuzz worker its input) is lost if it is killed first: a second
// is room for that on a machine already short of memory, as long as the
// stacks are not written to a file (offFiles). One that ignores the
// request, or cannot answer it, goes on for that second.
const grace = time.Second

// lastWords is how long after the command has ended the guard goes on
// copying what was written to a pipe of its own. The last process of a group
// asked to quit is killed a grace after the request, which is a grace after
// its leader at the latest; the second grace is the guard's, to copy what
// that process wrote. A pipe still open then is held by a process that left
// the group.
const lastWords = 2 * grace

// mebibyte is the unit limits are reported in.
const mebibyte = 1 << 20

// signalBacklog is the room for signals that arrive while the guard is busy
// with one: signals are not queued for a channel that is full.
const signalBacklog = 8

// exitFailure is the exit code of a guarded command that did not end on an
// exit code of its own (it was killed by a signal), and of one that exited 0
// after the guard killed one of its processes.
const exitFailure = 1

var (
	// ErrUnsupported is a platform the guard cannot watch a process group on.
	// Nothing runs there: a command started without its guard is the failure
	// this package exists to prevent.
	ErrUnsupported = errors.New("no memory guard on this platform")
	// ErrBlind is a group the guard could not read. The whole group is killed:
	// a guard that cannot see is not a guard.
	ErrBlind = errors.New("cannot read the guarded processes")
	// ErrLimit is a limit of zero.
	ErrLimit = errors.New("the memory limit must be above zero")
	// ErrSignal is a guard ended by a signal, its group killed with it.
	ErrSignal = errors.New("ended by a signal")
)

// Options bound one guarded command.
type Options struct {
	// Limit is the memory one process of the command may hold, in bytes.
	Limit uint64
	// Interval is the time between two readings; zero is DefaultInterval.
	Interval time.Duration
	// Dir is the directory the command runs in; empty is the guard's own.
	Dir string
	// Stdin, Stdout and Stderr are the command's own streams.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Report receives one line per process the guard kills.
	Report io.Writer
}

// Result is how a guarded command ended.
type Result struct {
	// ExitCode is the command's exit code; exitFailure when it ended on a
	// signal, or exited 0 with one of its processes killed.
	ExitCode int
	// Killed counts the processes the guard ended for passing the limit.
	Killed int
}

// What a platform gives the guard is its processGroup: the command's process
// group, with
//
//   - leader, the command itself, whose identifier names the group;
//   - members, the processes of the group that are alive;
//   - footprint, the memory one of them holds, in bytes, or errGone when it
//     ended between the listing and the reading;
//   - quit, which asks one to end and say where it was (SIGQUIT);
//   - kill, which ends one at once, and killAll, which ends them all;
//   - relay, which passes a signal the guard received on to the group, and
//     says what is left for the guard to do about it.
//
// and, before any command starts, listen, which has the signals a terminal or
// a supervisor sends the guard delivered on a channel.

// errGone is a process that ended before it was read.
var errGone = errors.New("the process has ended")

// relayed is what is left for the guard to do about a signal it received.
type relayed int

const (
	// relayedOn is a signal the group has received in the guard's place:
	// nothing more to do.
	relayedOn relayed = iota
	// relayedQuit is a request to quit the group has received: the group is
	// killed if it is still there a grace later.
	relayedQuit
	// relayedEnd is a signal that ends the guard: the group is killed.
	relayedEnd
)

// Run starts the command, ends any process of its group that passes the
// limit, and returns when the command has ended, with what it wrote where
// the guard copies it. Nothing of the group is left running behind it:
// cancelling the context kills the group, and so does a signal that ends the
// guard (the package comment says which, and what the others do).
func Run(ctx context.Context, opts Options, name string, args ...string) (Result, error) {
	if opts.Limit == 0 {
		return Result{ExitCode: exitFailure}, ErrLimit
	}

	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}

	if opts.Report == nil {
		opts.Report = io.Discard
	}

	// Not CommandContext: on cancellation it kills the leader alone, and the
	// processes the leader started would outlive the guard. The group is
	// killed on cancellation below.
	// #nosec G204 -- the command is the caller's to choose: running it is what a guard is for.
	//nolint:noctx // see above.
	cmd := exec.Command(name, args...)
	cmd.Dir = opts.Dir
	cmd.Stdin = opts.Stdin
	cmd.Stdout, cmd.Stderr = offFiles(opts.Stdout, opts.Stderr)
	// Without it the wait for the command lasts as long as the pipe's last
	// holder lives, and a guard told to end hears nothing meanwhile.
	cmd.WaitDelay = lastWords

	// Before the command starts: a signal that arrived in between would end
	// the guard with its group running.
	signals := make(chan os.Signal, signalBacklog)

	listen(signals)
	defer signal.Stop(signals)

	watched, err := start(cmd)
	if err != nil {
		return Result{ExitCode: exitFailure}, err
	}

	ended := make(chan struct{})

	go func() {
		// How the command ended is read from its state, below.
		_ = cmd.Wait()

		close(ended)
	}()

	killed, watchErr := watch(ctx, opts, watched, ended, signals)

	// Whatever the leader left running goes with it.
	watched.killAll()

	result := Result{ExitCode: cmd.ProcessState.ExitCode(), Killed: killed}
	if result.ExitCode < 0 || (result.ExitCode == 0 && (killed > 0 || watchErr != nil)) {
		result.ExitCode = exitFailure
	}

	return result, watchErr
}

// throughPipe hides a file from os/exec, which hands a command a file as it
// is and anything else through a pipe it copies from.
type throughPipe struct{ file *os.File }

func (stream throughPipe) Write(written []byte) (int, error) {
	return stream.file.Write(written) //nolint:wrapcheck // the file's own error is the caller's to read.
}

// offFiles are the command's two streams as os/exec is given them: one that
// is a regular file goes through a pipe. A process asked to quit writes its
// stacks a few bytes at a time, and each write to a file waits on the file
// system: on a busy one they outlast the grace many times over, where a
// pipe takes them at once, and the process would be killed in the middle of
// its answer. Two streams on one file are one value, which os/exec gives
// one pipe: their lines keep their order.
func offFiles(stdout, stderr io.Writer) (toStdout, toStderr io.Writer) {
	toStdout, outInfo := offFile(stdout)
	toStderr, errInfo := offFile(stderr)

	if outInfo != nil && errInfo != nil && os.SameFile(outInfo, errInfo) {
		toStderr = toStdout
	}

	return toStdout, toStderr
}

// offFile is a stream behind a pipe when it is a regular file, with what the
// file is; any other stream as it is, and nil.
func offFile(stream io.Writer) (io.Writer, os.FileInfo) {
	file, isFile := stream.(*os.File)
	if !isFile || file == nil {
		return stream, nil
	}

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return stream, nil
	}

	return throughPipe{file}, info
}

// watcher is one guarded command's state between two readings.
type watcher struct {
	opts    Options
	watched processGroup
	// asked holds when each process over the limit was asked to quit.
	asked map[int]time.Time
	// quitAt is when the whole group was asked to quit, on the guard's being
	// asked; zero when it was not.
	quitAt time.Time
	// killed counts the processes ended for passing the limit.
	killed int
}

// watch reads the group on every tick until the command ends, and returns how
// many processes it ended. It waits for the command in every case, so the
// caller may read its state.
//
// A group that was asked to quit is watched on after its command has ended,
// until it is empty or its grace is over: the command is often the first to
// have said where it was, and the processes it started are still saying it.
// The guard goes on reading signals, the context and the group meanwhile. A
// group that was not asked to quit is not waited for.
func watch(
	ctx context.Context, opts Options, watched processGroup, ended <-chan struct{}, signals <-chan os.Signal,
) (int, error) {
	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()

	state := &watcher{opts: opts, watched: watched, asked: map[int]time.Time{}}

	// commandEnded is ended until it has been received from; draining is
	// true from then on.
	commandEnded, draining := ended, false

	for {
		var (
			err     error
			settled bool
		)

		select {
		case <-commandEnded:
			if state.quitAt.IsZero() {
				return state.killed, nil
			}

			commandEnded, draining = nil, true
		case <-ctx.Done():
			err = fmt.Errorf("guard: %w", ctx.Err())
		case received := <-signals:
			err = state.signalled(received)
		case now := <-ticker.C:
			settled, err = state.sweep(now)
		}

		if err != nil {
			watched.killAll()

			if !draining {
				<-ended
			}

			return state.killed, err
		}

		if draining && settled {
			return state.killed, nil
		}
	}
}

// signalled passes a signal the guard received on to the group, and returns
// an error for one that ends the guard.
func (state *watcher) signalled(received os.Signal) error {
	switch state.watched.relay(received) {
	case relayedEnd:
		return fmt.Errorf("guard: %w: %s", ErrSignal, received)
	case relayedQuit:
		state.quitAt = time.Now()
	case relayedOn:
	}

	return nil
}

// sweep reads every process of the group once and ends those past the limit.
// It reports the group settled when nothing of it is left to watch: it is
// empty, or was killed whole here.
//
// A group whose leader is gone is killed whole. The command has ended then,
// and what it left running holds its output open: the wait for the command
// would last as long as the longest of them. Not so a group that was asked
// to quit: it keeps its grace whole, its leader gone or not, and is killed
// when the grace is over.
func (state *watcher) sweep(now time.Time) (bool, error) {
	pids, err := state.watched.members()
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrBlind, err)
	}

	quitting := !state.quitAt.IsZero()
	leaderGone := !slices.Contains(pids, state.watched.leader())

	if (leaderGone && !quitting) || (quitting && now.Sub(state.quitAt) >= grace) {
		state.watched.killAll()

		return true, nil
	}

	for _, pid := range pids {
		held, err := state.watched.footprint(pid)
		if errors.Is(err, errGone) {
			continue
		}

		if err != nil {
			return false, fmt.Errorf("%w: process %d: %w", ErrBlind, pid, err)
		}

		if held > state.opts.Limit {
			state.end(pid, held, now)
		}
	}

	return len(pids) == 0, nil
}

// end asks a process over the limit to quit, and kills it when it was asked
// a grace ago and is still there.
//
// The request comes first for what it leaves behind: a Go program answers
// SIGQUIT with its goroutines' stacks and an exit code. `go test -fuzz` keeps
// the input of a worker that exits so, and keeps nothing of one that was
// killed ("terminated by unexpected signal; no crash will be recorded"). The
// stacks say what was allocating unless that goroutine was running on another
// thread than the one the signal reached: the runtime prints "stack
// unavailable" for it.
func (state *watcher) end(pid int, held uint64, now time.Time) {
	since, already := state.asked[pid]
	if !already {
		state.asked[pid] = now
		state.killed++
		state.watched.quit(pid)

		_, _ = fmt.Fprintf(state.opts.Report,
			"limen guard: ended process %d, which held %d MiB, over the limit of %d MiB a process\n",
			pid, held/mebibyte, state.opts.Limit/mebibyte)

		return
	}

	if now.Sub(since) >= grace {
		state.watched.kill(pid)
	}
}

// Supported reports whether this platform has a guard.
func Supported() bool { return supported }
