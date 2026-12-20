// Package update replaces the running taskpick binary with a published release.
//
// Trust model: releases are immutable GitHub releases built by CI. The updater
// resolves the release tag, downloads the archive for this platform and the
// release's checksums.txt over HTTPS, and refuses to install anything whose
// SHA-256 digest is not listed there. The archive is never written anywhere
// until it has been verified, and the running binary is only touched at the very
// end, with an atomic rename. For a stronger check than "the release says so",
// verify the build provenance with `gh attestation verify` (see RELEASING.md).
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
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	// DefaultRepo is the GitHub repository releases are published to.
	DefaultRepo = "dbowling/taskpick"
	// DefaultBaseURL is where DefaultRepo lives.
	DefaultBaseURL = "https://github.com"

	binaryName = "taskpick"

	maxChecksumsSize = 1 << 20   // checksums.txt is a few hundred bytes
	maxArchiveSize   = 128 << 20 // release archives are around 5 MiB
	maxBinarySize    = 256 << 20 // what an archive may expand to
)

var (
	// ErrNotRelease means the running binary is not a tagged release (a source
	// build, say), so there is no version to compare against.
	ErrNotRelease = errors.New("not a release build")
	// ErrNoRelease means the repository has no published release to install.
	ErrNoRelease = errors.New("no release found")
)

// Updater downloads and installs releases. The zero value is not usable: set
// Repo and BaseURL (or use New).
type Updater struct {
	// Repo is "owner/name" on the host at BaseURL.
	Repo string
	// BaseURL is the web address of the host, without a trailing slash.
	BaseURL string
	// HTTP is the client to use. Nil gives a client with a timeout that never
	// follows a redirect from https to plain http.
	HTTP *http.Client
	// GOOS and GOARCH pick the release asset. They default to this platform.
	GOOS, GOARCH string
	// ExePath is the binary to replace. It defaults to the running executable,
	// with symlinks resolved.
	ExePath string
	// UserAgent is sent with every request.
	UserAgent string
	// Logf, when set, receives progress messages.
	Logf func(format string, args ...any)
}

// New returns an Updater for the official releases.
func New() *Updater {
	return &Updater{Repo: DefaultRepo, BaseURL: DefaultBaseURL}
}

// Result says what Update did.
type Result struct {
	// Current is the version that was running, Target the one asked for or found.
	Current, Target string
	// Path is the binary that was replaced; empty when nothing changed.
	Path string
	// Updated is false when the running version was already the right one.
	Updated bool
}

