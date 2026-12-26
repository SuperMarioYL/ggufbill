//go:build !linux && !darwin

package main

import "os"

// isStdinTTY reports whether stdin looks like a character device on platforms
// without the POSIX termios ioctl probe used for linux/darwin.
func isStdinTTY() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
