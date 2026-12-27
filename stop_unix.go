//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// terminate asks a program to stop, or makes it stop if force is set. It
// checks the start time first: the system may have given the number of a
// program that has ended to a new one.
func terminate(p process, force bool) error {
	if p.pid <= 1 {
		return errDenied
	}
	if !inspect(p.pid).same(p) {
		return errGone
	}
	signal := syscall.SIGTERM
	if force {
		signal = syscall.SIGKILL
	}
	err := syscall.Kill(p.pid, signal)
	switch {
	case errors.Is(err, syscall.ESRCH):
		return errGone
	case errors.Is(err, syscall.EPERM):
		return errDenied
	}
	return err
}
