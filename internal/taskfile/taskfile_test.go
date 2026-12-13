package taskfile

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"
)

func TestParseList(t *testing.T) {
	data, err := os.ReadFile("testdata/list.json")
	if err != nil {
		t.Fatal(err)
	}
	l, err := ParseList(data)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tk := range l.Tasks {
		got = append(got, tk.Name)
	}
	// Internal tasks are not listed by go-task.
	if want := []string{"build", "multi", "nodesc", "test", "deploy:prod"}; !slices.Equal(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	b := l.Tasks[0]
	if b.Desc != "Build the binary" || !slices.Equal(b.Aliases, []string{"b"}) || b.Location.Line != 3 {
		t.Fatalf("build = %+v", b)
	}
}

func TestParseSummary(t *testing.T) {
	// The second fixture is what go-task prints with CI or FORCE_COLOR set.
	for _, fixture := range []string{"testdata/summary-multi.txt", "testdata/summary-multi-color.txt"} {
		t.Run(fixture, func(t *testing.T) {
			data, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			d := ParseSummary(string(data))
			if want := []string{"build", "test"}; !slices.Equal(d.Deps, want) {
				t.Fatalf("deps = %q, want %q", d.Deps, want)
			}
			want := []string{"echo one\necho two", "Task: test", `echo "args="`}
			if !slices.Equal(d.Commands, want) {
				t.Fatalf("commands = %q, want %q", d.Commands, want)
			}
		})
	}
}

func TestParseSummaryIgnoresAliases(t *testing.T) {
	d := ParseSummary("task: build\n\nBuild it.\n\naliases:\n - b\n\ncommands:\n - go build\n")
	if len(d.Deps) != 0 || !slices.Equal(d.Commands, []string{"go build"}) {
		t.Fatalf("got %+v", d)
	}
}

func TestRunCommand(t *testing.T) {
	r := Runner{Bin: "task", Dir: "/src", Taskfile: "Other.yml", Global: false}
	cmd := r.RunCommand(context.Background(), "build", []string{"-v", "./..."}, true)
	want := []string{"task", "--dir", "/src", "--taskfile", "Other.yml", "--dry", "build", "--", "-v", "./..."}
	if !slices.Equal(cmd.Args, want) {
		t.Fatalf("args = %q, want %q", cmd.Args, want)
	}
	cmd = Runner{Bin: "task", Global: true}.RunCommand(context.Background(), "x", nil, false)
	if want := []string{"task", "--global", "x"}; !slices.Equal(cmd.Args, want) {
		t.Fatalf("args = %q, want %q", cmd.Args, want)
	}
}

// TestAgainstTask runs the real binary when it is installed.
func TestAgainstTask(t *testing.T) {
	bin, err := FindBinary("task", "go-task")
	if err != nil {
		t.Skip(err)
	}
	r := Runner{Bin: bin, Dir: "testdata"}
	ctx := context.Background()
	l, err := r.List(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Tasks) != 5 {
		t.Fatalf("got %d tasks, want 5", len(l.Tasks))
	}
	d, err := r.Details(ctx, "multi")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Commands) != 3 {
		t.Fatalf("commands = %q", d.Commands)
	}
	out, err := r.RunCommand(ctx, "build", nil, false).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("run failed: %s", ee.Stderr)
		}
		t.Fatal(err)
	}
	if string(out) != "building\n" {
		t.Fatalf("output = %q", out)
	}
}
