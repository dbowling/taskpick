package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

const repo = "acme/tool"

// release is one published version on the fake server.
type release struct {
	files map[string][]byte // asset name -> contents
}

// server pretends to be github.com: a /releases/latest redirect, tag pages and
// downloads that bounce through a CDN-style redirect, as GitHub's do.
type server struct {
	*httptest.Server
	mu       sync.Mutex
	latest   string
	releases map[string]release // by tag
	requests []string
}

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{releases: map[string]release{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.URL.Path)
	latest := s.latest
	s.mu.Unlock()

	p := r.URL.Path
	switch {
	case p == "/"+repo+"/releases/latest":
		if latest == "" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/"+repo+"/releases/tag/"+latest, http.StatusFound)
	case strings.HasPrefix(p, "/"+repo+"/releases/download/"):
		http.Redirect(w, r, "/cdn/"+strings.TrimPrefix(p, "/"+repo+"/releases/download/"), http.StatusFound)
	case strings.HasPrefix(p, "/cdn/"):
		tag, name, _ := strings.Cut(strings.TrimPrefix(p, "/cdn/"), "/")
		data, ok := s.releases[tag].files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	default:
		http.NotFound(w, r)
	}
}

func (s *server) downloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, p := range s.requests {
		if strings.HasPrefix(p, "/cdn/") {
			n++
		}
	}
	return n
}

// publish adds a release whose archive for goos/goarch contains binary.
func (s *server) publish(t *testing.T, tag, goos, goarch string, binary []byte) release {
	t.Helper()
	version := strings.TrimPrefix(tag, "v")
	name := fmt.Sprintf("%s_%s_%s_%s.tar.gz", binaryName, version, goos, goarch)
	bin := binaryName
	archive := tarGz(t, map[string][]byte{bin: binary, "LICENSE": []byte("MIT"), "README.md": []byte("hi")})
	if goos == "windows" {
		name = strings.TrimSuffix(name, ".tar.gz") + ".zip"
		bin += ".exe"
		archive = zipOf(t, map[string][]byte{bin: binary, "LICENSE": []byte("MIT")})
	}
	rel := release{files: map[string][]byte{
		name: archive,
		binaryName + "_" + version + "_checksums.txt": fmt.Appendf(nil, "%s  %s\n%s  other_file.txt\n", sha(archive), name, sha([]byte("x"))),
	}}
	s.releases[tag] = rel
	return rel
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func tarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, name := range sortedKeys(files) {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(files[name])), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipOf(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range sortedKeys(files) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// fixture is an installed "old" binary plus an Updater aimed at the fake server.
type fixture struct {
	srv *server
	u   *Updater
	exe string
	log *strings.Builder
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	srv := newServer(t)
	dir := t.TempDir()
	exe := filepath.Join(dir, "taskpick")
	if err := os.WriteFile(exe, []byte("old binary"), 0o750); err != nil {
		t.Fatal(err)
	}
	log := &strings.Builder{}
	u := &Updater{
		Repo: repo, BaseURL: srv.URL, GOOS: "linux", GOARCH: "amd64", ExePath: exe,
		Logf: func(f string, a ...any) { fmt.Fprintf(log, f+"\n", a...) },
	}
	return &fixture{srv: srv, u: u, exe: exe, log: log}
}

func (f *fixture) contents(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.exe)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// noLeftovers fails if anything but the executable is in its directory.
func (f *fixture) noLeftovers(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(f.exe))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != filepath.Base(f.exe) {
			t.Errorf("unexpected file left behind: %s", e.Name())
		}
	}
}

func TestUpdateToLatest(t *testing.T) {
	f := newFixture(t)
	f.srv.latest = "v1.2.0"
	f.srv.publish(t, "v1.2.0", "linux", "amd64", []byte("new binary"))

	res, err := f.u.Update(context.Background(), "1.1.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || res.Current != "v1.1.0" || res.Target != "v1.2.0" || res.Path != f.exe {
		t.Fatalf("result = %+v", res)
	}
	if got := f.contents(t); got != "new binary" {
		t.Fatalf("binary = %q", got)
	}
	// Windows has no permission bits to keep: files read as 0666 or 0444.
	if fi, _ := os.Stat(f.exe); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o750 {
		t.Fatalf("mode = %v, want the old binary's 0750", fi.Mode().Perm())
	}
	f.noLeftovers(t)
	if !strings.Contains(f.log.String(), "Verified SHA-256") {
		t.Fatalf("log = %q", f.log)
	}
}

