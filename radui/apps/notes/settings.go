package main

import (
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/encoding/toml"
	"git.radon.win/radon/radlib-go/v2/sys/dirs"
	"git.radon.win/radon/radui-go/v2/widget"
)

// Settings are the app's preferences, kept in settings.toml in the
// user's config folder (~/.config/radui-notes on Linux, ~/Library/
// Application Support/radui-notes on macOS). Missing keys keep their
// defaults, so old files keep working as settings are added.
type Settings struct {
	// NotesDir is the folder of notes; empty means Documents/Notes.
	NotesDir string `toml:"notes_dir"`
	// Theme is "system", "light" or "dark".
	Theme string `toml:"theme"`
	// FontSize is the body text size in logical pixels. It wins over
	// Look's font_size.
	FontSize float64 `toml:"font_size"`
	// Look restyles the app: a [look] table of design tokens such as
	// accent = "#009688", neutral, radius, density (see widget.Tokens).
	// An accent set here wins over the desktop's.
	Look widget.Tokens `toml:"look,omitzero"`
	// View is "split", "editor" or "preview".
	View string `toml:"view"`
	// Sidebar shows the notes list; SidebarRatio is its share of the width.
	Sidebar      bool    `toml:"sidebar"`
	SidebarRatio float64 `toml:"sidebar_ratio"`
	// SplitRatio is the editor's share of the editor and preview.
	SplitRatio float64 `toml:"split_ratio"`
	// Highlight colours the Markdown in the editor and code in the
	// preview.
	Highlight bool `toml:"highlight"`
	// SpellCheck underlines misspelled words in the editor.
	SpellCheck bool `toml:"spell_check"`
	// SpellLanguage is the dictionary to use, such as "en_GB"; empty
	// means the system language.
	SpellLanguage string `toml:"spell_language"`
	// ScrollSync keeps the editor and preview scrolled to the same place.
	ScrollSync bool `toml:"scroll_sync"`
	// EditorMonospace sets the editor in the monospace font.
	EditorMonospace bool `toml:"editor_monospace"`
	// AutosaveMillis is how long after the last keystroke a note is saved.
	AutosaveMillis int `toml:"autosave_ms"`
	// Tray shows an icon in the system tray.
	Tray bool `toml:"tray"`
	// LastNote is reopened at start.
	LastNote string `toml:"last_note"`
	// Tabs are the notes open in tabs, reopened at start.
	Tabs []string `toml:"tabs"`
	// Width and Height are the window size.
	Width  int `toml:"width"`
	Height int `toml:"height"`
}

// DefaultSettings returns the settings of a first start.
func DefaultSettings() Settings {
	return Settings{
		Theme: "system", FontSize: 14, View: "split",
		Sidebar: true, SidebarRatio: 0.24, SplitRatio: 0.5,
		AutosaveMillis: 800, Tray: true, ScrollSync: true, Highlight: true, SpellCheck: true, Width: 1100, Height: 720,
	}
}

// settingsPath returns where the settings live.
func settingsPath() string {
	return dirs.Default().App("radui-notes").ConfigFile("settings.toml")
}

// LoadSettings reads path; a missing file gives the defaults.
func LoadSettings(path string) (Settings, error) {
	s := DefaultSettings()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := toml.Unmarshal(b, &s); err != nil {
		return DefaultSettings(), err
	}
	s.fix()
	return s, nil
}

// fix replaces out-of-range values with defaults.
func (s *Settings) fix() {
	d := DefaultSettings()
	switch s.Theme {
	case "system", "light", "dark":
	default:
		s.Theme = d.Theme
	}
	switch s.View {
	case "split", "editor", "preview":
	default:
		s.View = d.View
	}
	if s.FontSize < 8 || s.FontSize > 40 {
		s.FontSize = d.FontSize
	}
	if s.SidebarRatio <= 0.05 || s.SidebarRatio >= 0.8 {
		s.SidebarRatio = d.SidebarRatio
	}
	if s.SplitRatio <= 0.05 || s.SplitRatio >= 0.95 {
		s.SplitRatio = d.SplitRatio
	}
	if s.AutosaveMillis < 100 {
		s.AutosaveMillis = d.AutosaveMillis
	}
	if s.Width < 400 || s.Height < 300 {
		s.Width, s.Height = d.Width, d.Height
	}
}

// Save writes the settings to path, creating its folder.
func (s Settings) Save(path string) error {
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// notesDir returns the folder of notes, defaulting to Documents/Notes.
func (s Settings) notesDir() string {
	if s.NotesDir != "" {
		if len(s.NotesDir) > 1 && s.NotesDir[:2] == "~/" {
			if home, err := os.UserHomeDir(); err == nil {
				return filepath.Join(home, s.NotesDir[2:])
			}
		}
		return s.NotesDir
	}
	return filepath.Join(dirs.Default().User(dirs.Documents), "Notes")
}
