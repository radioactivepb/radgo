package widget

import (
	"reflect"
	"slices"
)

// Strings holds the text radui itself shows or gives to assistive
// technology: button labels, context-menu items and accessibility
// names. Every field is a whole phrase, so a translation is free to
// change word order. Set a Root's table with Root.SetStrings; a field
// left empty keeps its English default, so an app overrides only the
// entries it translates.
//
// Labels an app passes in (a Dialog button, a Toast action, a
// DatePicker Placeholder it sets) are the app's own and are shown as
// given. A default label (a Dialog button given "", a DatePicker's
// first Placeholder) follows the table until the app changes it; one
// the app set to the very text of the default counts as unchanged and
// is still relabelled.
//
// New fields may be added in later minor releases, always with an
// English default, so build a Strings with named fields.
type Strings struct {
	// Dialog buttons: Alert, Confirm and Prompt, and AddCancelButton
	// given "".
	OK     string // "OK"
	Cancel string // "Cancel"

	// Close is the accessible name of the close button of a Toast, a
	// Banner and a FindBar. Cancel is also a TaskView's Cancel button.
	Close string // "Close"

	// More is the accessible name of a Toolbar's overflow button and of
	// a Breadcrumb's more button (when its MoreLabel is empty).
	More string // "More"
	// Remove is the accessible name of a Chip's remove button (when its
	// RemoveLabel is empty).
	Remove string // "Remove"

	// A Banner's accessible description, by kind.
	BannerInformation string // "Information"
	BannerWarning     string // "Warning"
	BannerError       string // "Error"

	// Rename is the accessible name of the inline rename field of a
	// List or Tree (BeginEdit).
	Rename string // "Rename"
	// EditCell is the accessible name of a Table's cell editor in a
	// column without a Title (Table.OnEdit).
	EditCell string // "Edit cell"

	// FindBar: the search field's placeholder and name, the replace
	// field's placeholder (Replace) and name, the buttons and toggles,
	// the bar's name, and the count shown when nothing matches or the
	// regular expression does not compile. Counts of matches ("3 of
	// 12", "12 matches", "2 replaced") are English for now (#268).
	Find              string // "Find"
	Replace           string // "Replace"
	ReplaceWith       string // "Replace with"
	ReplaceAll        string // "Replace All"
	MatchCase         string // "Match case"
	WholeWord         string // "Whole word"
	RegularExpression string // "Regular expression"
	PreviousMatch     string // "Previous match"
	NextMatch         string // "Next match"
	ShowReplace       string // "Show replace"
	HideReplace       string // "Hide replace"
	FindAndReplace    string // "Find and replace"
	NoResults         string // "No results"
	InvalidPattern    string // "Invalid pattern"

	// The text-editing context menu of TextField, TextArea and
	// CodeEditor.
	Undo      string // "Undo"
	Redo      string // "Redo"
	Cut       string // "Cut"
	Copy      string // "Copy"
	Paste     string // "Paste"
	SelectAll string // "Select All"

	// A TextField's buttons, for assistive technology: the clear button
	// (SetClearButton) and the reveal toggle of a password field
	// (SetRevealButton), which is also its context-menu item.
	Clear        string // "Clear"
	ShowPassword string // "Show password"

	// Calendar's month buttons, for assistive technology.
	PreviousMonth string // "Previous month"
	NextMonth     string // "Next month"

	// Accessibility descriptions of a Table's sorted column header and
	// a modified TabBar tab.
	SortedAscending  string // "sorted ascending"
	SortedDescending string // "sorted descending"
	Modified         string // "modified"

	// CommandPalette: its accessible name (when its Label is empty),
	// the search field's placeholder and name, the result list's name,
	// and the text shown when nothing matches.
	CommandPalette     string // "Command palette"
	CommandPlaceholder string // "Type a command"
	Command            string // "Command"
	Commands           string // "Commands"
	NoMatchingCommands string // "No matching commands"

	// CodeEditor: the go-to-line field's name and placeholder
	// (ShowGoToLine), and the completion list's name.
	GoToLine            string // "Go to line"
	GoToLinePlaceholder string // "Line or line:column"
	Suggestions         string // "Suggestions"

	// ColorPicker's accessible names: the saturation and brightness
	// plane, the hue and opacity sliders and the hex field.
	SaturationBrightness string // "Saturation and brightness"
	Hue                  string // "Hue"
	Opacity              string // "Opacity"
	Colour               string // "Colour"
	// Swatches is the accessible name of ColorPicker's swatch grid.
	Swatches string // "Swatches"

	// Done is the accessible name of a DocView task list checkbox.
	Done string // "Done"

	// PickADate is a DatePicker's Placeholder as NewDatePicker sets it.
	PickADate string // "Pick a date"

	// The accessible names of a TimePicker's fields.
	Hour      string // "Hour"
	Minute    string // "Minute"
	Second    string // "Second"
	DayPeriod string // "AM/PM"

	// An Avatar's accessible description, by status.
	StatusOnline  string // "Online"
	StatusAway    string // "Away"
	StatusBusy    string // "Busy"
	StatusOffline string // "Offline"

	// Media controls: a SeekBar's accessible name (when its Label is
	// empty), TransportControls' buttons and VolumeControl's mute
	// button and slider.
	PlaybackPosition string // "Playback position"
	Play             string // "Play"
	Pause            string // "Pause"
	PreviousTrack    string // "Previous track"
	NextTrack        string // "Next track"
	Mute             string // "Mute"
	Unmute           string // "Unmute"
	Volume           string // "Volume"

	// DiffView: its accessible name (when its Label is empty) and the
	// accessible descriptions of its added and removed lines.
	Differences string // "Differences"
	LineAdded   string // "Added"
	LineRemoved string // "Removed"
	// SettingsView: the search field's placeholder and name, and the
	// sidebar's name.
	SearchSettings     string // "Search settings"
	SettingsCategories string // "Categories"

	// ShortcutEditor: the filter field's placeholder and name, the
	// shortcut column's title (the command column's is Command), the
	// table's name, the buttons, the prompt shown while a shortcut is
	// recorded, the mark after shortcuts another action shares, and the
	// start of the line naming those actions ("Also used by: Save").
	FilterShortcuts   string // "Filter"
	Shortcut          string // "Shortcut"
	KeyboardShortcuts string // "Keyboard shortcuts"
	ChangeShortcut    string // "Change"
	AddShortcut       string // "Add"
	ClearShortcuts    string // "Clear"
	ResetShortcuts    string // "Reset"
	ResetAllShortcuts string // "Reset All"
	PressShortcut     string // "Press a shortcut, or Escape to cancel"
	ShortcutConflict  string // "(conflict)"
	ShortcutUsedBy    string // "Also used by"

	// Navigation: a PageStack's back button (also a Wizard's), a
	// Wizard's other buttons and its step list, and a NavView's
	// sidebar and the button that collapses it or opens it as a
	// drawer. Retry is the label of a Wizard's Next button after a
	// page's work failed.
	Back             string // "Back"
	Next             string // "Next"
	Finish           string // "Finish"
	Retry            string // "Retry"
	Steps            string // "Steps"
	Navigation       string // "Navigation"
	ToggleNavigation string // "Toggle navigation"
	// DocumentController: the name of a document never saved, the
	// "Save changes?" question, its explanation and buttons (Cancel
	// is the third), the File commands' labels (Actions), and the
	// titles of the alerts for a file that could not be opened or
	// saved.
	Untitled           string // "Untitled"
	SaveChanges        string // "Save changes?"
	UnsavedChangesLost string // "Your changes will be lost if you don't save them."
	DontSave           string // "Don't Save"
	Save               string // "Save"
	SaveAs             string // "Save As…"
	NewDocument        string // "New"
	OpenDocument       string // "Open…"
	CouldNotOpen       string // "Could not open the file"
	CouldNotSave       string // "Could not save the file"
}