func TestUpdateWindowsZip(t *testing.T) {
	f := newFixture(t)
	f.u.GOOS, f.u.GOARCH = "windows", "arm64"
	f.srv.latest = "v2.0.0"
	f.srv.publish(t, "v2.0.0", "windows", "arm64", []byte("new exe"))

	res, err := f.u.Update(context.Background(), "v1.9.9", "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || f.contents(t) != "new exe" {
		t.Fatalf("result = %+v, binary = %q", res, f.contents(t))
	}
	f.noLeftovers(t) // the .old copy is removed again
}

func TestAlreadyUpToDate(t *testing.T) {
	for _, current := range []string{"v1.2.0", "1.2.0", "v1.3.0", "v1.2.1-rc.1"} {
		t.Run(current, func(t *testing.T) {
			f := newFixture(t)
			f.srv.latest = "v1.2.0"
			f.srv.publish(t, "v1.2.0", "linux", "amd64", []byte("new binary"))

			res, err := f.u.Update(context.Background(), current, "")
			if err != nil {
				t.Fatal(err)
			}
			if res.Updated || res.Target != "v1.2.0" {
				t.Fatalf("result = %+v", res)
			}
			if f.contents(t) != "old binary" || f.srv.downloads() != 0 {
				t.Fatalf("a current binary was touched: %q, %d downloads", f.contents(t), f.srv.downloads())
			}
		})
	}
}

func TestPrereleaseUpdatesToStable(t *testing.T) {
	f := newFixture(t)
	f.srv.latest = "v1.2.0"
	f.srv.publish(t, "v1.2.0", "linux", "amd64", []byte("stable"))
	res, err := f.u.Update(context.Background(), "v1.2.0-rc.1", "")
	if err != nil || !res.Updated {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

func TestExplicitVersionCanRollBack(t *testing.T) {
	f := newFixture(t)
	f.srv.latest = "v1.2.0"
	f.srv.publish(t, "v1.2.0", "linux", "amd64", []byte("v1.2.0 binary"))
	f.srv.publish(t, "v1.1.0", "linux", "amd64", []byte("v1.1.0 binary"))

	res, err := f.u.Update(context.Background(), "v1.2.0", "1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || res.Target != "v1.1.0" || f.contents(t) != "v1.1.0 binary" {
		t.Fatalf("result = %+v, binary = %q", res, f.contents(t))
	}

	res, err = f.u.Update(context.Background(), "v1.1.0", "v1.1.0")
	if err != nil || res.Updated {
		t.Fatalf("same version: res = %+v, err = %v", res, err)
	}
}

func TestRefusesNonReleaseBuilds(t *testing.T) {
	f := newFixture(t)
	for _, current := range []string{"dev", "", "a1b2c3d", "(devel)"} {
		_, err := f.u.Update(context.Background(), current, "")
		if !errors.Is(err, ErrNotRelease) {
			t.Errorf("current %q: err = %v, want ErrNotRelease", current, err)
		}
	}
	if len(f.srv.requests) != 0 {
		t.Fatalf("made requests: %v", f.srv.requests)
	}
}

func TestRejectsBadTargets(t *testing.T) {
	f := newFixture(t)
	for _, target := range []string{"latest", "v1", "v1.2", "1.2.3+build", "v1.2.3/../x", "../../evil"} {
		if _, err := f.u.Update(context.Background(), "v1.0.0", target); err == nil {
			t.Errorf("target %q accepted", target)
		}
	}
}

func TestNoReleases(t *testing.T) {
	f := newFixture(t)
	_, err := f.u.Update(context.Background(), "v1.0.0", "")
	if !errors.Is(err, ErrNoRelease) {
		t.Fatalf("err = %v, want ErrNoRelease", err)
	}
}

func TestChecksumMismatchChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.srv.latest = "v1.2.0"
	rel := f.srv.publish(t, "v1.2.0", "linux", "amd64", []byte("new binary"))
	// Swap in a different archive after the checksum was computed.
	rel.files["taskpick_1.2.0_linux_amd64.tar.gz"] = tarGz(t, map[string][]byte{binaryName: []byte("malicious")})

	_, err := f.u.Update(context.Background(), "v1.0.0", "")
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v, want a checksum mismatch", err)
	}
	if f.contents(t) != "old binary" {
		t.Fatalf("binary was modified: %q", f.contents(t))
	}
	f.noLeftovers(t)
}

