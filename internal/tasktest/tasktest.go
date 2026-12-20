// Package tasktest is for tests that need the real go-task binary.
package tasktest

import (
	"os"
	"os/exec"
	"testing"
)

// Require returns the path of go-task, or skips the test when it is not
// installed. CI sets TASKPICK_REQUIRE_TASK=1 so that a missing go-task fails the
// build instead of quietly skipping the tests that depend on it: a skipped test
// is no protection when a dependency update is merged automatically.
func Require(t testing.TB) string {
	t.Helper()
	for _, name := range []string{"task", "go-task"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	if os.Getenv("TASKPICK_REQUIRE_TASK") != "" {
		t.Fatal("go-task is not on PATH, and TASKPICK_REQUIRE_TASK forbids skipping the tests that need it")
	}
	t.Skip("go-task is not on PATH")
	return ""
}
