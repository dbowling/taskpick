package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/dbowling/taskpick/internal/taskfile"
)

func testModel(t *testing.T, query string) Model {
	t.Helper()
	list := taskfile.List{
		Location: "/work/Taskfile.yml",
		Tasks: []taskfile.Task{
			{Name: "build", Desc: "Build the binary", Aliases: []string{"b"}, Location: taskfile.Location{Line: 3, Taskfile: "/work/Taskfile.yml"}},
			{Name: "test", Desc: "Run the tests"},
			{Name: "deploy:prod", Desc: "Deploy to production"},
			{Name: "lint"},
		},
	}
	m := New(context.Background(), Config{Runner: taskfile.Runner{Bin: "/nonexistent/task"}, List: list, Query: query})
	return send(m, tea.WindowSizeMsg{Width: 100, Height: 20})
}

func send(m Model, msgs ...tea.Msg) Model {
	for _, msg := range msgs {
		// Follow-up commands (cursor blinks, previews) are not run here.
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	return m
}

func typeText(s string) []tea.Msg {
	var msgs []tea.Msg
	for _, r := range s {
		msgs = append(msgs, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return msgs
}

var (
	enter = tea.KeyPressMsg{Code: tea.KeyEnter}
	tab   = tea.KeyPressMsg{Code: tea.KeyTab}
	esc   = tea.KeyPressMsg{Code: tea.KeyEscape}
	down  = tea.KeyPressMsg{Code: tea.KeyDown}
)

func TestTypingFilters(t *testing.T) {
	m := send(testModel(t, ""), typeText("tst")...)
	if got, want := m.Matches(), []string{"test"}; !slices.Equal(got, want) {
		t.Fatalf("matches = %v, want %v", got, want)
	}
	m = send(m, esc)
	if len(m.Matches()) != 4 {
		t.Fatalf("esc should clear the query, got %v", m.Matches())
	}
}

func TestInitialQuery(t *testing.T) {
	m := testModel(t, "^de")
	if got := m.Matches(); !slices.Equal(got, []string{"deploy:prod"}) {
		t.Fatalf("matches = %v", got)
	}
}

func TestEnterSelects(t *testing.T) {
	m := send(testModel(t, ""), down, enter)
	sel, ok := m.Selection()
	if !ok || sel.Task != "test" || len(sel.Args) != 0 {
		t.Fatalf("selection = %+v, %v", sel, ok)
	}
}

func TestArgsMode(t *testing.T) {
	m := send(testModel(t, "build"), tab)
	m = send(m, typeText(`-v "two words"`)...)
	m = send(m, enter)
	sel, ok := m.Selection()
	if !ok || sel.Task != "build" || !slices.Equal(sel.Args, []string{"-v", "two words"}) {
		t.Fatalf("selection = %+v, %v", sel, ok)
	}
}

func TestArgsModeBackOut(t *testing.T) {
	m := send(testModel(t, ""), tab, esc)
	if m.mode != modeFilter {
		t.Fatal("esc in args mode should return to the filter")
	}
	if _, ok := m.Selection(); ok {
		t.Fatal("nothing should be selected")
	}
}

func TestEscOnEmptyQuits(t *testing.T) {
	m := testModel(t, "")
	_, cmd := m.Update(esc)
	if cmd == nil {
		t.Fatal("expected a quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("expected tea.QuitMsg")
	}
}

func TestViewShowsListAndPreview(t *testing.T) {
	m := testModel(t, "")
	out := ansi.Strip(m.View().Content)
	for _, want := range []string{"taskpick", "4/4", "build", "deploy:prod", "Build the binary", "aka b", "Taskfile.yml:3"} {
		if !strings.Contains(out, want) {
			t.Errorf("view is missing %q:\n%s", want, out)
		}
	}
	for i, line := range strings.Split(out, "\n") {
		if w := ansi.StringWidth(line); w > 100 {
			t.Errorf("line %d is %d cells wide, more than the terminal", i, w)
		}
	}
	if n := strings.Count(out, "\n") + 1; n > 20 {
		t.Errorf("view is %d lines, taller than the terminal", n)
	}
}

func TestNarrowViewInlinesDescriptions(t *testing.T) {
	m := send(testModel(t, ""), tea.WindowSizeMsg{Width: 50, Height: 10})
	out := ansi.Strip(m.View().Content)
	if strings.Contains(out, "╭") {
		t.Fatal("narrow terminals should not draw the preview box")
	}
	if !strings.Contains(out, "Run the tests") {
		t.Fatalf("descriptions should be inline:\n%s", out)
	}
}

func TestNoMatches(t *testing.T) {
	m := testModel(t, "zzzz")
	if !strings.Contains(ansi.Strip(m.View().Content), "No matching tasks") {
		t.Fatal("expected the empty state")
	}
	m = send(m, enter)
	if _, ok := m.Selection(); ok {
		t.Fatal("enter with no matches should not select anything")
	}
}

func TestPreviewShowsCommands(t *testing.T) {
	m := testModel(t, "")
	m = send(m, detailsMsg{name: "build", details: taskfile.Details{
		Deps:     []string{"generate"},
		Commands: []string{"go build ./..."},
	}})
	out := ansi.Strip(m.View().Content)
	for _, want := range []string{"DEPENDS ON", "generate", "COMMANDS", "$ go build ./..."} {
		if !strings.Contains(out, want) {
			t.Errorf("preview is missing %q:\n%s", want, out)
		}
	}
}