func TestChecksumFileProblems(t *testing.T) {
	archive := "taskpick_1.2.0_linux_amd64.tar.gz"
	for name, sums := range map[string]string{
		"archive not listed": sha([]byte("x")) + "  something_else.tar.gz\n",
		"not hex":            strings.Repeat("z", 64) + "  " + archive + "\n",
		"too short":          "abcd  " + archive + "\n",
		"conflicting":        strings.Repeat("a", 64) + "  " + archive + "\n" + strings.Repeat("b", 64) + "  " + archive + "\n",
		"empty":              "",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.srv.latest = "v1.2.0"
			rel := f.srv.publish(t, "v1.2.0", "linux", "amd64", []byte("new binary"))
			rel.files["taskpick_1.2.0_checksums.txt"] = []byte(sums)
			if _, err := f.u.Update(context.Background(), "v1.0.0", ""); err == nil {
				t.Fatal("update succeeded")
			}
			if f.contents(t) != "old binary" {
				t.Fatal("binary was modified")
			}
			f.noLeftovers(t)
		})
	}
}

func TestMissingAssets(t *testing.T) {
	f := newFixture(t)
	f.srv.latest = "v1.2.0"
	f.srv.publish(t, "v1.2.0", "linux", "amd64", []byte("new binary"))

	f.u.GOOS, f.u.GOARCH = "freebsd", "riscv64"
	_, err := f.u.Update(context.Background(), "v1.0.0", "")
	if err == nil {
		t.Fatal("update succeeded for a platform with no build")
	}

	f.u.GOOS, f.u.GOARCH = "linux", "amd64"
	delete(f.srv.releases["v1.2.0"].files, "taskpick_1.2.0_checksums.txt")
	if _, err = f.u.Update(context.Background(), "v1.0.0", ""); err == nil {
		t.Fatal("update succeeded without a checksums file")
	}
	if f.contents(t) != "old binary" {
		t.Fatal("binary was modified")
	}
	f.noLeftovers(t)
}

func TestUnwritableDestinationFailsBeforeDownloading(t *testing.T) {
	f := newFixture(t)
	f.srv.latest = "v1.2.0"
	f.srv.publish(t, "v1.2.0", "linux", "amd64", []byte("new binary"))
	f.u.ExePath = filepath.Join(t.TempDir(), "missing-dir", "taskpick")

	if _, err := f.u.Update(context.Background(), "v1.0.0", ""); err == nil || !strings.Contains(err.Error(), "cannot write next to") {
		t.Fatalf("err = %v", err)
	}
	if f.srv.downloads() != 0 {
		t.Fatal("downloaded before checking the destination")
	}
}

// GitHub answers /releases/latest with a redirect to the list page, not a 404,
// when a repository has nothing published yet.
func TestNoReleasesRedirectsToTheListPage(t *testing.T) {
	for _, location := range []string{"/" + repo + "/releases", "/" + repo + "/releases/"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, location, http.StatusFound)
		}))
		u := &Updater{Repo: repo, BaseURL: srv.URL}
		if _, err := u.Latest(context.Background()); !errors.Is(err, ErrNoRelease) {
			t.Errorf("redirect to %s: err = %v, want ErrNoRelease", location, err)
		}
		srv.Close()
	}
}

func TestLatestRejectsSuspiciousRedirects(t *testing.T) {
	for name, location := range map[string]string{
		"other repository": "/other/repo/releases/tag/v1.0.0",
		"other host":       "https://evil.example/" + repo + "/releases/tag/v1.0.0",
		"not a tag page":   "/" + repo + "/releases/download/v1.0.0/x",
		"not a version":    "/" + repo + "/releases/tag/nightly",
		"path trick":       "/" + repo + "/releases/tag/v1.0.0/../../x",
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, location, http.StatusFound)
			}))
			defer srv.Close()
			u := &Updater{Repo: repo, BaseURL: srv.URL}
			if tag, err := u.Latest(context.Background()); err == nil {
				t.Fatalf("accepted %q as %q", location, tag)
			}
		})
	}
}

