// Package ui is the Bubble Tea interface: a filter prompt, a task list and a
// preview of the highlighted task.
package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/dbowling/taskpick/internal/match"
	"github.com/dbowling/taskpick/internal/taskfile"
)

// Config is what the interface starts from.
type Config struct {
	Runner     taskfile.Runner
	List       taskfile.List
	Query      string
	ShowStatus bool
	// NoPreview starts with the preview pane hidden.
	NoPreview bool
}

// Selection is the task the user chose and any arguments they gave it.
type Selection struct {
	Task string
	Args []string
}

type mode int

const (
	modeFilter mode = iota
	modeArgs
)

// detailsMsg carries the result of `task --summary` for one task.
type detailsMsg struct {
	name    string
	details taskfile.Details
	err     error
}

type detailsState struct {
	loading bool
	details taskfile.Details
	err     error
}

// Model is the Bubble Tea model.
type Model struct {
	cfg     Config
	ctx     context.Context
	tasks   []taskfile.Task
	cands   []match.Candidate
	results []match.Result

	cursor, offset int
	previewOffset  int
	showPreview    bool

	mode    mode
	filter  textinput.Model
	args    textinput.Model
	argsErr string

	details map[string]*detailsState

	width, height int
	isDark        bool
	st            styles
	keys          keyMap
	help          help.Model

	selection *Selection
}

// New builds the model. ctx bounds the background `task --summary` calls.
func New(ctx context.Context, cfg Config) Model {
	m := Model{
		cfg:         cfg,
		ctx:         ctx,
		tasks:       cfg.List.Tasks,
		showPreview: !cfg.NoPreview,
		details:     map[string]*detailsState{},
		isDark:      true,
		keys:        defaultKeys(),
		help:        help.New(),
	}
	m.cands = make([]match.Candidate, len(m.tasks))
	for i, t := range m.tasks {
		m.cands[i] = match.Candidate{Name: t.Name, Aliases: t.Aliases, Desc: t.Desc}
	}

	m.filter = textinput.New()
	m.filter.Prompt = "❯ "
	m.filter.Placeholder = "filter tasks…   'exact  ^prefix  suffix$  !not  a | b"
	m.filter.SetValue(cfg.Query)
	m.filter.Focus()

	m.args = textinput.New()
	m.args.Prompt = "  args ❯ "
	m.args.Placeholder = "passed after --, read in the Taskfile as {{.CLI_ARGS}}"

	m.applyTheme()
	m.refilter()
	return m
}

// Selection returns the task chosen when the program ended, if any.
func (m Model) Selection() (Selection, bool) {
	if m.selection == nil {
		return Selection{}, false
	}
	return *m.selection, true
}

// Matches returns the names of the tasks the current query matches, best first.
func (m Model) Matches() []string {
	out := make([]string, len(m.results))
	for i, r := range m.results {
		out[i] = m.tasks[r.Index].Name
	}
	return out
}

func (m *Model) applyTheme() {
	m.st = newStyles(m.isDark)
	m.filter.SetStyles(m.st.input)
	argsStyles := m.st.input
	argsStyles.Focused.Prompt = m.st.argsLabel
	argsStyles.Blurred = argsStyles.Focused
	m.args.SetStyles(argsStyles)
	m.help.Styles = m.st.help
}

func (m *Model) refilter() {
	m.results = match.Filter(match.Parse(m.filter.Value()), m.cands)
	m.cursor, m.offset, m.previewOffset = 0, 0, 0
}

func (m Model) current() (taskfile.Task, bool) {
	if m.cursor < 0 || m.cursor >= len(m.results) {
		return taskfile.Task{}, false
	}
	return m.tasks[m.results[m.cursor].Index], true
}

// Init starts the cursor blinking, asks the terminal for its background colour
// and loads details for the first task.
func (m Model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, tea.RequestBackgroundColor, m.loadDetails())
}

