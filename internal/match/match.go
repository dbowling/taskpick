// Package match filters tasks the way fzf filters lines.
//
// Scoring uses fzf's own algorithm (github.com/junegunn/fzf/src/algo), and the
// query syntax follows fzf's extended search mode:
//
//	sbtrkt     fuzzy match
//	'wild      exact substring
//	^music     prefix
//	.mp3$      suffix
//	^build$    whole field equals
//	!fire      does not contain
//	!^music    does not start with
//	!.mp3$     does not end with
//	a | b      either term (OR binds tighter than the AND between terms)
//
// Each term is tried against the task name, its aliases and its description;
// the description only counts when the term appears in it as typed, so a few
// scattered letters don't match every sentence. Matching is smart-case: a
// term with an uppercase letter is case-sensitive.
package match

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/junegunn/fzf/src/algo"
	"github.com/junegunn/fzf/src/util"
)

var initOnce sync.Once

// Kind is how a term is compared with a field.
type Kind int

const (
	Fuzzy Kind = iota
	Exact
	Prefix
	Suffix
	Equal
)

// Term is one word of a query.
type Term struct {
	Text          []rune
	Kind          Kind
	Inverse       bool
	CaseSensitive bool
}

// Pattern is a parsed query: every group must match, and a group matches when
// any of its terms does.
type Pattern struct {
	Groups [][]Term
}

// Empty reports whether the pattern filters nothing out.
func (p Pattern) Empty() bool { return len(p.Groups) == 0 }

// Parse turns a query string into a Pattern.
func Parse(query string) Pattern {
	var (
		groups [][]Term
		orNext bool
	)
	for _, tok := range strings.Fields(query) {
		if tok == "|" {
			orNext = len(groups) > 0
			continue
		}
		t, ok := parseTerm(tok)
		if !ok {
			continue
		}
		if orNext {
			groups[len(groups)-1] = append(groups[len(groups)-1], t)
		} else {
			groups = append(groups, []Term{t})
		}
		orNext = false
	}
	return Pattern{Groups: groups}
}

func parseTerm(tok string) (Term, bool) {
	t := Term{Kind: Fuzzy}
	if rest, ok := strings.CutPrefix(tok, "!"); ok {
		t.Inverse, t.Kind, tok = true, Exact, rest
	}
	switch {
	case strings.HasPrefix(tok, "'"):
		t.Kind, tok = Exact, tok[1:]
	case strings.HasPrefix(tok, "^"):
		t.Kind, tok = Prefix, tok[1:]
	}
	if len(tok) > 1 && strings.HasSuffix(tok, "$") && !strings.HasSuffix(tok, `\$`) {
		if t.Kind == Prefix {
			t.Kind = Equal
		} else {
			t.Kind = Suffix
		}
		tok = tok[:len(tok)-1]
	}
	if tok == "" {
		return Term{}, false
	}
	t.CaseSensitive = strings.ContainsFunc(tok, unicode.IsUpper)
	if !t.CaseSensitive {
		tok = strings.ToLower(tok)
	}
	t.Text = algo.NormalizeRunes([]rune(tok))
	return t, true
}

// Candidate is what a term is matched against.
type Candidate struct {
	Name    string
	Aliases []string
	Desc    string
}

// Result is one candidate that matched.
type Result struct {
	// Index is the candidate's position in the input slice.
	Index int
	Score int
	// Positions are rune offsets in Name to highlight, ascending.
	Positions []int
}

// field weights: a hit in the name counts for more than one in the description.
const descDivisor = 2

type field struct {
	chars  util.Chars
	isName bool
	isDesc bool
	weight int // divisor
}

func fieldsOf(c Candidate) []field {
	fs := make([]field, 0, 2+len(c.Aliases))
	fs = append(fs, field{chars: util.RunesToChars([]rune(c.Name)), isName: true, weight: 1})
	for _, a := range c.Aliases {
		fs = append(fs, field{chars: util.RunesToChars([]rune(a)), weight: 1})
	}
	if c.Desc != "" {
		fs = append(fs, field{chars: util.RunesToChars([]rune(c.Desc)), isDesc: true, weight: descDivisor})
	}
	return fs
}

func matcherFor(k Kind) algo.Algo {
	switch k {
	case Exact:
		return algo.ExactMatchNaive
	case Prefix:
		return algo.PrefixMatch
	case Suffix:
		return algo.SuffixMatch
	case Equal:
		return algo.EqualMatch
	default:
		return algo.FuzzyMatchV2
	}
}

// matchTerm returns the best score for t across fields and, when the best hit
// is in the name, the positions to highlight.
func matchTerm(t Term, fs []field) (score int, pos []int, ok bool) {
	best := -1
	for _, f := range fs {
		fn := matcherFor(t.Kind)
		if f.isDesc && t.Kind == Fuzzy {
			// Scattered letters across a sentence match almost anything, so
			// descriptions only count when the term appears as typed.
			fn = algo.ExactMatchNaive
		}
		chars := f.chars
		res, p := fn(t.CaseSensitive, true, true, &chars, t.Text, f.isName, nil)
		if res.Start < 0 {
			continue
		}
		s := res.Score / f.weight
		if s > best {
			best, pos = s, nil
			if f.isName {
				pos = positions(res, p)
			}
		}
	}
	if best < 0 {
		return 0, nil, false
	}
	return best, pos, true
}

func positions(res algo.Result, p *[]int) []int {
	if p != nil && len(*p) > 0 {
		return slices.Clone(*p)
	}
	// Exact, prefix, suffix and equal matches report a range, not positions.
	out := make([]int, 0, res.End-res.Start)
	for i := res.Start; i < res.End; i++ {
		out = append(out, i)
	}
	return out
}

// Match scores a single candidate.
func (p Pattern) Match(c Candidate) (score int, pos []int, ok bool) {
	initOnce.Do(func() { algo.Init("default") })
	fs := fieldsOf(c)
	for _, group := range p.Groups {
		gScore, gPos, gOK := matchGroup(group, fs)
		if !gOK {
			return 0, nil, false
		}
		score += gScore
		pos = append(pos, gPos...)
	}
	slices.Sort(pos)
	return score, slices.Compact(pos), true
}

func matchGroup(group []Term, fs []field) (int, []int, bool) {
	for _, t := range group {
		s, pos, hit := matchTerm(t, fs)
		if t.Inverse {
			if !hit {
				return 0, nil, true
			}
			continue
		}
		if hit {
			return s, pos, true
		}
	}
	return 0, nil, false
}

// Filter returns the candidates that match p, best first. With an empty
// pattern every candidate is returned in its original order.
func Filter(p Pattern, cands []Candidate) []Result {
	out := make([]Result, 0, len(cands))
	for i, c := range cands {
		if p.Empty() {
			out = append(out, Result{Index: i})
			continue
		}
		if s, pos, ok := p.Match(c); ok {
			out = append(out, Result{Index: i, Score: s, Positions: pos})
		}
	}
	if !p.Empty() {
		// Like fzf: higher score first, then shorter name, then input order.
		slices.SortStableFunc(out, func(a, b Result) int {
			return cmp.Or(
				cmp.Compare(b.Score, a.Score),
				cmp.Compare(len(cands[a.Index].Name), len(cands[b.Index].Name)),
				cmp.Compare(a.Index, b.Index),
			)
		})
	}
	return out
}