func TestLatestUnexpectedResponses(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusInternalServerError} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		u := &Updater{Repo: repo, BaseURL: srv.URL}
		if _, err := u.Latest(context.Background()); err == nil {
			t.Errorf("status %d accepted", status)
		}
		srv.Close()
	}
}

func TestDownloadSizeLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("x"), 100))
	}))
	defer srv.Close()
	u := &Updater{Repo: repo, BaseURL: srv.URL}
	if _, err := u.fetch(context.Background(), srv.URL, 99); err == nil {
		t.Fatal("oversized response accepted")
	}
	if b, err := u.fetch(context.Background(), srv.URL, 100); err != nil || len(b) != 100 {
		t.Fatalf("len = %d, err = %v", len(b), err)
	}
}

func TestContextCancelled(t *testing.T) {
	f := newFixture(t)
	f.srv.latest = "v1.2.0"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.u.Update(ctx, "v1.0.0", ""); err == nil {
		t.Fatal("cancelled context was ignored")
	}
}

func TestRefuseDowngrade(t *testing.T) {
	get := func(rawURL string) *http.Request {
		u, _ := url.Parse(rawURL)
		return &http.Request{URL: u}
	}
	if err := refuseDowngrade(get("http://example.com/x"), []*http.Request{get("https://github.com/x")}); err == nil {
		t.Error("https -> http redirect allowed")
	}
	if err := refuseDowngrade(get("https://cdn.example.com/x"), []*http.Request{get("https://github.com/x")}); err != nil {
		t.Errorf("https -> https redirect refused: %v", err)
	}
	if err := refuseDowngrade(get("http://127.0.0.1/y"), []*http.Request{get("http://127.0.0.1/x")}); err != nil {
		t.Errorf("http -> http redirect refused (used by these tests): %v", err)
	}
	via := make([]*http.Request, 5)
	for i := range via {
		via[i] = get("https://github.com/x")
	}
	if err := refuseDowngrade(get("https://github.com/y"), via); err == nil {
		t.Error("redirect loop allowed")
	}
}

func TestExtract(t *testing.T) {
	good := map[string][]byte{"taskpick": []byte("binary")}
	for name, tc := range map[string]struct {
		data    []byte
		extract func([]byte, string, *bytes.Buffer, int64) error
	}{
		"tar.gz": {tarGz(t, good), func(d []byte, n string, w *bytes.Buffer, l int64) error { return extractTarGz(d, n, w, l) }},
		"zip":    {zipOf(t, good), func(d []byte, n string, w *bytes.Buffer, l int64) error { return extractZip(d, n, w, l) }},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := tc.extract(tc.data, "taskpick", &out, 1<<20); err != nil || out.String() != "binary" {
				t.Fatalf("out = %q, err = %v", out.String(), err)
			}
			if err := tc.extract(tc.data, "taskpick", &bytes.Buffer{}, 3); err == nil {
				t.Error("over-limit file accepted")
			}
			if err := tc.extract(tc.data, "other", &bytes.Buffer{}, 1<<20); err == nil {
				t.Error("missing file not reported")
			}
		})
	}
}

func TestExtractOnlyTakesTheExactTopLevelName(t *testing.T) {
	nested := map[string][]byte{
		"../taskpick":      []byte("traversal"),
		"dir/taskpick":     []byte("nested"),
		"/abs/taskpick":    []byte("absolute"),
		"taskpick.exe":     []byte("wrong name"),
		"not-taskpick":     []byte("suffix"),
		"taskpick-extra":   []byte("prefix"),
		"x/../not-allowed": []byte("clean"),
	}
	if err := extractTarGz(tarGz(t, nested), "taskpick", &bytes.Buffer{}, 1<<20); err == nil {
		t.Error("tar.gz: took a differently named entry")
	}
	if err := extractZip(zipOf(t, nested), "taskpick", &bytes.Buffer{}, 1<<20); err == nil {
		t.Error("zip: took a differently named entry")
	}
}