// englishStrings is the default table.
var englishStrings = Strings{
	OK:                   "OK",
	Cancel:               "Cancel",
	Close:                "Close",
	More:                 "More",
	Remove:               "Remove",
	BannerInformation:    "Information",
	BannerWarning:        "Warning",
	BannerError:          "Error",
	Rename:               "Rename",
	Find:                 "Find",
	Replace:              "Replace",
	ReplaceWith:          "Replace with",
	ReplaceAll:           "Replace All",
	MatchCase:            "Match case",
	WholeWord:            "Whole word",
	RegularExpression:    "Regular expression",
	PreviousMatch:        "Previous match",
	NextMatch:            "Next match",
	ShowReplace:          "Show replace",
	HideReplace:          "Hide replace",
	FindAndReplace:       "Find and replace",
	NoResults:            "No results",
	InvalidPattern:       "Invalid pattern",
	Undo:                 "Undo",
	Redo:                 "Redo",
	Cut:                  "Cut",
	Copy:                 "Copy",
	Paste:                "Paste",
	SelectAll:            "Select All",
	Clear:                "Clear",
	ShowPassword:         "Show password",
	PreviousMonth:        "Previous month",
	NextMonth:            "Next month",
	SortedAscending:      "sorted ascending",
	SortedDescending:     "sorted descending",
	Modified:             "modified",
	CommandPalette:       "Command palette",
	CommandPlaceholder:   "Type a command",
	Command:              "Command",
	Commands:             "Commands",
	NoMatchingCommands:   "No matching commands",
	SaturationBrightness: "Saturation and brightness",
	Hue:                  "Hue",
	GoToLine:             "Go to line",
	GoToLinePlaceholder:  "Line or line:column",
	Suggestions:          "Suggestions",
	Opacity:              "Opacity",
	Colour:               "Colour",
	Swatches:             "Swatches",
	Done:                 "Done",
	PickADate:            "Pick a date",
	StatusOnline:         "Online",
	StatusAway:           "Away",
	StatusBusy:           "Busy",
	StatusOffline:        "Offline",
	PlaybackPosition:     "Playback position",
	Play:                 "Play",
	Pause:                "Pause",
	PreviousTrack:        "Previous track",
	NextTrack:            "Next track",
	Mute:                 "Mute",
	Unmute:               "Unmute",
	Volume:               "Volume",
	Differences:          "Differences",
	LineAdded:            "Added",
	LineRemoved:          "Removed",
	SearchSettings:       "Search settings",
	SettingsCategories:   "Categories",
	FilterShortcuts:      "Filter",
	Shortcut:             "Shortcut",
	KeyboardShortcuts:    "Keyboard shortcuts",
	ChangeShortcut:       "Change",
	AddShortcut:          "Add",
	ClearShortcuts:       "Clear",
	ResetShortcuts:       "Reset",
	ResetAllShortcuts:    "Reset All",
	PressShortcut:        "Press a shortcut, or Escape to cancel",
	ShortcutConflict:     "(conflict)",
	ShortcutUsedBy:       "Also used by",
	Back:                 "Back",
	Next:                 "Next",
	Finish:               "Finish",
	Retry:                "Retry",
	Steps:                "Steps",
	Navigation:           "Navigation",
	ToggleNavigation:     "Toggle navigation",
	Untitled:             "Untitled",
	SaveChanges:          "Save changes?",
	UnsavedChangesLost:   "Your changes will be lost if you don't save them.",
	DontSave:             "Don't Save",
	Save:                 "Save",
	SaveAs:               "Save As…",
	NewDocument:          "New",
	OpenDocument:         "Open…",
	CouldNotOpen:         "Could not open the file",
	CouldNotSave:         "Could not save the file",
	EditCell:             "Edit cell",
	Hour:                 "Hour",
	Minute:               "Minute",
	Second:               "Second",
	DayPeriod:            "AM/PM",
}

