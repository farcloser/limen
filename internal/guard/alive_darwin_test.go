package guard_test

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

// The kernel's process information call, as the guard itself makes it: `ps`
// reads the same, but is setuid, and a sandboxed session may not run it.
const (
	sysProcInfo = 336
	// callPIDInfo reads one record about one process, and bsdInfo is the
	// record that carries its state.
	callPIDInfo = 2
	bsdInfo     = 3
	// The record is a hundred and thirty-six bytes, the state a word at four.
	bsdInfoSize = 136
	stateOffset = 4
	// stateStopped is the state of a process stopped by a signal.
	stateStopped = 4
)

// alive reports whether a process still exists. launchd reaps what it
// inherits at once, so a process that was killed does not linger as a zombie.
func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// stopped reports whether a process is stopped by a signal.
func stopped(pid int) bool {
	var record [bsdInfoSize]byte

	// The kernel writes one record of the kind asked for, which the buffer holds.
	written, _, errno := syscall.Syscall6(sysProcInfo, callPIDInfo, uintptr(pid), bsdInfo, 0,
		uintptr(unsafe.Pointer(&record[0])), bsdInfoSize)
	if errno != 0 || written != bsdInfoSize {
		return false
	}

	return binary.LittleEndian.Uint32(record[stateOffset:]) == stateStopped
}
