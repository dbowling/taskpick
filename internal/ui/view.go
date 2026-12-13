package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/dbowling/taskpick/internal/taskfile"
)

const (
	// chromeLines is everything above and below the list: header, prompt,
	// info rule and help.
	chromeLines = 4
	// minSplitWidth is the narrowest terminal that still gets a side preview.
	minSplitWidth = 70
	gap           = 1
)

func (m Model) listHeight() int { return max(1, m.height-chromeLines) }

func (m Model) split() bool { return m.showPreview && m.width >= minSplitWidth }

// listWidth sizes the list to its longest entry, within limits.
func (m Model) listWidth() int {
	if !m.split() {
		return m.width
	}
	longest := 0
	for _, t := range m.tasks {
		longest = max(longest, lipgloss.Width(t.Name)+aliasWidth(t.Aliases))
	}
	return min(max(longest+6, 24), m.width*45/100)
}

// nameColumn is how wide the name (and alias) column is when descriptions are
// shown inline.
func (m Model) nameColumn(width int) int {
	longest := 0
	for _, t := range m.tasks {
		longest = max(longest, lipgloss.Width(t.Name)+aliasWidth(t.Aliases))
	}
	return min(longest, width/2)
}

func aliasWidth(aliases []string) int {
	if len(aliases) == 0 {
		return 0
	}
	return lipgloss.Width(strings.Join(aliases, ", ")) + 1
}

// View renders the screen.
func (m Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.WindowTitle = "taskpick"
	if m.width == 0 {
		return v
	}

	lw := m.listWidth()
	body := m.listView(lw)
	if m.split() {
		body = lipgloss.JoinHorizontal(lipgloss.Top, body, strings.Repeat(" ", gap), m.previewView(m.width-lw-gap))
	}

	v.Content = lipgloss.JoinVertical(lipgloss.Left,
		m.headerView(),
		m.promptView(),
		m.infoView(),
		body,
		m.helpView(),
	)
	return v
}

func (m Model) headerView() string {
	badge := m.st.badge.Render("taskpick")
	path := displayPath(m.cfg.List.Location)
	return ansi.Truncate(badge+" "+m.st.path.Render(path), m.width, "…")
}

func (m Model) promptView() string {
	if m.mode == modeArgs {
		t, _ := m.current()
		line := m.args.View()
		if m.argsErr != "" {
			line += "  " + m.st.err.Render(m.argsErr)
		}
		return ansi.Truncate(m.st.title.Render(t.Name)+line, m.width, "…")
	}
	return ansi.Truncate(m.filter.View(), m.width, "…")
}

// infoView is fzf's "matched/total ───" line.
func (m Model) infoView() string {
	count := m.st.count.Render(fmt.Sprintf("  %d/%d ", len(m.results), len(m.tasks)))
	return count + m.st.rule.Render(strings.Repeat("─", max(0, m.width-lipgloss.Width(count))))
}

func (m Model) helpView() string {
	if m.mode == modeArgs {
		return " " + m.help.ShortHelpView(m.keys.argsHelp())
	}
	return " " + m.help.ShortHelpView(m.keys.filterHelp(m.split()))
}

