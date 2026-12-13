// Package taskfile talks to the go-task binary: it lists tasks, fetches a
// task's summary and builds the command that runs one.
package taskfile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Task is one entry of `task --list-all --json`.
type Task struct {
	Name     string   `json:"name"`
	Task     string   `json:"task"`
	Desc     string   `json:"desc"`
	Summary  string   `json:"summary"`
	Aliases  []string `json:"aliases"`
	UpToDate bool     `json:"up_to_date"`
	Location Location `json:"location"`
}

// Location is where a task is defined.
type Location struct {
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Taskfile string `json:"taskfile"`
}

// List is the whole JSON document.
type List struct {
	Tasks    []Task `json:"tasks"`
	Location string `json:"location"`
}

// Runner holds how to call task: the binary and the flags that pick a Taskfile.
type Runner struct {
	Bin      string
	Dir      string
	Taskfile string
	Global   bool
}

// Args returns the flags shared by every call.
func (r Runner) Args() []string {
	var args []string
	if r.Dir != "" {
		args = append(args, "--dir", r.Dir)
	}
	if r.Taskfile != "" {
		args = append(args, "--taskfile", r.Taskfile)
	}
	if r.Global {
		args = append(args, "--global")
	}
	return args
}

func (r Runner) command(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, r.Bin, append(r.Args(), args...)...)
}

func (r Runner) output(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := r.command(ctx, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%s: %w", msg, err)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// List returns every task, with or without a description. Status checks are
// skipped so listing stays fast; up_to_date is then always false.
func (r Runner) List(ctx context.Context, withStatus bool) (List, error) {
	args := []string{"--list-all", "--json"}
	if !withStatus {
		args = append(args, "--no-status")
	}
	out, err := r.output(ctx, args...)
	if err != nil {
		return List{}, fmt.Errorf("listing tasks: %w", err)
	}
	return ParseList(out)
}

// ParseList decodes the output of `task --list-all --json`.
func ParseList(data []byte) (List, error) {
	var l List
	if err := json.Unmarshal(data, &l); err != nil {
		return List{}, fmt.Errorf("reading task list: %w", err)
	}
	return l, nil
}

// Details is what `task --summary` adds to the JSON listing.
type Details struct {
	Deps     []string
	Commands []string
}

// Details runs `task --summary NAME` and keeps its dependency and command lists.
func (r Runner) Details(ctx context.Context, name string) (Details, error) {
	out, err := r.output(ctx, "--color=false", "--summary", name)
	if err != nil {
		return Details{}, err
	}
	return ParseSummary(string(out)), nil
}

// ParseSummary pulls the "dependencies:" and "commands:" sections out of the
// text that `task --summary` prints. Lines of a multi-line command follow its
// " - " line unindented, so they are joined back onto it.
func ParseSummary(s string) Details {
	var (
		d       Details
		section *[]string
	)
	// go-task colours this output when CI or FORCE_COLOR is set. Details asks
	// for no colour, and escape codes are stripped here too for other callers.
	for line := range strings.Lines(ansi.Strip(s)) {
		line = strings.TrimRight(line, "\r\n")
		if isHeader(line) {
			switch line {
			case "dependencies:":
				section = &d.Deps
			case "commands:":
				section = &d.Commands
			default:
				section = nil
			}
			continue
		}
		if section == nil || strings.TrimSpace(line) == "" {
			continue
		}
		if item, ok := strings.CutPrefix(line, " - "); ok {
			*section = append(*section, item)
		} else if n := len(*section); n > 0 {
			(*section)[n-1] += "\n" + line
		}
	}
	return d
}

// isHeader reports whether line is a section header such as "commands:".
func isHeader(line string) bool {
	name, ok := strings.CutSuffix(line, ":")
	return ok && name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return (r < 'a' || r > 'z') && r != '_'
	})
}

// RunCommand returns the command that runs a task, with any extra arguments
// passed after `--` so the Taskfile can read them as CLI_ARGS.
func (r Runner) RunCommand(ctx context.Context, name string, cliArgs []string, dry bool) *exec.Cmd {
	args := []string{}
	if dry {
		args = append(args, "--dry")
	}
	args = append(args, name)
	if len(cliArgs) > 0 {
		args = append(append(args, "--"), cliArgs...)
	}
	return r.command(ctx, args...)
}

// FindBinary returns the first of the given names found on PATH. Some
// distributions ship go-task as "go-task" to avoid clashing with other tools.
func FindBinary(names ...string) (string, error) {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", errors.New("go-task not found on PATH (looked for " + strings.Join(names, ", ") + "); install it from https://taskfile.dev/installation/")
}
