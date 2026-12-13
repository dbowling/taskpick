//go:build !unix

package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
)

// execTask runs task as a child with the terminal attached and passes its exit
// code on. Ctrl+C reaches the child directly, so taskpick ignores it meanwhile.
func execTask(cmd *exec.Cmd) (int, error) {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	signal.Ignore(os.Interrupt)
	return exitCode(cmd.Run())
}

// exitCode turns the error from running a task into the exit code to pass on.
func exitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	return 1, err
}