// fillStrings returns s with every empty field taken from def. It
// walks the fields by reflection so a new field needs only its
// declaration and its English entry.
func fillStrings(s, def Strings) Strings {
	v, d := reflect.ValueOf(&s).Elem(), reflect.ValueOf(def)
	for i := range v.NumField() {
		if f := v.Field(i); f.String() == "" {
			f.SetString(d.Field(i).String())
		}
	}
	return s
}

// Strings returns the text radui shows in this Root's widgets: the
// table given to SetStrings with its empty fields filled in English.
// A nil Root gives the English table.
func (r *Root) Strings() Strings {
	if r == nil || r.strings == nil {
		return englishStrings
	}
	return *r.strings
}

// SetStrings replaces the text radui shows in this Root's widgets, such
// as to translate it for the app's language. Empty fields keep their
// English text; SetStrings(Strings{}) restores English. Widgets already
// showing pick up the new text, and everything is laid out again.
func (r *Root) SetStrings(s Strings) {
	s = fillStrings(s, englishStrings)
	r.strings = &s
	var all []Widget
	if r.content != nil {
		all = append(all, r.content)
	}
	for _, l := range r.layers {
		all = append(all, l.Widget)
	}
	for _, w := range all {
		Walk(w, func(w Widget) bool {
			if c, ok := w.(stringsChanger); ok {
				c.stringsChanged()
			}
			return true
		})
	}
	for _, h := range slices.Clone(r.stringsHooks) {
		h.f()
	}
	r.relayoutAll()
}

// stringsOf returns w's Root's table, or English when w is in no tree.
func stringsOf(w Widget) Strings { return w.WidgetBase().root.Strings() }

// stringsChanger is a widget that copies text from its Root's Strings
// into fields or children when it joins a tree and when SetStrings
// changes the table.
type stringsChanger interface {
	stringsChanged()
}

// stringsHook is a function that runs after SetStrings; key identifies
// its owner for removal.
type stringsHook struct {
	key any
	f   func()
}

// removeStringsHook drops the hooks owned by key.
func (r *Root) removeStringsHook(key any) {
	r.stringsHooks = slices.DeleteFunc(r.stringsHooks, func(h stringsHook) bool { return h.key == key })
}
