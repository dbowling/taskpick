package ui

import "charm.land/bubbles/v2/key"

type keyMap struct {
	Up, Down          key.Binding
	PageUp, PageDown  key.Binding
	Run               key.Binding
	Args              key.Binding
	TogglePreview     key.Binding
	PreviewUp         key.Binding
	PreviewDown       key.Binding
	Clear             key.Binding
	Quit              key.Binding
	ArgsRun, ArgsBack key.Binding
}

// Movement keys follow fzf: arrows, ctrl+p/n and ctrl+k/j.
func defaultKeys() keyMap {
	return keyMap{
		Up:            key.NewBinding(key.WithKeys("up", "ctrl+p", "ctrl+k"), key.WithHelp("↑/↓", "move")),
		Down:          key.NewBinding(key.WithKeys("down", "ctrl+n", "ctrl+j")),
		PageUp:        key.NewBinding(key.WithKeys("pgup")),
		PageDown:      key.NewBinding(key.WithKeys("pgdown")),
		Run:           key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "run")),
		Args:          key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "run with args")),
		TogglePreview: key.NewBinding(key.WithKeys("ctrl+t"), key.WithHelp("ctrl+t", "preview")),
		PreviewUp:     key.NewBinding(key.WithKeys("shift+up", "alt+up"), key.WithHelp("shift+↑/↓", "scroll")),
		PreviewDown:   key.NewBinding(key.WithKeys("shift+down", "alt+down")),
		Clear:         key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "clear/quit")),
		Quit:          key.NewBinding(key.WithKeys("ctrl+c")),
		ArgsRun:       key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "run")),
		ArgsBack:      key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
	}
}

func (k keyMap) filterHelp(preview bool) []key.Binding {
	b := []key.Binding{k.Run, k.Args, k.Up}
	if preview {
		b = append(b, k.PreviewUp)
	}
	return append(b, k.TogglePreview, k.Clear)
}

func (k keyMap) argsHelp() []key.Binding {
	return []key.Binding{k.ArgsRun, k.ArgsBack}
}