func TestExtractIgnoresNonRegularEntries(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, hdr := range []*tar.Header{
		{Name: "taskpick", Typeflag: tar.TypeSymlink, Linkname: "/bin/sh"},
		{Name: "taskpick", Typeflag: tar.TypeDir},
	} {
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = zw.Close()
	if err := extractTarGz(buf.Bytes(), "taskpick", &bytes.Buffer{}, 1<<20); err == nil {
		t.Error("took a symlink or directory as the binary")
	}
}

func TestExtractRejectsEmptyAndCorrupt(t *testing.T) {
	if err := extractTarGz(tarGz(t, map[string][]byte{"taskpick": nil}), "taskpick", &bytes.Buffer{}, 10); err == nil {
		t.Error("empty binary accepted")
	}
	if err := extractTarGz([]byte("not gzip"), "taskpick", &bytes.Buffer{}, 10); err == nil {
		t.Error("corrupt tar.gz accepted")
	}
	if err := extractZip([]byte("not a zip"), "taskpick", &bytes.Buffer{}, 10); err == nil {
		t.Error("corrupt zip accepted")
	}
}

func TestReplaceExecutable(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			dir := t.TempDir()
			exe, next := filepath.Join(dir, "taskpick"), filepath.Join(dir, ".next")
			mustWrite(t, exe, "old")
			mustWrite(t, next, "new")
			if goos == "windows" {
				mustWrite(t, exe+".old", "stale") // from an earlier update
			}
			if err := replaceExecutable(next, exe, goos); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(exe); string(b) != "new" {
				t.Fatalf("exe = %q", b)
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 1 {
				t.Fatalf("directory has %d entries, want just the executable", len(entries))
			}
		})
	}
}

func TestReplaceExecutableWindowsRollsBack(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "taskpick")
	mustWrite(t, exe, "old")
	// The new file does not exist, so the second rename fails.
	if err := replaceExecutable(filepath.Join(dir, "missing"), exe, "windows"); err == nil {
		t.Fatal("swap with a missing file succeeded")
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatalf("the old binary was not restored: %q", b)
	}
}

func TestNormalizeAndReleaseTag(t *testing.T) {
	for in, want := range map[string]string{"1.2.3": "v1.2.3", "v1.2.3": "v1.2.3", "\t1.2.3\n": "v1.2.3", "": "", "dev": "vdev"} {
		if got := normalize(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
	for tag, want := range map[string]bool{
		"v1.2.3": true, "v0.1.0-rc.1": true, "v10.20.30": true,
		"v1.2": false, "v1": false, "1.2.3": false, "v1.2.3+meta": false, "vdev": false, "": false, "v1.2.3/x": false,
	} {
		if got := isReleaseTag(tag); got != want {
			t.Errorf("isReleaseTag(%q) = %v, want %v", tag, got, want)
		}
	}
}

func mustWrite(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDefaults(t *testing.T) {
	u := New()
	if u.Repo != DefaultRepo || u.BaseURL != DefaultBaseURL {
		t.Fatalf("New() = %+v", u)
	}
	if u.goos() != runtime.GOOS || u.goarch() != runtime.GOARCH {
		t.Errorf("platform = %s/%s", u.goos(), u.goarch())
	}
	exe, err := u.exePath()
	if err != nil || !filepath.IsAbs(exe) {
		t.Errorf("exePath() = %q, %v", exe, err)
	}
	if c := u.client(); c.Timeout == 0 || c.CheckRedirect == nil {
		t.Errorf("default client has no timeout or redirect policy: %+v", c)
	}
	if !strings.HasPrefix(DefaultBaseURL, "https://") {
		t.Errorf("DefaultBaseURL %q is not https", DefaultBaseURL)
	}
}

// If the repository is renamed, the updater must follow it or it would look for
// releases in the wrong place.
// lf is a file's text with Unix line endings: Git on Windows checks files out
// with CRLF.
func lf(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }

func TestDefaultRepoMatchesModule(t *testing.T) {
	mod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	want := "module github.com/" + DefaultRepo + "\n"
	if text := lf(mod); !strings.HasPrefix(text, want) {
		t.Fatalf("go.mod starts %q, want %q", strings.SplitN(text, "\n", 2)[0], strings.TrimSpace(want))
	}
}

func TestModeFor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows files have no permission bits to preserve")
	}
	dir := t.TempDir()
	for name, tc := range map[string]struct {
		perm os.FileMode
		want os.FileMode
	}{
		"executable kept as is": {0o750, 0o750},
		"world readable kept":   {0o755, 0o755},
		"not executable":        {0o600, 0o755},
	} {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, tc.perm); err != nil {
			t.Fatal(err)
		}
		if got := modeFor(p); got != tc.want {
			t.Errorf("%s: modeFor = %v, want %v", name, got, tc.want)
		}
	}
	if got := modeFor(filepath.Join(dir, "missing")); got != 0o755 {
		t.Errorf("missing file: modeFor = %v, want 0755", got)
	}
}

