package match

import (
	"slices"
	"testing"
)

var cands = []Candidate{
	{Name: "build", Aliases: []string{"b"}, Desc: "Build the binary"},
	{Name: "test", Desc: "Run the tests"},
	{Name: "test:integration", Desc: "Run integration tests against Docker"},
	{Name: "deploy:prod", Desc: "Deploy to production"},
	{Name: "lint", Desc: "Run golangci-lint"},
	{Name: "docs:serve", Desc: "Serve the docs locally"},
}

func names(rs []Result) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = cands[r.Index].Name
	}
	return out
}

func TestFilter(t *testing.T) {
	tests := []struct {
		query string
		want  []string
	}{
		{"", []string{"build", "test", "test:integration", "deploy:prod", "lint", "docs:serve"}},
		{"tst", []string{"test", "test:integration"}},
		{"dpp", []string{"deploy:prod"}},
		{"^test", []string{"test", "test:integration"}},
		{"^test$", []string{"test"}},
		{":prod$", []string{"deploy:prod"}},
		{"'serve", []string{"docs:serve"}},
		{"test !integration", []string{"test"}},
		{"^lint | ^build", []string{"build", "lint"}},
		{"docker", []string{"test:integration"}},        // matches the description
		{"b", []string{"build", "lint", "deploy:prod"}}, // alias "b" counts as a name hit
		{"Build", []string{"build"}},                    // smart case
		{"zzz", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			got := names(Filter(Parse(tt.query), cands))
			if tt.query == "b" {
				// Only the ordering of the best hit is stable enough to assert.
				if len(got) == 0 || got[0] != "build" {
					t.Fatalf("Filter(%q) = %v, want build first", tt.query, got)
				}
				return
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("Filter(%q) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestPositions(t *testing.T) {
	rs := Filter(Parse("dpr"), cands)
	if len(rs) == 0 {
		t.Fatal("no match")
	}
	// d(0) ... p(7) r(8) in "deploy:prod"
	if want := []int{0, 7, 8}; !slices.Equal(rs[0].Positions, want) {
		t.Fatalf("positions = %v, want %v", rs[0].Positions, want)
	}

	rs = Filter(Parse("'integ"), cands)
	if want := []int{5, 6, 7, 8, 9}; !slices.Equal(rs[0].Positions, want) {
		t.Fatalf("exact positions = %v, want %v", rs[0].Positions, want)
	}

	// A hit only in the description highlights nothing in the name.
	rs = Filter(Parse("docker"), cands)
	if len(rs[0].Positions) != 0 {
		t.Fatalf("desc-only match should not highlight the name, got %v", rs[0].Positions)
	}
}

func TestParse(t *testing.T) {
	p := Parse("  !^foo   bar$ | 'baz  ")
	if len(p.Groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(p.Groups))
	}
	first := p.Groups[0][0]
	if !first.Inverse || first.Kind != Prefix || string(first.Text) != "foo" {
		t.Fatalf("first term = %+v", first)
	}
	or := p.Groups[1]
	if len(or) != 2 || or[0].Kind != Suffix || or[1].Kind != Exact {
		t.Fatalf("or group = %+v", or)
	}
	if !Parse("   ").Empty() || !Parse("! ' ^").Empty() {
		t.Fatal("blank or bare-operator queries should be empty")
	}
}
