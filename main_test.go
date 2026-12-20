package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/charmbracelet/x/ansi"

	"github.com/dbowling/taskpick/internal/update"
)

// exitPanic is what the parser's exit hook panics with, so that --help and
// --version can be tested without ending the test process.
type exitPanic int

// parse runs kong exactly as main does and returns what it filled in, what it
// printed and whether it asked to exit.
func parse(t *testing.T, args ...string) (c cli, out string, exited bool, err error) {
	t.Helper()
	var buf bytes.Buffer
	k, kerr := kong.New(&c, append(kongOptions(),
		kong.Writers(&buf, &buf),
		kong.Exit(func(code int) { panic(exitPanic(code)) }),
	)...)
	if kerr != nil {
		t.Fatal(kerr)
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(exitPanic); !ok {
					panic(r)
				}
				exited = true
			}
		}()
		_, err = k.Parse(args)
	}()
	return c, buf.String(), exited, err
}

func TestParseFlags(t *testing.T) {
	// Kong turns a directory into an absolute path, so on Windows "/src"
	// becomes `D:\src`. Ask for the absolute form on every platform.
	src, err := filepath.Abs(string(filepath.Separator) + "src")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		args []string
		want cli
	}{
		"none":        {nil, cli{}},
		"query":       {[]string{"-q", "dep"}, cli{Query: "dep"}},
		"long query":  {[]string{"--query=dep"}, cli{Query: "dep"}},
		"dir":         {[]string{"-d", src}, cli{Dir: src}},
		"taskfile":    {[]string{"-t", "Other.yml"}, cli{Taskfile: "Other.yml"}},
		"global":      {[]string{"-g"}, cli{Global: true}},
		"print":       {[]string{"-p"}, cli{Print: true}},
		"select-1":    {[]string{"-1"}, cli{Select1: true}},
		"select-1 l":  {[]string{"--select-1"}, cli{Select1: true}},
		"status":      {[]string{"-s"}, cli{Status: true}},
		"no preview":  {[]string{"--no-preview"}, cli{NoPreview: true}},
		"task bin":    {[]string{"--task-bin", "/opt/task"}, cli{TaskBin: "/opt/task"}},
		"self update": {[]string{"--self-update"}, cli{SelfUpdate: true}},
		"update to":   {[]string{"--self-update", "--update-to", "v0.2.0"}, cli{SelfUpdate: true, UpdateTo: "v0.2.0"}},
		"combined":    {[]string{"-q", "^lint$", "-1", "-p"}, cli{Query: "^lint$", Select1: true, Print: true}},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, exited, err := parse(t, tc.args...)
			if err != nil || exited {
				t.Fatalf("err = %v, exited = %v", err, exited)
			}
			if got.Query != tc.want.Query || got.Dir != tc.want.Dir || got.Taskfile != tc.want.Taskfile ||
				got.Global != tc.want.Global || got.Print != tc.want.Print || got.Select1 != tc.want.Select1 ||
				got.Status != tc.want.Status || got.NoPreview != tc.want.NoPreview || got.TaskBin != tc.want.TaskBin ||
				got.SelfUpdate != tc.want.SelfUpdate || got.UpdateTo != tc.want.UpdateTo {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParsePassesArgumentsAfterDashDashToTheTask(t *testing.T) {
	c, _, _, err := parse(t, "-q", "build", "--", "--dry-run", "-v", "x y")
	if err != nil {
		t.Fatal(err)
	}
	// Kong keeps the "--" itself, and run() relies on that to strip it.
	if want := []string{"--", "--dry-run", "-v", "x y"}; !slices.Equal(c.Args, want) {
		t.Fatalf("Args = %q, want %q", c.Args, want)
	}
	if c.Query != "build" || c.Print {
		t.Fatalf("flags before -- were not parsed: %+v", c)
	}
}

func TestParseTaskBinFromEnvironment(t *testing.T) {
	t.Setenv("TASKPICK_TASK_BIN", "/from/env")
	c, _, _, err := parse(t)
	if err != nil || c.TaskBin != "/from/env" {
		t.Fatalf("TaskBin = %q, err = %v", c.TaskBin, err)
	}
	c, _, _, err = parse(t, "--task-bin=/from/flag")
	if err != nil || c.TaskBin != "/from/flag" {
		t.Fatalf("the flag should beat the environment: %q, %v", c.TaskBin, err)
	}
}

func TestParseRejectsBadInput(t *testing.T) {
	for name, args := range map[string][]string{
		"missing value":             {"-q"},
		"update-to alone":           {"--update-to", "v0.2.0"},
		"update-to without a value": {"--self-update", "--update-to"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := parse(t, args...); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

func TestVersionFlagPrintsTheVersion(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v1.2.3-test"

	for _, flag := range []string{"--version", "-v"} {
		_, out, exited, err := parse(t, flag)
		if err != nil || !exited || strings.TrimSpace(out) != "v1.2.3-test" {
			t.Errorf("%s: out = %q, exited = %v, err = %v", flag, out, exited, err)
		}
	}
}

func TestHelpAndReadmeCoverEveryFlag(t *testing.T) {
	_, help, exited, err := parse(t, "--help")
	if err != nil || !exited {
		t.Fatalf("exited = %v, err = %v", exited, err)
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	var c cli
	k, err := kong.New(&c, kongOptions()...)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range k.Model.Flags {
		if f.Name == "help" {
			continue
		}
		long := "--" + f.Name
		if !strings.Contains(help, long) {
			t.Errorf("--help does not mention %s", long)
		}
		if !strings.Contains(string(readme), long) {
			t.Errorf("README.md does not document %s", long)
		}
	}
}

func TestBuildVersion(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })

	version = "v9.9.9"
	if got := buildVersion(); got != "v9.9.9" {
		t.Errorf("buildVersion() = %q with the version set at build time", got)
	}
	version = ""
	// Test binaries carry no module version, so this is the "dev" fallback.
	if got := buildVersion(); got != "dev" {
		t.Errorf("buildVersion() = %q without a version", got)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"build":        "build",
		"deploy:prod":  "deploy:prod",
		"--dry-run":    "--dry-run",
		"":             "''",
		"two words":    "'two words'",
		"it's":         `'it'\''s'`,
		"$HOME":        "'$HOME'",
		"a;b":          "'a;b'",
		"*.go":         "'*.go'",
		"tab\there":    "'tab\there'",
		"new\nline":    "'new\nline'",
		`back\slash`:   `'back\slash'`,
		"~/src":        "'~/src'",
		"a&b|c":        "'a&b|c'",
		"(sub)":        "'(sub)'",
		`say "hi"`:     `'say "hi"'`,
		"./path/to/it": "./path/to/it",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBanner(t *testing.T) {
	got := ansi.Strip(banner([]string{"/usr/bin/task", "--dir", "my dir", "build", "--", "-v", "x"}))
	if want := "▶ task --dir 'my dir' build -- -v x"; got != want {
		t.Fatalf("banner = %q, want %q", got, want)
	}
}

// fakeTask writes a stand-in for go-task and returns its path. The script gets
// every argument, as the real thing does.
func fakeTask(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake task is a shell script")
	}
	p := filepath.Join(t.TempDir(), "task")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

const listJSON = `{"tasks":[
 {"name":"build","task":"build","desc":"Build it","summary":"","aliases":["b"],"up_to_date":false,"location":{"line":1,"column":1,"taskfile":"/x/Taskfile.yml"}},
 {"name":"lint","task":"lint","desc":"Lint it","summary":"","aliases":[],"up_to_date":false,"location":{"line":5,"column":1,"taskfile":"/x/Taskfile.yml"}},
 {"name":"lint:fix","task":"lint:fix","desc":"Fix lint","summary":"","aliases":[],"up_to_date":false,"location":{"line":9,"column":1,"taskfile":"/x/Taskfile.yml"}}
],"location":"/x/Taskfile.yml"}`

// listingTask answers `--list-all` with listJSON using only shell builtins, so
// it also works when PATH holds nothing but the script itself.
func listingTask(t *testing.T) string {
	return fakeTask(t, "case \"$*\" in\n*--list-all*) printf '%s\\n' '"+strings.ReplaceAll(listJSON, "\n", "")+"';;\n*) echo \"unexpected: $*\" >&2; exit 3;;\nesac\n")
}

func TestRunPrintsTheOnlyMatch(t *testing.T) {
	var out bytes.Buffer
	code, err := run(context.Background(), cli{TaskBin: listingTask(t), Query: "^build$", Select1: true, Print: true}, &out)
	if err != nil || code != 0 || out.String() != "build\n" {
		t.Fatalf("code = %d, err = %v, out = %q", code, err, out.String())
	}
}

func TestRunMatchesAliasesAndIgnoresPassthroughArgsWhenPrinting(t *testing.T) {
	var out bytes.Buffer
	c := cli{TaskBin: listingTask(t), Query: "^b$", Select1: true, Print: true, Args: []string{"--", "--whatever"}}
	if code, err := run(context.Background(), c, &out); err != nil || code != 0 || out.String() != "build\n" {
		t.Fatalf("code = %d, err = %v, out = %q", code, err, out.String())
	}
}

func TestRunFindsTaskOnPath(t *testing.T) {
	bin := listingTask(t)
	t.Setenv("PATH", filepath.Dir(bin))
	var out bytes.Buffer
	if _, err := run(context.Background(), cli{Query: "^build$", Select1: true, Print: true}, &out); err != nil || out.String() != "build\n" {
		t.Fatalf("err = %v, out = %q", err, out.String())
	}
}

func TestRunReportsAMissingTaskBinary(t *testing.T) {
	for name, c := range map[string]cli{
		"explicit": {TaskBin: filepath.Join(t.TempDir(), "no-such-task")},
		"on path":  {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir())
			code, err := run(context.Background(), c, &bytes.Buffer{})
			if err == nil || code != 1 {
				t.Fatalf("code = %d, err = %v", code, err)
			}
		})
	}
}

func TestRunSurfacesWhatTaskSaid(t *testing.T) {
	bin := fakeTask(t, "echo 'task: No Taskfile found' >&2\nexit 201\n")
	_, err := run(context.Background(), cli{TaskBin: bin}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "No Taskfile found") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRejectsGarbageFromTask(t *testing.T) {
	bin := fakeTask(t, "echo 'this is not json'\n")
	if _, err := run(context.Background(), cli{TaskBin: bin}, &bytes.Buffer{}); err == nil {
		t.Fatal("no error")
	}
}

// ---- self-update ----

// releaseServer serves one release of taskpick for linux/amd64 the way GitHub
// does: a /releases/latest redirect and downloadable assets.
func releaseServer(t *testing.T, tag, binary string) *httptest.Server {
	t.Helper()
	version := strings.TrimPrefix(tag, "v")
	archiveName := fmt.Sprintf("taskpick_%s_linux_amd64.tar.gz", version)

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: "taskpick", Mode: 0o755, Size: int64(len(binary)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte(binary))
	_ = tw.Close()
	_ = zw.Close()
	sum := sha256.Sum256(buf.Bytes())
	files := map[string][]byte{
		archiveName: buf.Bytes(),
		fmt.Sprintf("taskpick_%s_checksums.txt", version): fmt.Appendf(nil, "%s  %s\n", hex.EncodeToString(sum[:]), archiveName),
	}

	repo := update.DefaultRepo
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/"+repo+"/releases/latest":
			http.Redirect(w, r, "/"+repo+"/releases/tag/"+tag, http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/"+repo+"/releases/download/"+tag+"/"):
			data, ok := files[strings.TrimPrefix(r.URL.Path, "/"+repo+"/releases/download/"+tag+"/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func updaterFor(t *testing.T, srv *httptest.Server) (*update.Updater, string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "taskpick")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &update.Updater{Repo: update.DefaultRepo, BaseURL: srv.URL, GOOS: "linux", GOARCH: "amd64", ExePath: exe}, exe
}

func TestSelfUpdateInstallsTheLatestRelease(t *testing.T) {
	u, exe := updaterFor(t, releaseServer(t, "v0.3.0", "NEW"))
	var out bytes.Buffer
	if err := selfUpdate(context.Background(), u, "v0.2.0", "", &out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "NEW" {
		t.Fatalf("binary = %q", b)
	}
	for _, want := range []string{"Verified SHA-256", "from v0.2.0 to v0.3.0"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if u.UserAgent != "taskpick/v0.2.0" {
		t.Errorf("User-Agent = %q", u.UserAgent)
	}
}

func TestSelfUpdateWhenAlreadyCurrent(t *testing.T) {
	u, exe := updaterFor(t, releaseServer(t, "v0.3.0", "NEW"))
	var out bytes.Buffer
	if err := selfUpdate(context.Background(), u, "v0.3.0", "", &out); err != nil {
		t.Fatal(err)
	}
	if want := "taskpick v0.3.0 is already the latest release.\n"; out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatal("binary changed")
	}

	out.Reset()
	if err := selfUpdate(context.Background(), u, "v0.3.0", "v0.3.0", &out); err != nil {
		t.Fatal(err)
	}
	if want := "taskpick is already at v0.3.0.\n"; out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
}

func TestSelfUpdateExplainsDevelopmentBuilds(t *testing.T) {
	u, _ := updaterFor(t, releaseServer(t, "v0.3.0", "NEW"))
	err := selfUpdate(context.Background(), u, "dev", "", &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "development build (dev)") || !strings.Contains(err.Error(), "releases") {
		t.Fatalf("err = %v", err)
	}
}

func TestSelfUpdateReportsFailures(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	u, exe := updaterFor(t, srv)
	if err := selfUpdate(context.Background(), u, "v0.2.0", "", &bytes.Buffer{}); err == nil {
		t.Fatal("no error for a repository without releases")
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatal("binary changed")
	}
}