// TestRealRelease is the contract between GoReleaser and the updater: it takes
// the archives and checksums GoReleaser actually produced and installs each
// platform's build through the updater. A renamed archive, a changed layout or a
// different checksum format fails here, in CI, and not on a user's machine.
//
// CI builds a snapshot and points TASKPICK_DIST at its dist directory; without
// that variable the test is skipped.
func TestRealRelease(t *testing.T) {
	dist := os.Getenv("TASKPICK_DIST")
	if dist == "" {
		t.Skip("set TASKPICK_DIST to a GoReleaser dist directory to run this")
	}
	sums, err := filepath.Glob(filepath.Join(dist, "taskpick_*_checksums.txt"))
	if err != nil || len(sums) != 1 {
		t.Fatalf("want exactly one checksums file in %s, got %v (%v)", dist, sums, err)
	}
	version := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(sums[0]), "taskpick_"), "_checksums.txt")
	tag := "v" + version

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/"+repo+"/releases/latest":
			http.Redirect(w, r, "/"+repo+"/releases/tag/"+tag, http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/"+repo+"/releases/download/"+tag+"/"):
			name := path.Base(r.URL.Path)
			if name != filepath.Base(name) || strings.HasPrefix(name, ".") {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, filepath.Join(dist, name))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, target := range []struct{ goos, goarch string }{
		{"linux", "amd64"}, {"linux", "arm64"},
		{"darwin", "amd64"}, {"darwin", "arm64"},
		{"windows", "amd64"}, {"windows", "arm64"},
	} {
		t.Run(target.goos+"_"+target.goarch, func(t *testing.T) {
			exe := filepath.Join(t.TempDir(), "taskpick")
			mustWrite(t, exe, "previous version")
			u := &Updater{Repo: repo, BaseURL: srv.URL, GOOS: target.goos, GOARCH: target.goarch, ExePath: exe}
			res, err := u.Update(context.Background(), "v0.0.0", "")
			if err != nil {
				t.Fatal(err)
			}
			if !res.Updated || res.Target != tag {
				t.Fatalf("result = %+v, want an update to %s", res, tag)
			}
			b, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			if len(b) < 1<<20 {
				t.Fatalf("installed file is only %d bytes", len(b))
			}
			// Each build embeds its version string; the one for this very
			// platform can also be run.
			if !bytes.Contains(b, []byte(tag)) {
				t.Errorf("the installed binary does not contain its version %s", tag)
			}
			if target.goos == runtime.GOOS && target.goarch == runtime.GOARCH {
				out, err := exec.Command(exe, "--version").CombinedOutput()
				if err != nil || strings.TrimSpace(string(out)) != tag {
					t.Fatalf("--version = %q, %v; want %s", out, err, tag)
				}
			}
		})
	}
}

// The updater derives asset names from the version, OS and architecture. They
// have to be the names .goreleaser.yaml gives them, or no update can find its
// download. TestRealRelease proves it end to end; this catches it without a build.
func TestAssetNamesMatchGoreleaserConfig(t *testing.T) {
	cfg, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`name_template: "{{ .ProjectName }}_{{ .Version }}_{{ .Os }}_{{ .Arch }}"`,
		`name_template: "{{ .ProjectName }}_{{ .Version }}_checksums.txt"`,
		"formats: [tar.gz]",
		"- goos: windows\n        formats: [zip]",
		"project_name: " + binaryName,
	} {
		if !strings.Contains(lf(cfg), want) {
			t.Errorf(".goreleaser.yaml no longer contains %q; internal/update builds download names assuming it", want)
		}
	}
}
