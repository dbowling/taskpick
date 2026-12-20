// Command taskpick is a fuzzy, fzf-style picker for go-task: it lists the tasks in
// your Taskfile, filters them as you type, previews what each one does and
// runs the one you pick.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/alecthomas/kong"

	"github.com/dbowling/taskpick/internal/taskfile"
	"github.com/dbowling/taskpick/internal/ui"
	"github.com/dbowling/taskpick/internal/update"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = ""

type cli struct {
	Query     string `short:"q" help:"Start with this filter query."`
	Dir       string `short:"d" type:"path" help:"Directory to look for a Taskfile in (passed to task --dir)."`
	Taskfile  string `short:"t" help:"Taskfile to use (passed to task --taskfile)."`
	Global    bool   `short:"g" help:"Use the global Taskfile in your home directory."`
	Print     bool   `short:"p" help:"Print the chosen task name instead of running it, like fzf."`
	Select1   bool   `short:"1" name:"select-1" help:"Skip the picker when the query matches exactly one task."`
	Status    bool   `short:"s" help:"Check which tasks are up to date (slower on big Taskfiles)."`
	NoPreview bool   `help:"Start with the preview pane hidden."`
	TaskBin   string `name:"task-bin" env:"TASKPICK_TASK_BIN" placeholder:"PATH" help:"go-task binary to use. Defaults to task, then go-task, on PATH."`

	SelfUpdate bool   `name:"self-update" help:"Replace this taskpick with the latest release and exit."`
	UpdateTo   string `name:"update-to" placeholder:"VERSION" help:"With --self-update, install this release (such as v0.2.0) instead of the latest. Can also roll back."`

	Version kong.VersionFlag `short:"v" help:"Print the version and exit."`

	Args []string `arg:"" optional:"" passthrough:"" help:"Arguments for the task, given after --. The Taskfile reads them as {{.CLI_ARGS}}."`
}

// Validate is called by kong once the flags are parsed.
func (c *cli) Validate() error {
	if c.UpdateTo != "" && !c.SelfUpdate {
		return errors.New("--update-to needs --self-update")
	}
	return nil
}

// kongOptions is shared with the tests, so they parse exactly as main does.
func kongOptions() []kong.Option {
	return []kong.Option{
		kong.Name("taskpick"),
		kong.Description("A fuzzy TUI picker for go-task. Type to filter, enter to run.\n\n" +
			"Query syntax (as in fzf): 'exact  ^prefix  suffix$  !not  a | b"),
		kong.Vars{"version": buildVersion()},
		kong.UsageOnError(),
	}
}

func main() {
	var c cli
	kctx := kong.Parse(&c, kongOptions()...)
	ctx := context.Background()
	var (
		code int
		err  error
	)
	if c.SelfUpdate {
		err = selfUpdate(ctx, update.New(), buildVersion(), c.UpdateTo, os.Stdout)
	} else {
		code, err = run(ctx, c, os.Stdout)
	}
	if err != nil {
		_, _ = lipgloss.Fprintln(os.Stderr, lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render("taskpick: ")+err.Error())
		if code == 0 {
			code = 1
		}
	}
	kctx.Exit(code)
}

// selfUpdate installs a release over the running binary and reports what it did
// to out. target is empty for the latest release.
func selfUpdate(ctx context.Context, u *update.Updater, current, target string, out io.Writer) error {
	u.UserAgent = "taskpick/" + current
	u.Logf = func(format string, args ...any) { _, _ = fmt.Fprintf(out, format+"\n", args...) }
	res, err := u.Update(ctx, current, target)
	switch {
	case errors.Is(err, update.ErrNotRelease):
		return fmt.Errorf("this is a development build (%s), not a release, so it cannot update itself; "+
			"install a release from https://github.com/%s/releases", current, update.DefaultRepo)
	case err != nil:
		return err
	case !res.Updated && target == "":
		_, _ = fmt.Fprintf(out, "taskpick %s is already the latest release.\n", res.Current)
	case !res.Updated:
		_, _ = fmt.Fprintf(out, "taskpick is already at %s.\n", res.Current)
	default:
		_, _ = fmt.Fprintf(out, "Updated %s from %s to %s.\n", res.Path, res.Current, res.Target)
	}
	return nil
}

// run does what the flags ask for and returns the exit code. out receives the
// task name printed by --print.
func run(ctx context.Context, c cli, out io.Writer) (int, error) {
	bin := c.TaskBin
	if bin == "" {
		var err error
		if bin, err = taskfile.FindBinary("task", "go-task"); err != nil {
			return 1, err
		}
	} else if p, err := exec.LookPath(bin); err == nil {
		bin = p
	} else {
		return 1, fmt.Errorf("task binary %q: %w", bin, err)
	}
	runner := taskfile.Runner{Bin: bin, Dir: c.Dir, Taskfile: c.Taskfile, Global: c.Global}

	list, err := runner.List(ctx, c.Status)
	if err != nil {
		return 1, err
	}

	model := ui.New(ctx, ui.Config{
		Runner:     runner,
		List:       list,
		Query:      c.Query,
		ShowStatus: c.Status,
		NoPreview:  c.NoPreview,
	})

	sel, ok := ui.Selection{}, false
	if matches := model.Matches(); c.Select1 && len(matches) == 1 {
		sel, ok = ui.Selection{Task: matches[0]}, true
	} else {
		opts := []tea.ProgramOption{}
		if c.Print {
			// Keep stdout clean for the task name, as fzf does.
			opts = append(opts, tea.WithOutput(os.Stderr))
		}
		final, err := tea.NewProgram(model, opts...).Run()
		if err != nil {
			return 1, err
		}
		sel, ok = final.(ui.Model).Selection()
	}
	if !ok {
		return 130, nil // nothing picked; same code fzf uses for "aborted"
	}

	// Kong keeps the "--" that starts the passthrough arguments.
	if len(c.Args) > 0 && c.Args[0] == "--" {
		c.Args = c.Args[1:]
	}
	sel.Args = append(sel.Args, c.Args...)
	if c.Print {
		_, _ = fmt.Fprintln(out, sel.Task)
		return 0, nil
	}

	cmd := runner.RunCommand(ctx, sel.Task, sel.Args, false)
	_, _ = lipgloss.Fprintln(os.Stderr, banner(cmd.Args))
	return execTask(cmd)
}

func banner(args []string) string {
	arrow := lipgloss.NewStyle().Foreground(lipgloss.Color("#A78BFA")).Bold(true).Render("▶")
	shown := []string{"task"}
	for _, a := range args[1:] {
		shown = append(shown, shellQuote(a))
	}
	return arrow + " " + lipgloss.NewStyle().Faint(true).Render(strings.Join(shown, " "))
}

// shellQuote quotes an argument for display when a shell would need it.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
