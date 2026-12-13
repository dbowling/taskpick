//go:build unix

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// execTask replaces taskpick with task, so signals, the terminal and the exit
// code all belong to task directly.
func execTask(cmd *exec.Cmd) (int, error) {
	return 1, syscall.Exec(cmd.Path, cmd.Args, os.Environ())
}