// Update installs target over the running binary. An empty target means the
// latest release, and then a release that is not newer than current is left
// alone. A named target is always installed, so it can also roll back.
func (u *Updater) Update(ctx context.Context, current, target string) (Result, error) {
	cur := normalize(current)
	if !semver.IsValid(cur) {
		return Result{}, fmt.Errorf("%w: version %q cannot be compared with a release", ErrNotRelease, current)
	}
	res := Result{Current: cur}

	explicit := target != ""
	tag := normalize(target)
	if explicit {
		if !isReleaseTag(tag) {
			return res, fmt.Errorf("%q is not a release version like v1.2.3", target)
		}
	} else {
		var err error
		if tag, err = u.Latest(ctx); err != nil {
			return res, err
		}
	}
	res.Target = tag

	if cmp := semver.Compare(tag, cur); cmp == 0 || (cmp < 0 && !explicit) {
		return res, nil
	}

	exe, err := u.exePath()
	if err != nil {
		return res, err
	}
	goos, goarch := u.goos(), u.goarch()
	version := strings.TrimPrefix(tag, "v")
	archive := fmt.Sprintf("%s_%s_%s_%s.tar.gz", binaryName, version, goos, goarch)
	if goos == "windows" {
		archive = strings.TrimSuffix(archive, ".tar.gz") + ".zip"
	}
	sums := fmt.Sprintf("%s_%s_checksums.txt", binaryName, version)

	// Create the destination first so that a read-only install location fails
	// before anything is downloaded.
	tmp, err := os.CreateTemp(filepath.Dir(exe), "."+filepath.Base(exe)+"-update-*")
	if err != nil {
		return res, fmt.Errorf("cannot write next to %s (it may need elevated permissions, or taskpick may be managed by a package manager): %w", exe, err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name()) // a no-op once it has been renamed into place
	}()

	u.logf("Updating taskpick %s → %s", cur, tag)
	sumData, err := u.fetch(ctx, u.assetURL(tag, sums), maxChecksumsSize)
	if err != nil {
		return res, fmt.Errorf("fetching %s: %w", sums, err)
	}
	want, err := checksumFor(sumData, archive)
	if err != nil {
		return res, fmt.Errorf("%s: %w", sums, err)
	}

	u.logf("Downloading %s", archive)
	data, err := u.fetch(ctx, u.assetURL(tag, archive), maxArchiveSize)
	if err != nil {
		return res, fmt.Errorf("fetching %s (is there a build for %s/%s?): %w", archive, goos, goarch, err)
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != want {
		return res, fmt.Errorf("checksum mismatch for %s: release lists %s, downloaded file is %s; nothing was changed",
			archive, want, hex.EncodeToString(sum[:]))
	}
	u.logf("Verified SHA-256 %s", want)

	bin := binaryName
	if goos == "windows" {
		bin += ".exe"
	}
	extract := extractTarGz
	if goos == "windows" {
		extract = extractZip
	}
	if err := extract(data, bin, tmp, maxBinarySize); err != nil {
		return res, fmt.Errorf("unpacking %s: %w", archive, err)
	}
	if err := tmp.Chmod(modeFor(exe)); err != nil {
		return res, err
	}
	if err := tmp.Close(); err != nil {
		return res, err
	}
	if err := replaceExecutable(tmp.Name(), exe, goos); err != nil {
		return res, fmt.Errorf("replacing %s: %w", exe, err)
	}
	res.Path, res.Updated = exe, true
	return res, nil
}

// Latest returns the tag of the newest published release. It follows what
// GitHub's /releases/latest page does, which skips drafts and pre-releases and,
// unlike the API, is not rate limited.
func (u *Updater) Latest(ctx context.Context) (string, error) {
	base, err := url.Parse(u.BaseURL)
	if err != nil {
		return "", err
	}
	client := *u.client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	req, err := u.newRequest(ctx, u.BaseURL+"/"+u.Repo+"/releases/latest")
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }() // read-only: nothing to lose if closing fails

	switch {
	case resp.StatusCode == http.StatusNotFound:
		return "", fmt.Errorf("%w for %s", ErrNoRelease, u.Repo)
	case resp.StatusCode < 300 || resp.StatusCode > 399:
		return "", fmt.Errorf("looking up the latest release: unexpected status %s", resp.Status)
	}
	loc, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("looking up the latest release: %w", err)
	}
	if loc.Host == base.Host && strings.TrimSuffix(loc.Path, "/") == "/"+u.Repo+"/releases" {
		// With nothing published, GitHub sends /releases/latest to the list page.
		return "", fmt.Errorf("%w for %s", ErrNoRelease, u.Repo)
	}
	prefix := "/" + u.Repo + "/releases/tag/"
	if loc.Host != base.Host || !strings.HasPrefix(loc.Path, prefix) {
		return "", fmt.Errorf("looking up the latest release: unexpected redirect to %s", loc.Redacted())
	}
	tag := strings.TrimPrefix(loc.Path, prefix)
	if !isReleaseTag(tag) {
		return "", fmt.Errorf("latest release %q is not a version like v1.2.3", tag)
	}
	return tag, nil
}

func (u *Updater) assetURL(tag, name string) string {
	return u.BaseURL + "/" + u.Repo + "/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(name)
}

// fetch reads a whole response body, giving up past limit bytes.
func (u *Updater) fetch(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	req, err := u.newRequest(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }() // read-only: nothing to lose if closing fails
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response is larger than the %d byte limit", limit)
	}
	return data, nil
}

func (u *Updater) newRequest(ctx context.Context, rawURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return nil, err
	}
	ua := u.UserAgent
	if ua == "" {
		ua = "taskpick-self-update"
	}
	req.Header.Set("User-Agent", ua)
	return req, nil
}

