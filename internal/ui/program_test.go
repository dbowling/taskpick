package ui

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/dbowling/taskpick/internal/taskfile"
)

// syncBuffer is an io.Writer that is safe to read while the program renders.
type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runProgram runs the model inside a real Bubble Tea program, feeding keys on
// its input as a terminal would, and returns the final model and everything it
// drew. Unlike the tests that call Update directly, this goes through the whole
// runtime: input parsing, the event loop, commands and the renderer. That is
// what a Bubble Tea upgrade can break.
func runProgram(t *testing.T, keys string) (Model, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	list := taskfile.List{Tasks: []taskfile.Task{
		{Name: "build", Desc: "Build the binary"},
		{Name: "test", Desc: "Run the tests"},
		{Name: "deploy:prod", Desc: "Deploy to production"},
	}}
	// The runner points nowhere, so loading a preview fails; the model has to
	// cope with that without any help.
	m := New(ctx, Config{Runner: taskfile.Runner{Bin: "/nonexistent/task"}, List: list})

	in, feed := io.Pipe()
	out := &syncBuffer{}
	p := tea.NewProgram(m,
		tea.WithContext(ctx),
		tea.WithInput(in),
		tea.WithOutput(out),
		tea.WithWindowSize(100, 20),
		tea.WithEnvironment([]string{"TERM=xterm-256color"}),
		tea.WithoutSignals(),
	)
	go func() {
		// Wait for the first full frame, so that what is drawn does not depend
		// on how the renderer happens to coalesce frames.
		for !strings.Contains(out.String(), "deploy:prod") {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		_, _ = io.WriteString(feed, keys)
	}()
	final, err := p.Run()
	if err != nil {
		t.Fatalf("program: %v\noutput so far:\n%s", err, out.String())
	}
	_ = feed.Close()
	return final.(Model), out.String()
}

func TestProgramPicksATask(t *testing.T) {
	m, out := runProgram(t, "tst\r")
	sel, ok := m.Selection()
	if !ok || sel.Task != "test" || len(sel.Args) != 0 {
		t.Fatalf("selection = %+v, %v", sel, ok)
	}
	if !strings.Contains(out, "build") {
		t.Errorf("the full list was never drawn:\n%s", out)
	}
}

func TestProgramPicksATaskWithArgs(t *testing.T) {
	m, _ := runProgram(t, "bu\t--race ./...\r")
	sel, ok := m.Selection()
	if !ok || sel.Task != "build" || strings.Join(sel.Args, " ") != "--race ./..." {
		t.Fatalf("selection = %+v, %v", sel, ok)
	}
}

func TestProgramQuitsWithoutASelection(t *testing.T) {
	for name, keys := range map[string]string{"ctrl+c": "\x03", "ctrl+c after typing": "bu\x03"} {
		t.Run(name, func(t *testing.T) {
			m, _ := runProgram(t, keys)
			if sel, ok := m.Selection(); ok {
				t.Fatalf("selection = %+v, want none", sel)
			}
		})
	}
}
