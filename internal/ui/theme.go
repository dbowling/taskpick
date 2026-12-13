package ui

import (
	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
)

// styles holds every style the view uses, built for a light or dark terminal.
type styles struct {
	badge     lipgloss.Style
	path      lipgloss.Style
	count     lipgloss.Style
	rule      lipgloss.Style
	row       lipgloss.Style
	rowSel    lipgloss.Style
	match     lipgloss.Style
	matchSel  lipgloss.Style
	gutter    lipgloss.Style
	alias     lipgloss.Style
	aliasSel  lipgloss.Style
	rowDesc   lipgloss.Style
	fresh     lipgloss.Style
	empty     lipgloss.Style
	box       lipgloss.Style
	title     lipgloss.Style
	aka       lipgloss.Style
	desc      lipgloss.Style
	summary   lipgloss.Style
	label     lipgloss.Style
	dep       lipgloss.Style
	prompt    lipgloss.Style
	command   lipgloss.Style
	location  lipgloss.Style
	err       lipgloss.Style
	argsLabel lipgloss.Style
	input     textinput.Styles
	help      help.Styles
}

func newStyles(isDark bool) styles {
	ld := lipgloss.LightDark(isDark)
	var (
		accent  = ld(lipgloss.Color("#6D28D9"), lipgloss.Color("#A78BFA"))
		pink    = ld(lipgloss.Color("#DB2777"), lipgloss.Color("#F472B6"))
		text    = ld(lipgloss.Color("#1F2937"), lipgloss.Color("#E5E7EB"))
		subtle  = ld(lipgloss.Color("#4B5563"), lipgloss.Color("#C9CED6"))
		muted   = ld(lipgloss.Color("#9CA3AF"), lipgloss.Color("#6B7280"))
		faint   = ld(lipgloss.Color("#E5E7EB"), lipgloss.Color("#374151"))
		selBg   = ld(lipgloss.Color("#EDE9FE"), lipgloss.Color("#2E2A47"))
		green   = ld(lipgloss.Color("#15803D"), lipgloss.Color("#4ADE80"))
		code    = ld(lipgloss.Color("#1D4ED8"), lipgloss.Color("#93C5FD"))
		red     = ld(lipgloss.Color("#B91C1C"), lipgloss.Color("#F87171"))
		onBadge = lipgloss.Color("#FFFFFF")
	)

	row := lipgloss.NewStyle().Foreground(text)
	rowSel := row.Background(selBg).Foreground(accent).Bold(true)

	input := textinput.DefaultStyles(isDark)
	input.Focused.Prompt = lipgloss.NewStyle().Foreground(accent).Bold(true)
	input.Focused.Text = lipgloss.NewStyle().Foreground(text)
	input.Focused.Placeholder = lipgloss.NewStyle().Foreground(muted)
	input.Blurred = input.Focused
	input.Cursor.Color = pink

	return styles{
		badge:     lipgloss.NewStyle().Background(accent).Foreground(onBadge).Bold(true).Padding(0, 1),
		path:      lipgloss.NewStyle().Foreground(muted),
		count:     lipgloss.NewStyle().Foreground(accent),
		rule:      lipgloss.NewStyle().Foreground(faint),
		row:       row,
		rowSel:    rowSel,
		match:     row.Foreground(pink).Bold(true),
		matchSel:  rowSel.Foreground(pink),
		gutter:    lipgloss.NewStyle().Foreground(pink).Background(selBg),
		alias:     lipgloss.NewStyle().Foreground(muted),
		aliasSel:  lipgloss.NewStyle().Foreground(muted).Background(selBg),
		rowDesc:   lipgloss.NewStyle().Foreground(muted),
		fresh:     lipgloss.NewStyle().Foreground(green),
		empty:     lipgloss.NewStyle().Foreground(muted).Italic(true),
		box:       lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(faint).Padding(0, 1),
		title:     lipgloss.NewStyle().Foreground(accent).Bold(true),
		aka:       lipgloss.NewStyle().Foreground(muted),
		desc:      lipgloss.NewStyle().Foreground(text).Bold(true),
		summary:   lipgloss.NewStyle().Foreground(subtle),
		label:     lipgloss.NewStyle().Foreground(muted).Bold(true),
		dep:       lipgloss.NewStyle().Foreground(accent),
		prompt:    lipgloss.NewStyle().Foreground(pink),
		command:   lipgloss.NewStyle().Foreground(code),
		location:  lipgloss.NewStyle().Foreground(muted).Italic(true),
		err:       lipgloss.NewStyle().Foreground(red),
		argsLabel: lipgloss.NewStyle().Foreground(pink).Bold(true),
		input:     input,
		help:      help.DefaultStyles(isDark),
	}
}
