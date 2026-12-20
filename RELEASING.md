# Releasing taskpick

A release is a Git tag of the form `vMAJOR.MINOR.PATCH` on `main`. Pushing the
tag starts the [Release workflow](.github/workflows/release.yml), which tests
the commit, builds the archives twice on two different machines, signs them,
publishes them as an **immutable** GitHub release, and checks the result. You do
not build or upload anything by hand.

There are three ways to get a tag onto `main`'s latest commit:

| Way | When | What you do |
| --- | --- | --- |
| **Automatic** | Every Thursday, 07:41 UTC | Nothing. A patch release goes out if code that ends up in the binary changed since the last release. |
| **On demand** | Any time | Actions → **Cut release** → *Run workflow*, and pick `patch`, `minor` or `major`. |
| **By hand** | A pre-release, or you prefer the command line | `git tag v1.2.3 && git push origin v1.2.3` from an up-to-date `main`. |

Each one ends in the same pipeline. Before the first release, do the
[one-time setup](#one-time-setup) below.

## Contents

- [Choosing the version](#choosing-the-version)
- [How each way works](#how-each-way-works)
- [What the pipeline does](#what-the-pipeline-does)
- [Verifying a release](#verifying-a-release)
- [Dependency updates](#dependency-updates)
- [One-time setup](#one-time-setup)
- [When something goes wrong](#when-something-goes-wrong)
- [Where things live](#where-things-live)

## Choosing the version

taskpick follows [semantic versioning](https://semver.org):

- **patch** (`v1.2.3` → `v1.2.4`): bug fixes, dependency updates, anything a
  user would not notice except that it works better.
- **minor** (`v1.2.3` → `v1.3.0`): a new flag, a new key binding, a new feature.
- **major** (`v1.2.3` → `v2.0.0`): something a script or habit could depend on
  changes or goes away: a flag is renamed, an exit status changes, `--print`
  output changes.

While the version is `v0.x`, a minor release may also contain breaking changes.

A tag with a suffix, such as `v1.3.0-rc.1`, is published as a **pre-release**. It
is not "latest", so `taskpick --self-update` and the *latest release* download
link ignore it; people ask for it by name (`--update-to=v1.3.0-rc.1`).

The release notes are the commit subjects since the previous release, grouped
into *Changes* and *Dependencies*. Write commit subjects that read well there.

## How each way works

### Automatic

[`cut-release.yml`](.github/workflows/cut-release.yml) runs every Thursday. It
looks at what changed since the newest stable tag, and does nothing unless a Go
file (other than tests), `go.mod`, `go.sum` or `.goreleaser.yaml` is different.
Documentation and CI changes alone do not cause a release. If the `CI passed`
check is not green on `main`'s latest commit it stops with an error, so a broken
commit never burns a version.

Dependency updates from Renovate land on Monday mornings, so Thursday's release
carries them.

To switch the weekly release off, set the repository variable `AUTO_RELEASE` to
`false` (Settings → Secrets and variables → Actions → Variables). Delete the
variable, or set it to anything else, to switch it back on.

Scheduled workflows stop running after 60 days without any repository
activity. If releases stop and the repository has been quiet, open Actions and
re-enable the workflow.

### On demand

Actions → **Cut release** → *Run workflow*, with `main` selected, and choose the
bump. The workflow works out the next version from the newest stable tag,
checks that CI passed on the latest commit, creates the tag and starts the
Release workflow on it. When no release exists yet, it creates `v0.1.0`.

### By hand

```sh
git switch main && git pull --ff-only
git tag v1.2.3
git push origin v1.2.3
```

Use this for pre-releases and for the first release (see
[the first release](#the-first-release)). The tag has to be on a commit that is
on `main`; the workflow refuses anything else. Tags are not signed, because the
release is what is attested, not the tag.

Why does "Cut release" start the Release workflow explicitly instead of letting
the tag do it? GitHub does not start workflows from events caused by the
workflow token, to prevent loops. A tag pushed with your own credentials does
start it.

## What the pipeline does

[`release.yml`](.github/workflows/release.yml), for a tag:

| Job | Runs on | What it does | Permissions |
| --- | --- | --- | --- |
| `checks` | Ubuntu | The tag is a valid version, and its commit is on `main`. | read |
| `ci` | | The whole CI suite, again, on this exact commit: lint, tests on Linux, macOS and Windows, `govulncheck`, workflow audits, a release dry run. | read |
| `build` | Ubuntu | [GoReleaser](https://goreleaser.com) builds the six archives and the checksums file. No cache is restored. | read |
| `reproduce` | macOS (a different OS and CPU) | Builds them again. The checksums must be identical to `build`'s. | read |
| `publish` | Ubuntu, `release` environment | Checks that the files are the ones the checksums list, attests them, creates a **draft** release, publishes it, then verifies it. | write, but runs no project code |

Only `publish` can write anything. The code that compiles taskpick runs in
`build` and `reproduce`, which hold a read-only token and cannot sign; `publish`
runs only the GitHub CLI and GitHub's own actions on the files they produced.
Every action in every workflow is pinned to a full commit SHA.

What that gives you:

- **Immutable.** The release is created as a draft, completed, and only then
  published. With
  [immutable releases](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)
  turned on, GitHub locks the tag and the assets at that moment and gives the
  release its own signed attestation. The last step of the workflow checks that
  this actually happened and fails loudly if it did not.
- **Reproducible.** The build has no clock, path or host in it: `CGO_ENABLED=0`,
  `-trimpath`, the version and nothing else stamped in, timestamps taken from the
  commit, and archives with fixed owners and modes. The `reproduce` job is the
  proof, on every release. Locally, `task repro` does the same on your machine:
  it builds from two fresh clones in different folders, time zones and umasks,
  and compares.
- **Attested.** Each archive has a [build provenance
  attestation](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds):
  a statement, signed through Sigstore with the workflow's identity, that this
  file was built from this commit by `release.yml`.
- **Self-updating.** `taskpick --self-update` downloads the archive for its
  platform from a release, and checks its SHA-256 against the release's
  `checksums.txt` before replacing itself. See
  [the README](README.md#updating) for what that does and does not prove.

To require a person to approve each release after the checks pass, add
*required reviewers* to the `release` environment (Settings → Environments).
The `publish` job then waits for approval, with everything already built.

## Verifying a release

Replace the version as needed. You need the [GitHub CLI](https://cli.github.com).

```sh
# The release is immutable and GitHub's own attestation for it checks out.
gh release verify v1.2.3 -R dbowling/taskpick

# A file you downloaded is exactly the one in that release.
gh release verify-asset v1.2.3 taskpick_1.2.3_linux_amd64.tar.gz -R dbowling/taskpick

# It was built from this repository's release workflow, from that tag.
gh attestation verify taskpick_1.2.3_linux_amd64.tar.gz -R dbowling/taskpick \
  --signer-workflow dbowling/taskpick/.github/workflows/release.yml \
  --source-ref refs/tags/v1.2.3

# Without the GitHub CLI: compare the checksum.
sha256sum --check --ignore-missing taskpick_1.2.3_checksums.txt
```

To see for yourself that the archives are reproducible, build the tag again and
compare. Any machine with Git and Go should do: the build does not depend on the
host, and the release pipeline itself checks that across Linux and macOS.

```sh
git clone https://github.com/dbowling/taskpick && cd taskpick
git checkout v1.2.3
go tool -modfile=tools/goreleaser/go.mod goreleaser release --clean --skip=publish
diff dist/taskpick_1.2.3_checksums.txt <(curl -sL \
  https://github.com/dbowling/taskpick/releases/download/v1.2.3/taskpick_1.2.3_checksums.txt)
```

No output means the two are the same. The Go toolchain in `go.mod`'s `toolchain`
line is used automatically; a different Go version makes different bytes, which
is why that line is pinned and Renovate keeps it current.

## Dependency updates

[Renovate](https://docs.renovatebot.com) (`renovate.json5`) keeps everything
current: the Go modules (taskpick's own, and the three tool modules under
`tools/`), the Go toolchain, GitHub Actions, and the tool versions written in
the workflows (golangci-lint, go-task, zizmor).

| Update | What happens |
| --- | --- |
| Minor and patch | Renovate opens a pull request on Monday mornings, grouped by kind. It **merges it by itself** once every check on the pull request has passed. |
| Major | A pull request is opened and waits for a person. |
| Go toolchain, patch | Merges by itself, without the usual 3-day wait: patch releases are security fixes. |
| Go toolchain, minor | Waits for a person: a new compiler changes the bytes that every release is made of. |
| `go` directive in `go.mod` | Never updated by the bot. It is the oldest Go that may build taskpick; raise it on purpose. |
| Vulnerability fix | Opened at once, ignoring the schedule and the wait. |

A new version has to be at least three days old before Renovate will touch it,
which keeps most yanked or hijacked releases out.

Auto-merging is only as safe as the checks behind it, so the checks are what the
test suite is for. A pull request has to pass `CI passed`, a single check that
fails if any of these did:

- lint (`golangci-lint`);
- the unit tests on **Linux, macOS and Windows**, with the race detector, and
  tests that drive the real UI through a terminal and the real `task` binary
  against real Taskfiles;
- tests that build the actual program and run it, and tests that run
  `--self-update` against a fake release server;
- `go mod tidy` and `go mod verify` finding nothing to change;
- `govulncheck`, which fails on a known vulnerability that the code really calls;
- a full GoReleaser run, a reproducibility check, and an install of every platform's
  archive through the self-updater;
- `actionlint`, `shellcheck` and `zizmor` over the workflows.

If any of that is red, Renovate leaves the pull request open.

Renovate merges by itself, rather than asking GitHub to (`platformAutomerge` is
off), because GitHub's auto-merge merges at once when no required check is
configured. That is also why the [setup](#one-time-setup) makes `CI passed`
required on `main`: it protects every other way of merging as well.

An update that passes CI is merged without a person reading it, and goes out in
the next weekly release. If that is more trust than you want for some
dependency, add a `packageRules` entry with `automerge: false` for it.

## One-time setup

Things only a repository admin can switch on. Nothing here is in the repository,
so nothing in the repository can check it for you. The first four matter most.

1. **Immutable releases.** Settings → General → Releases → *Immutable releases*
   (GitHub's [documentation](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)
   has the current wording of the setting). Without it the release is still created and attested, but the
   final verification step fails, and by then the release is public and the
   version is used up. Turn it on before the first release.
2. **Require `CI passed`.** Settings → Rules → Rulesets → new *branch* ruleset for
   `main`: *Require status checks to pass* with `CI passed` (the aggregate check
   from `ci.yml`), and *Require a pull request before merging* with zero required
   approvals if you work alone. Add *Block force pushes*. If you require approvals,
   add the Renovate app as a bypass actor, or it cannot merge its own pull
   requests.
3. **Install the Renovate app.** [github.com/apps/renovate](https://github.com/apps/renovate),
   for this repository only. It finds `renovate.json5` and skips the onboarding
   pull request. Settings → General → *Automatically delete head branches*
   keeps the branch list clean.
4. **Protect the tags.** A tag ruleset for `v*` with *Restrict updates* and
   *Restrict deletions*. Do not restrict creations: the Cut release workflow
   creates tags using the workflow token. Immutable releases already lock the tag of
   a published release; this also covers a tag whose release never got published.
5. *(Recommended)* Settings → Actions → General: workflow permissions
   *Read repository contents and packages permissions*; *Require actions to be
   pinned to a full-length commit SHA* (every workflow here already is); and
   approval required for pull requests from outside contributors.
6. *(Recommended)* Settings → Advanced Security: Dependabot alerts (Renovate reads them
   to find vulnerability fixes), secret scanning, and push protection.
7. *(Optional)* Settings → Environments → `release`: required reviewers, and
   *Deployment branches and tags* limited to the tag pattern `v*`.

### The first release

Make the first release a pre-release, to find out whether the setup above works
while a mistake is cheap:

```sh
git switch main && git pull --ff-only
git tag v0.1.0-rc.1 && git push origin v0.1.0-rc.1
```

Watch the *Release* run. When it is green, check the release page, run the
[verification](#verifying-a-release) commands against it, and try
`taskpick --self-update --update-to=v0.1.0-rc.1` from a build of another version.
Then cut the real `v0.1.0` with *Cut release* (it creates `v0.1.0` while no stable
release exists). The rc stays on the releases page, marked as a pre-release.

## When something goes wrong

**The Release run failed before `Publish`.** Nothing public exists. Fix the cause
and *Re-run failed jobs*. If the fix is a code change, merge it and cut the next
patch version; the tag of the failed run stays where it was. An administrator
can delete a tag that was never published, if the tag ruleset allows it.

**It failed in `Publish` or `Verify what was published`.** Read the error. The
usual cause is that *Immutable releases* is off (setup step 1). If the release
is already public it can no longer be changed: turn the setting on, and cut a
new version. *Re-run failed jobs* on the same tag refuses to touch a published
release, on purpose.

**A release is bad.** Do not try to fix it in place; releases cannot be edited.
Merge the fix and cut a new version. The new one becomes "latest", and
`taskpick --self-update` picks it up. To go back on one machine meanwhile, use
`taskpick --self-update --update-to=v1.2.2`.

**"Cut release" says CI has not passed.** The latest commit on `main` has a red
(or still running) `CI passed`. Fix `main` first. Run it again afterwards.

**"Cut release" made the tag but no Release run started.** Actions → *Release* →
*Run workflow*, choose the tag in the *Use workflow from* box, and run it.

**The `reproduce` job fails.** The two builds differ, so something in the build
depends on where it runs. That is a bug in the build, not something to retry: run
`task repro` locally to find it. A new `ldflags` value, a `{{ .Date }}` or
`{{ .Timestamp }}` in `.goreleaser.yaml`, or a tool that is not pinned are the
usual suspects.

**A scheduled run did nothing.** `cut-release` exits quietly when nothing that ends
up in the binary changed. Look at the run's summary for the reason.

## Where things live

| Path | What it is |
| --- | --- |
| `.github/workflows/ci.yml` | Everything checked on each pull request and push; also reused by the release. |
| `.github/workflows/release.yml` | Builds, attests, publishes and verifies a release. |
| `.github/workflows/cut-release.yml` | Picks the next version, tags it and starts the release. |
| `.github/release-notes-footer.md` | The install and verify text added to each release's notes. |
| `.goreleaser.yaml` | What is built, how it is packaged, how the changelog reads. |
| `tools/*/go.mod` | GoReleaser, actionlint and govulncheck, pinned as Go tool dependencies with their own `go.sum`, so there is no third-party install step. |
| `scripts/next-version.sh` | Works out the next tag. Tested by `scripts/test-next-version.sh`. |
| `scripts/check-reproducible.sh` | The local and CI reproducibility check (`task repro`). |
| `internal/update/` | `taskpick --self-update`. |
| `renovate.json5` | Dependency update policy. |

Most of what CI runs can be run on your machine with `task ci`. The macOS and
Windows test runs and the `zizmor` audit are CI only.