// loadDetails returns a command fetching the highlighted task's summary, or
// nil when it is already loaded or the preview is hidden.
func (m Model) loadDetails() tea.Cmd {
	t, ok := m.current()
	if !ok || !m.showPreview {
		return nil
	}
	if _, seen := m.details[t.Name]; seen {
		return nil
	}
	m.details[t.Name] = &detailsState{loading: true}
	runner, ctx, name := m.cfg.Runner, m.ctx, t.Name
	return func() tea.Msg {
		d, err := runner.Details(ctx, name)
		return detailsMsg{name: name, details: d, err: err}
	}
}

// Update handles a message.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.help.SetWidth(msg.Width - 2)
		m.clampOffset()
		return m, nil

	case tea.BackgroundColorMsg:
		m.isDark = msg.IsDark()
		m.applyTheme()
		return m, nil

	case detailsMsg:
		m.details[msg.name] = &detailsState{details: msg.details, err: msg.err}
		return m, nil

	case tea.KeyPressMsg:
		if m.mode == modeArgs {
			return m.updateArgs(msg)
		}
		return m.updateFilter(msg)
	}

	// Anything else (cursor blinks and the like) goes to the focused input.
	var cmd tea.Cmd
	if m.mode == modeArgs {
		m.args, cmd = m.args.Update(msg)
	} else {
		m.filter, cmd = m.filter.Update(msg)
	}
	return m, cmd
}

func (m Model) updateFilter(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Quit):
		return m, tea.Quit
	case key.Matches(msg, m.keys.Clear):
		if m.filter.Value() == "" {
			return m, tea.Quit
		}
		m.filter.SetValue("")
		m.refilter()
		return m, m.loadDetails()
	case key.Matches(msg, m.keys.Up):
		return m.move(-1)
	case key.Matches(msg, m.keys.Down):
		return m.move(1)
	case key.Matches(msg, m.keys.PageUp):
		return m.move(-m.listHeight())
	case key.Matches(msg, m.keys.PageDown):
		return m.move(m.listHeight())
	case key.Matches(msg, m.keys.PreviewUp):
		m.previewOffset = max(0, m.previewOffset-1)
		return m, nil
	case key.Matches(msg, m.keys.PreviewDown):
		m.previewOffset++
		return m, nil
	case key.Matches(msg, m.keys.TogglePreview):
		m.showPreview = !m.showPreview
		return m, m.loadDetails()
	case key.Matches(msg, m.keys.Run):
		if t, ok := m.current(); ok {
			m.selection = &Selection{Task: t.Name}
			return m, tea.Quit
		}
		return m, nil
	case key.Matches(msg, m.keys.Args):
		if _, ok := m.current(); !ok {
			return m, nil
		}
		m.mode = modeArgs
		m.argsErr = ""
		m.filter.Blur()
		return m, m.args.Focus()
	}

	before := m.filter.Value()
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	if m.filter.Value() != before {
		m.refilter()
		return m, tea.Batch(cmd, m.loadDetails())
	}
	return m, cmd
}

func (m Model) updateArgs(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Quit):
		return m, tea.Quit
	case key.Matches(msg, m.keys.ArgsBack):
		m.mode = modeFilter
		m.args.Blur()
		return m, m.filter.Focus()
	case key.Matches(msg, m.keys.ArgsRun):
		args, err := SplitArgs(m.args.Value())
		if err != nil {
			m.argsErr = err.Error()
			return m, nil
		}
		t, _ := m.current()
		m.selection = &Selection{Task: t.Name, Args: args}
		return m, tea.Quit
	}
	var cmd tea.Cmd
	m.args, cmd = m.args.Update(msg)
	m.argsErr = ""
	return m, cmd
}

func (m Model) move(delta int) (tea.Model, tea.Cmd) {
	if len(m.results) == 0 {
		return m, nil
	}
	m.cursor = min(max(m.cursor+delta, 0), len(m.results)-1)
	m.previewOffset = 0
	m.clampOffset()
	return m, m.loadDetails()
}

// clampOffset scrolls the list so the cursor stays in view.
func (m *Model) clampOffset() {
	h := m.listHeight()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+h {
		m.offset = m.cursor - h + 1
	}
	m.offset = max(0, min(m.offset, len(m.results)-h))
}

// displayPath shortens the Taskfile path for the header.
func displayPath(p string) string {
	if p == "" {
		return ""
	}
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, p); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(p, home); ok {
			return "~" + rest
		}
	}
	return p
}
