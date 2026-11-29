package guard_test

import (
	"bytes"
	"os"
	"strconv"
)

// alive reports whether a process still runs. A process that ended and that
// nothing has reaped yet is not alive: in a container whose first process
// reaps nothing, a killed process stays a zombie for good, and still answers
// a signal.
func alive(pid int) bool {
	state := stateOf(pid)

	return state != "" && state != "Z"
}

// stopped reports whether a process is stopped by a signal.
func stopped(pid int) bool {
	return stateOf(pid) == "T"
}

// stateOf is the kernel's one-letter state of a process, empty when there
// is none to read.
func stateOf(pid int) string {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}

	// The state is the first field after the command name's closing
	// parenthesis.
	closing := bytes.LastIndexByte(stat, ')')
	if closing < 0 {
		return ""
	}

	fields := bytes.Fields(stat[closing+1:])
	if len(fields) == 0 {
		return ""
	}

	return string(fields[0])
}