func (u *Updater) client() *http.Client {
	if u.HTTP != nil {
		return u.HTTP
	}
	return &http.Client{Timeout: 5 * time.Minute, CheckRedirect: refuseDowngrade}
}

// refuseDowngrade stops a redirect chain that starts on https from ending up on
// plain http, where the download could be read or altered in transit.
func refuseDowngrade(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("stopped after 5 redirects")
	}
	if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return fmt.Errorf("refusing to follow a redirect to %s", req.URL.Redacted())
	}
	return nil
}

func (u *Updater) exePath() (string, error) {
	if u.ExePath != "" {
		return u.ExePath, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

func (u *Updater) goos() string {
	if u.GOOS != "" {
		return u.GOOS
	}
	return runtime.GOOS
}

func (u *Updater) goarch() string {
	if u.GOARCH != "" {
		return u.GOARCH
	}
	return runtime.GOARCH
}

func (u *Updater) logf(format string, args ...any) {
	if u.Logf != nil {
		u.Logf(format, args...)
	}
}

// modeFor keeps the permissions of the binary being replaced exactly, so an
// update never makes it more accessible than it was. It only falls back to the
// usual 0755 when there is nothing to copy or the old file was not executable.
func modeFor(exe string) os.FileMode {
	if fi, err := os.Stat(exe); err == nil && fi.Mode().Perm()&0o111 != 0 {
		return fi.Mode().Perm()
	}
	return 0o755
}

// normalize gives a version a leading "v", the form tags and semver use.
func normalize(v string) string {
	v = strings.TrimSpace(v)
	if v != "" && !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	return v
}

// isReleaseTag reports whether tag is exactly vMAJOR.MINOR.PATCH with an
// optional pre-release suffix, the only shape the release workflow publishes.
func isReleaseTag(tag string) bool {
	return semver.IsValid(tag) && semver.Canonical(tag) == tag
}

// checksumFor finds name in the text of a checksums.txt, which lists
// "<sha256>  <file>" per line, and returns its lowercase hex digest.
func checksumFor(sums []byte, name string) (string, error) {
	var found string
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != name {
			continue
		}
		sum := strings.ToLower(fields[0])
		if raw, err := hex.DecodeString(sum); err != nil || len(raw) != sha256.Size {
			return "", fmt.Errorf("malformed checksum for %s", name)
		}
		if found != "" && found != sum {
			return "", fmt.Errorf("conflicting checksums for %s", name)
		}
		found = sum
	}
	if found == "" {
		return "", fmt.Errorf("no checksum listed for %s", name)
	}
	return found, nil
}

// extractTarGz copies the file called name from a .tar.gz into dst. Only an
// entry with exactly that name at the top level counts; entry names are never
// used as paths.
func extractTarGz(data []byte, name string, dst io.Writer, limit int64) error {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%s not found in archive", name)
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg || path.Clean(hdr.Name) != name {
			continue
		}
		return copyLimited(dst, tr, limit)
	}
}

// extractZip is extractTarGz for a .zip.
func extractZip(data []byte, name string, dst io.Writer, limit int64) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || path.Clean(f.Name) != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer func() { _ = rc.Close() }()
		return copyLimited(dst, rc, limit)
	}
	return fmt.Errorf("%s not found in archive", name)
}

func copyLimited(dst io.Writer, src io.Reader, limit int64) error {
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("file is larger than the %d byte limit", limit)
	}
	if n == 0 {
		return errors.New("file is empty")
	}
	return nil
}

// replaceExecutable moves the verified file at next over exe.
//
// Unix lets a running program's file be replaced by renaming over it, which is
// atomic. Windows refuses that, but allows a running executable to be renamed,
// so the old binary is moved aside first and put back if the swap fails.
func replaceExecutable(next, exe, goos string) error {
	if goos != "windows" {
		return os.Rename(next, exe)
	}
	old := exe + ".old"
	_ = os.Remove(old) // left over from an earlier update, no longer running
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	_ = os.Remove(old) // still running, so this usually fails; the next update tidies up
	return nil
}
