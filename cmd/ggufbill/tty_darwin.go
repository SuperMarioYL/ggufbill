//go:build darwin

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// isStdinTTY reports whether stdin is an actual terminal. Checking only
// os.ModeCharDevice accepts /dev/null (also a character device), which made
// `emit </dev/null` fall into the interactive path and accept defaults for
// never-provided required fields.
func isStdinTTY() bool {
	var termios syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(), syscall.TIOCGETA, uintptr(unsafe.Pointer(&termios)))
	return errno == 0
}
