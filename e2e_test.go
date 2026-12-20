package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dbowling/taskpick/internal/tasktest"
)

// These tests build the real binary, the way the release does, and run it.
// They are what notices a dependency update that compiles and passes the unit
// tests but breaks the program a user would actually start.

const releaseLikeVersion = "v9.9.9-e2e"

var (
	buildMu  sync.Mutex
	builtDir string
	built    = map[string]string{} // version -> binary
)

func TestMain(m *testing.M) {
	code := m.Run()
	if builtDir != "" {
		_ = os.RemoveAll(builtDir)
	}
	os.Exit(code)
}

// binary builds taskpick once per version string, stamped the way .goreleaser.yaml does.
func binary(t *testing.T, ver string) string {
	t.Helper()
	buildMu.Lock()
	defer buildMu.Unlock()
	if p, ok := built[ver]; ok {
		return p
	}
	if builtDir == "" {
		dir, err := os.MkdirTemp("", "taskpick-e2e-")
		if err != nil {
			t.Fatal(err)
		}
		builtDir = dir
	}
	out := filepath.Join(builtDir, "taskpick-"+strings.NewReplacer(".", "_", "/", "_").Replace(ver))
	if runtime.GOOS == "windows" {
		out += ".exe"
	}
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version="+ver, "-o", out, ".")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, msg)
	}
	built[ver] = out
	return out
}

type result struct {
	stdout, stderr string
	code           int
}

// start runs a binary with no terminal attached and returns what it did.
func start(t *testing.T, bin string, args ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	// Nothing here may reach the network. If a bug made the binary try, this
	// makes it fail at once instead of talking to GitHub.
	cmd.Env = append(os.Environ(), "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := result{stdout: stdout.String(), stderr: stderr.String()}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		res.code = ee.ExitCode()
	default:
		t.Fatalf("running %s: %v", bin, err)
	}
	return res
}

func TestBinaryReportsTheStampedVersion(t *testing.T) {
	res := start(t, binary(t, releaseLikeVersion), "--version")
	if res.code != 0 || strings.TrimSpace(res.stdout) != releaseLikeVersion {
		t.Fatalf("%+v", res)
	}
}

func TestBinaryHelp(t *testing.T) {
	res := start(t, binary(t, releaseLikeVersion), "--help")
	if res.code != 0 {
		t.Fatalf("%+v", res)
	}
	for _, want := range []string{"A fuzzy TUI picker", "--select-1", "--self-update", "--update-to"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("--help lacks %q:\n%s", want, res.stdout)
		}
	}
}

func TestBinaryRefusesUpdateToWithoutSelfUpdate(t *testing.T) {
	res := start(t, binary(t, releaseLikeVersion), "--update-to", "v1.0.0")
	if res.code == 0 || !strings.Contains(res.stderr, "--update-to needs --self-update") {
		t.Fatalf("%+v", res)
	}
}

// A development build must not try to replace itself, and must not need the
// network to say so. (A plain `go build` in a git checkout is stamped with a
// pseudo-version by the Go tool, so "dev" has to be asked for explicitly.)
func TestBinaryDevelopmentBuildCannotSelfUpdate(t *testing.T) {
	res := start(t, binary(t, "dev"), "--self-update")
	if res.code != 1 || !strings.Contains(res.stderr, "development build") {
		t.Fatalf("%+v", res)
	}
}

const e2eTaskfile = `version: '3'
tasks:
  hello:
    desc: Say hello
    cmds: [echo hello from taskpick]
  args:
    desc: Echo the arguments
    cmds: ['echo "args={{.CLI_ARGS}}"']
  fail:
    desc: Always fails
    cmds: ['exit 7']
  other:
    desc: A second task, so that matching is not trivial
    cmds: [echo other]
`

func taskfileDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Taskfile.yml"), []byte(e2eTaskfile), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBinaryPrintsTheOnlyMatch(t *testing.T) {
	tasktest.Require(t)
	res := start(t, binary(t, releaseLikeVersion), "-d", taskfileDir(t), "-q", "^hello$", "-1", "-p")
	if res.code != 0 || strings.TrimSpace(res.stdout) != "hello" {
		t.Fatalf("%+v", res)
	}
}

func TestBinaryRunsTheTask(t *testing.T) {
	tasktest.Require(t)
	res := start(t, binary(t, releaseLikeVersion), "-d", taskfileDir(t), "-q", "^hello$", "-1")
	if res.code != 0 || !strings.Contains(res.stdout, "hello from taskpick") {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(ansi.Strip(res.stderr), "▶ task") {
		t.Errorf("the banner is missing from stderr: %q", res.stderr)
	}
}

func TestBinaryPassesArgumentsToTheTask(t *testing.T) {
	tasktest.Require(t)
	res := start(t, binary(t, releaseLikeVersion), "-d", taskfileDir(t), "-q", "^args$", "-1", "--", "one", "two")
	if res.code != 0 || !strings.Contains(res.stdout, "args=one two") {
		t.Fatalf("%+v", res)
	}
}

func TestBinaryExitsWithTheTasksOwnStatus(t *testing.T) {
	task := tasktest.Require(t)
	dir := taskfileDir(t)
	want := start(t, task, "-d", dir, "fail")
	if want.code == 0 {
		t.Fatalf("the failing task succeeded: %+v", want)
	}
	got := start(t, binary(t, releaseLikeVersion), "-d", dir, "-q", "^fail$", "-1")
	if got.code != want.code {
		t.Fatalf("exit code = %d, want task's own %d\n%s", got.code, want.code, got.stderr)
	}
}

func TestBinaryUsesTaskBinFromTheEnvironment(t *testing.T) {
	tasktest.Require(t)
	res := start(t, binary(t, releaseLikeVersion), "-d", taskfileDir(t), "-q", "^hello$", "-1", "-p", "--task-bin", "/does/not/exist")
	if res.code == 0 || !strings.Contains(res.stderr, "task binary") {
		t.Fatalf("%+v", res)
	}
}