func (m Model) listView(width int) string {
	h := m.listHeight()
	lines := make([]string, 0, h)

	switch {
	case len(m.tasks) == 0:
		lines = append(lines, m.st.empty.Render("  No tasks in this Taskfile"))
	case len(m.results) == 0:
		lines = append(lines, m.st.empty.Render("  No matching tasks"))
	}

	end := min(m.offset+h, len(m.results))
	for i := m.offset; i < end; i++ {
		lines = append(lines, m.rowView(i, width))
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n"))
}

func (m Model) rowView(i, width int) string {
	r := m.results[i]
	t := m.tasks[r.Index]
	sel := i == m.cursor

	base, hit, alias := m.st.row, m.st.match, m.st.alias
	gutter := "  "
	if sel {
		base, hit, alias = m.st.rowSel, m.st.matchSel, m.st.aliasSel
		gutter = m.st.gutter.Render("▌") + base.Render(" ")
	}

	name := lipgloss.StyleRunes(t.Name, r.Positions, hit, base)
	var tail string
	if m.cfg.ShowStatus && t.UpToDate {
		tail += base.Render(" ") + m.st.fresh.Inherit(base).Render("✓")
	}
	if len(t.Aliases) > 0 {
		tail += alias.Render(" " + strings.Join(t.Aliases, ", "))
	}
	if !m.split() && t.Desc != "" {
		// Line descriptions up in a column after the longest name.
		used := lipgloss.Width(t.Name) + lipgloss.Width(ansi.Strip(tail))
		pad := max(2, m.nameColumn(width)-used+2)
		tail += base.Render(strings.Repeat(" ", pad)) + m.st.rowDesc.Inherit(base).Render(t.Desc)
	}

	line := ansi.Truncate(gutter+name+tail, width, "…")
	if pad := width - lipgloss.Width(line); pad > 0 {
		line += base.Render(strings.Repeat(" ", pad))
	}
	return line
}

func (m Model) previewView(width int) string {
	box := m.st.box
	innerW := width - box.GetHorizontalFrameSize()
	innerH := m.listHeight() - box.GetVerticalFrameSize()
	if innerW < 10 || innerH < 1 {
		return ""
	}

	t, ok := m.current()
	var content string
	if ok {
		content = m.previewContent(t, innerW)
	} else {
		content = m.st.empty.Render("Nothing selected")
	}

	lines := strings.Split(content, "\n")
	off := min(m.previewOffset, max(0, len(lines)-innerH))
	lines = lines[off:]
	if len(lines) > innerH {
		lines = lines[:innerH]
		lines[innerH-1] = m.st.location.Render("↓ shift+↓ for more")
	}
	return box.Width(width).Height(m.listHeight()).Render(strings.Join(lines, "\n"))
}

func (m Model) previewContent(t taskfile.Task, w int) string {
	wrap := lipgloss.NewStyle().Width(w)
	var b strings.Builder

	b.WriteString(m.st.title.Render(t.Name))
	if len(t.Aliases) > 0 {
		b.WriteString(m.st.aka.Render("  aka " + strings.Join(t.Aliases, ", ")))
	}
	if m.cfg.ShowStatus && t.UpToDate {
		b.WriteString(m.st.fresh.Render("  ✓ up to date"))
	}
	b.WriteString("\n\n")

	if t.Desc != "" {
		b.WriteString(wrap.Inherit(m.st.desc).Render(t.Desc) + "\n")
	} else {
		b.WriteString(m.st.empty.Render("No description") + "\n")
	}
	if s := strings.TrimSpace(t.Summary); s != "" && s != t.Desc {
		b.WriteString("\n" + wrap.Inherit(m.st.summary).Render(s) + "\n")
	}

	d := m.details[t.Name]
	switch {
	case d == nil || d.loading:
		b.WriteString("\n" + m.st.empty.Render("loading…") + "\n")
	case d.err != nil:
		b.WriteString("\n" + wrap.Inherit(m.st.err).Render(d.err.Error()) + "\n")
	default:
		if len(d.details.Deps) > 0 {
			deps := make([]string, len(d.details.Deps))
			for i, dep := range d.details.Deps {
				deps[i] = m.st.dep.Render(dep)
			}
			b.WriteString("\n" + m.st.label.Render("DEPENDS ON") + "\n")
			b.WriteString(wrap.Render(strings.Join(deps, m.st.aka.Render(" · "))) + "\n")
		}
		if len(d.details.Commands) > 0 {
			b.WriteString("\n" + m.st.label.Render("COMMANDS") + "\n")
			for _, c := range d.details.Commands {
				b.WriteString(m.commandView(c, w) + "\n")
			}
		}
	}

	if loc := t.Location; loc.Taskfile != "" {
		b.WriteString("\n" + m.st.location.Render(fmt.Sprintf("%s:%d", displayPath(loc.Taskfile), loc.Line)))
	}
	return b.String()
}

// commandView renders one command with a "$" prompt, wrapping long lines
// under a hanging indent.
func (m Model) commandView(cmd string, w int) string {
	body := lipgloss.NewStyle().Width(max(1, w-2)).Inherit(m.st.command).Render(cmd)
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		prefix := "  "
		if i == 0 {
			prefix = m.st.prompt.Render("$ ")
		}
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}
