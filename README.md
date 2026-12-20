# taskpick

A fuzzy, fzf-style picker for [go-task](https://taskfile.dev). Run `taskpick` in a
directory with a Taskfile, type a few letters, read what the task does, and
press <kbd>enter</kbd> to run it.

<p align="center">
  <img src="docs/screenshots/filter.png" width="830"
       alt="taskpick filtering this repo's Taskfile with the query “te”: the list shows test and cover, and the preview pane shows the test task's description, command and location.">
</p>

- **Fuzzy filtering that behaves like fzf.** Scores come from fzf's own matching
  algorithm, and the query understands fzf's extended syntax.
- **A preview of each task:** its description, summary, aliases, dependencies,
  the commands it will run, and where it is defined.
- **Runs the task for real.** taskpick hands the terminal over to `task`, so
  prompts, colours, <kbd>ctrl+c</kbd> and the exit code all behave as if you
  had typed `task <name>` yourself.
- **Arguments too.** Press <kbd>tab</kbd> on a task to type arguments; they are
  passed after `--` and show up in the Taskfile as `{{.CLI_ARGS}}`.
- **Looks right in light and dark terminals**, and falls back to a one-column
  list with inline descriptions when the window is narrow.

### A closer look

Argument mode, opened with <kbd>tab</kbd>. Pressing <kbd>enter</kbd> here runs
`task test -- -run TestModel -v`:

<p align="center">
  <img src="docs/screenshots/args.png" width="830"
       alt="taskpick in argument mode: the prompt reads “test args ❯ -run TestModel -v” above the test task's preview.">
</p>

Matching is fuzzy, so `bld` finds `build`, with the matched letters picked
out. The colours follow your terminal, here a light one:

<p align="center">
  <img src="docs/screenshots/light.png" width="830"
       alt="taskpick in a light terminal with the query “bld”, showing the build task selected with its command in the preview.">
</p>

In a narrow window the preview gives way to a single column with each task's
description beside its name:

<p align="center">
  <img src="docs/screenshots/narrow.png" width="555"
       alt="taskpick in a 64-column terminal: all ten tasks listed with aliases and descriptions inline, and no preview pane.">
</p>

## Install

### Prebuilt binary

Download the archive for your system from the
[latest release](https://github.com/dbowling/taskpick/releases/latest). There
is one for Linux, macOS and Windows, each on amd64 and arm64, named
`taskpick_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows). Unpack it and put
`taskpick` somewhere on your `PATH`:

```sh
tar -xzf taskpick_<version>_linux_amd64.tar.gz taskpick
install taskpick ~/.local/bin/
```

Releases are immutable and every archive carries a signed build-provenance
attestation, so you can check where it came from before you run it. See
[Verifying a release](RELEASING.md#verifying-a-release). The macOS binaries are
not notarized: if Gatekeeper blocks one you downloaded in a browser, clear the
quarantine flag with `xattr -d com.apple.quarantine taskpick`.

Once taskpick is installed, [it can update itself](#updating).

### With mise

With [mise](https://mise.jdx.dev), using its Go backend:

```sh
mise use -g go:github.com/dbowling/taskpick@latest
mise use -g task        # go-task itself, if you don't have it yet
```

Or pin it in a project's `mise.toml`:

```toml
[tools]
go = "latest"
task = "latest"
"go:github.com/dbowling/taskpick" = "latest"
```

mise builds taskpick from source, so it needs Go 1.26 or newer. If mise
doesn't manage Go for you yet, `mise use -g go@latest` sets that up.

### With Go

```sh
go install github.com/dbowling/taskpick@latest
```

This compiles taskpick on your machine, so it needs Go 1.26 or newer. Go
fetches the exact toolchain `go.mod` asks for if yours is older.

A short alias saves typing:

```sh
alias tp=taskpick
```

taskpick needs go-task 3 on your `PATH`, as `task` or `go-task`
([install guide](https://taskfile.dev/installation/)).

## Usage

```sh
taskpick                    # pick from ./Taskfile.yml
taskpick -q deploy          # start with a query
taskpick -d ~/src/infra     # use another directory's Taskfile
taskpick -g                 # use your global Taskfile (~/Taskfile.yml)
taskpick -q '^lint$' -1     # run straight away when exactly one task matches
taskpick -- --dry-run       # pass arguments to whichever task you pick
task $(taskpick -p)         # just print the name, like fzf
```

| Key | Action |
| --- | --- |
| type | filter |
| <kbd>↑</kbd> <kbd>↓</kbd>, <kbd>ctrl+p</kbd> <kbd>ctrl+n</kbd>, <kbd>ctrl+k</kbd> <kbd>ctrl+j</kbd> | move |
| <kbd>pgup</kbd> <kbd>pgdn</kbd> | move a page |
| <kbd>enter</kbd> | run the highlighted task |
| <kbd>tab</kbd> | type arguments, then <kbd>enter</kbd> to run or <kbd>esc</kbd> to go back |
| <kbd>shift+↑</kbd> <kbd>shift+↓</kbd> | scroll the preview |
| <kbd>ctrl+t</kbd> | show or hide the preview |
| <kbd>esc</kbd> | clear the query, or quit when it is empty |
| <kbd>ctrl+c</kbd> | quit |

### Query syntax

The same as fzf's extended search. Terms separated by spaces must all match;
`|` means either.

| Term | Matches tasks that |
| --- | --- |
| `dply` | fuzzy-match `dply` |
| `'prod` | contain `prod` exactly |
| `^test` | start with `test` |
| `:prod$` | end with `:prod` |
| `^build$` | are exactly `build` |
| `!docs` | do not contain `docs` |
| `^lint \| ^fmt` | start with `lint` or `fmt` |

Each term is tried against the task's name, its aliases and its description.
Descriptions only count when the term appears in them as typed, so a couple of
letters don't match every sentence. A term with an uppercase letter is
case-sensitive.

### Flags

```text
  -q, --query=STRING       Start with this filter query.
  -d, --dir=STRING         Directory to look for a Taskfile in (passed to task --dir).
  -t, --taskfile=STRING    Taskfile to use (passed to task --taskfile).
  -g, --global             Use the global Taskfile in your home directory.
  -p, --print              Print the chosen task name instead of running it, like fzf.
  -1, --select-1           Skip the picker when the query matches exactly one task.
  -s, --status             Check which tasks are up to date (slower on big Taskfiles).
      --no-preview         Start with the preview pane hidden.
      --task-bin=PATH      go-task binary to use ($TASKPICK_TASK_BIN).
      --self-update        Replace this taskpick with the latest release and exit.
      --update-to=VERSION  With --self-update, install this release (such as
                           v0.2.0) instead of the latest. Can also roll back.
  -v, --version            Print the version and exit.
```

When you quit without picking anything, taskpick exits with status 130, as fzf
does. Otherwise the exit status is the task's own.

## Updating

```sh
taskpick --self-update                      # install the latest release
taskpick --self-update --update-to=v0.2.0   # install this one, newer or older
```

`--self-update` finds the latest release on GitHub, downloads the archive for
your system together with the release's `checksums.txt`, and checks the
archive's SHA-256 against it before anything is unpacked. Only then does it
replace the running binary, in place and keeping its permissions. On Linux and
macOS the swap is atomic, so an interrupted update leaves the old taskpick
intact. On Windows the old file is set aside first and put back if the swap
fails. Nothing is changed if any step fails, including when the directory the
binary lives in is not writable (run it with the privileges you installed
with).

The download is protected by HTTPS and by the release being immutable: once a
release is published, neither its archives nor its checksums can be changed or
replaced. The checksum catches a corrupt or truncated download. It does not, on
its own, prove who built the archive; for that, verify the build-provenance
attestation as described in [RELEASING.md](RELEASING.md#verifying-a-release).

It refuses to run in a development build (`taskpick --version` prints `dev`),
and it will not install a pre-release unless you name it with `--update-to`. If
you installed taskpick with a package manager, mise or `go install`, let that
tool update it instead so it stays in charge of the file.

## How it works

taskpick asks go-task for the task list with `task --list-all --json`, so it sees
exactly what `task` sees: includes, namespaces, aliases and `internal: true`
tasks (which stay hidden). The commands and dependencies in the preview come
from `task --summary <name>`, fetched in the background as you move and cached.
Running a task replaces the taskpick process with `task <name>` on Linux and
macOS, and runs it as a child process on Windows.

Built with actively maintained, open-source pieces:

- [Bubble Tea v2](https://github.com/charmbracelet/bubbletea),
  [Bubbles](https://github.com/charmbracelet/bubbles) and
  [Lip Gloss](https://github.com/charmbracelet/lipgloss) for the interface. The
  model, update and view split keeps the UI declarative: the view is a pure
  function of the state.
- [fzf](https://github.com/junegunn/fzf)'s `algo` package for scoring, so
  rankings match the fzf you already use.
- [Kong](https://github.com/alecthomas/kong) for flags, declared as a struct.

## Development

The repo's own [Taskfile](Taskfile.yml) is a good test bed:

```sh
task            # opens taskpick on this Taskfile, from source
task test       # tests, with the race detector
task lint       # golangci-lint
task build      # ./bin/taskpick
task smoke      # build it, then run the binary
task snapshot   # build all six release archives into ./dist, as a release would
task repro      # build them twice, in different folders, time zones and umasks, and compare
task ci         # everything CI runs
```

The tests include ones that run the real `task` binary, so install go-task
first. Without it they are skipped locally and fail in CI. Releases are cut by
a GitHub Actions workflow, and dependencies are kept current by Renovate. How
all of that works, and how to cut a release, is in [RELEASING.md](RELEASING.md).

## License

[MIT](LICENSE)
