package widget

import (
	"reflect"
	"slices"
	"sync"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/intl/message"
)

// Strings holds the text radui itself shows or gives to assistive
// technology: button labels, context-menu items and accessibility
// names. Every field is a whole phrase, so a translation is free to
// change word order.
//
// radui ships translations for a core set of languages (see
// StringsFor), and a Root shows the one for its Locale. Root.SetStrings
// overrides any part of it; a field left empty keeps the locale's text,
// or English where radui has no translation, so an app overrides only
// the entries it translates.
//
// The fields that show a number (FindPosition, FindMatches,
// FindReplaced, TasksRunning, SaturationBrightnessValue) are ICU
// MessageFormat patterns, formatted by intl/message in the Root's
// locale, so they can choose plural forms and show numbers in the
// locale's digits; each names its arguments. They hold no dates, amounts
// of money or units, so a pattern can't either. A pattern that does not
// parse or format falls back to English.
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

	// A TitleBar's window buttons (Close is its close button).
	Minimize string // "Minimize"
	Maximize string // "Maximize"
	Restore  string // "Restore"

	// What a screen reader is told when a key maximizes an InnerWindow or
	// puts it back.
	//
	// Experimental: new in 1.5, may change in a minor release.
	Maximized string // "Maximized"
	// Experimental: new in 1.5, may change in a minor release.
	Restored string // "Restored"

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
	// regular expression does not compile.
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

	// FindBar counts, as MessageFormat patterns. FindPosition shows
	// which match is selected: arguments current and total (numbers)
	// and more ("+" when there are more than FindCountLimit matches,
	// else ""). FindMatches shows how many there are when none is
	// selected (count and more), and FindReplaced how many Replace All
	// replaced (count).
	FindPosition string // "{current, number} of {total, number}{more}"
	FindMatches  string // "{count, plural, one {#{more} match} other {#{more} matches}}"
	FindReplaced string // "{count, plural, other {# replaced}}"
	// CursorCount is what a screen reader says when a CodeEditor has more
	// or fewer cursors than before, a MessageFormat pattern with the
	// argument count.
	//
	// Experimental: new in 1.4.
	CursorCount string // "{count, plural, one {# cursor} other {# cursors}}"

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
	// NewTab is the name of a TabBar's "+" button.
	//
	// Experimental: new in 1.5.
	NewTab string // "New tab"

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
	// SaturationBrightnessValue is the accessible description of the
	// plane, as a MessageFormat pattern: arguments saturation and
	// brightness, fractions from 0 to 1.
	SaturationBrightnessValue string // "saturation {saturation, number, percent}, brightness {brightness, number, percent}"
	// Swatches is the accessible name of ColorPicker's swatch grid.
	Swatches string // "Swatches"

	// Done is the accessible name of a DocView task list checkbox
	// whose task has no text; others are named after their task.
	Done string // "Done"

	// PickADate is a DatePicker's Placeholder as NewDatePicker sets it.
	PickADate string // "Pick a date"

	// The messages under a DateField: for text that is not a date, and
	// for a day its calendar does not allow.
	//
	// Experimental: new in 1.5.
	NotADate       string // "Not a date"
	DateNotAllowed string // "This date cannot be chosen". Experimental.

	// LoadingImage names the task an AsyncImage runs to load its
	// picture (TaskOptions.Name), which a TaskView may show.
	LoadingImage string // "Loading image"

	// The accessible names of a TimePicker's fields.
	Hour      string // "Hour"
	Minute    string // "Minute"
	Second    string // "Second"
	DayPeriod string // "AM/PM"

	// Location is the accessible name of an editable Breadcrumb's text
	// field when neither Breadcrumb.EditLabel nor the bar's own name
	// gives one.
	Location string // "Location"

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

	// The controls over a video (widget/videoview): buttons, and what
	// their menus offer. Off stands for no subtitles.
	FullScreen       string // "Full screen"
	LeaveFullScreen  string // "Leave full screen"
	PlaybackSettings string // "Playback settings"
	Speed            string // "Speed"
	NormalSpeed      string // "Normal"
	AudioTrack       string // "Audio track"
	Subtitles        string // "Subtitles"
	Chapters         string // "Chapters"
	Off              string // "Off"

	// VideoPlayer is the accessible name of a playerview.PlayerView.
	//
	// Experimental: new in 1.5.
	VideoPlayer string // "Video player"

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

	// TasksRunning is a TaskView's status while more than one task runs
	// and its Text is nil, as a MessageFormat pattern: argument count.
	TasksRunning string // "{count, plural, one {# task} other {# tasks}}"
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

	// RichEditor: its format actions and their announcements, the
	// link menu items and the link editor's fields and button.
	RichBold             string // "Bold"
	RichItalic           string // "Italic"
	RichStrikethrough    string // "Strikethrough"
	RichCode             string // "Code"
	RichLink             string // "Link"
	RichHeading1         string // "Heading 1"
	RichHeading2         string // "Heading 2"
	RichHeading3         string // "Heading 3"
	RichParagraph        string // "Paragraph"
	RichNumberedList     string // "Numbered list"
	RichBulletedList     string // "Bulleted list"
	RichChecklist        string // "Checklist"
	RichQuote            string // "Quote"
	RichCodeBlock        string // "Code block"
	OpenLink             string // "Open Link"
	EditLink             string // "Edit Link"
	RemoveLink           string // "Remove Link"
	LinkText             string // "Text"
	LinkAddress          string // "Address"
	ApplyLink            string // "Apply"
	RichNotBold          string // "Not bold"
	RichNotItalic        string // "Not italic"
	RichNotStrikethrough string // "Not strikethrough"
	RichNotCode          string // "Not code"
	// RichEditor: the levels of heading its actions do not set, and a
	// checklist item ticked or unticked from the keyboard.
	RichHeading4       string // "Heading 4"
	RichHeading5       string // "Heading 5"
	RichHeading6       string // "Heading 6"
	RichTaskChecked    string // "Checked"
	RichTaskNotChecked string // "Not checked"
}

// englishStrings is the default table.
var englishStrings = Strings{
	OK:                        "OK",
	Cancel:                    "Cancel",
	Close:                     "Close",
	More:                      "More",
	Minimize:                  "Minimize",
	Maximize:                  "Maximize",
	Restore:                   "Restore",
	Maximized:                 "Maximized",
	Restored:                  "Restored",
	Remove:                    "Remove",
	BannerInformation:         "Information",
	BannerWarning:             "Warning",
	BannerError:               "Error",
	Rename:                    "Rename",
	Find:                      "Find",
	Replace:                   "Replace",
	ReplaceWith:               "Replace with",
	ReplaceAll:                "Replace All",
	MatchCase:                 "Match case",
	WholeWord:                 "Whole word",
	RegularExpression:         "Regular expression",
	PreviousMatch:             "Previous match",
	NextMatch:                 "Next match",
	ShowReplace:               "Show replace",
	HideReplace:               "Hide replace",
	FindAndReplace:            "Find and replace",
	NoResults:                 "No results",
	InvalidPattern:            "Invalid pattern",
	FindPosition:              "{current, number} of {total, number}{more}",
	FindMatches:               "{count, plural, one {#{more} match} other {#{more} matches}}",
	FindReplaced:              "{count, plural, other {# replaced}}",
	CursorCount:               "{count, plural, one {# cursor} other {# cursors}}",
	Undo:                      "Undo",
	Redo:                      "Redo",
	Cut:                       "Cut",
	Copy:                      "Copy",
	Paste:                     "Paste",
	SelectAll:                 "Select All",
	Clear:                     "Clear",
	ShowPassword:              "Show password",
	PreviousMonth:             "Previous month",
	NextMonth:                 "Next month",
	SortedAscending:           "sorted ascending",
	SortedDescending:          "sorted descending",
	Modified:                  "modified",
	NewTab:                    "New tab",
	CommandPalette:            "Command palette",
	CommandPlaceholder:        "Type a command",
	Command:                   "Command",
	Commands:                  "Commands",
	NoMatchingCommands:        "No matching commands",
	SaturationBrightness:      "Saturation and brightness",
	Hue:                       "Hue",
	GoToLine:                  "Go to line",
	GoToLinePlaceholder:       "Line or line:column",
	Suggestions:               "Suggestions",
	Opacity:                   "Opacity",
	Colour:                    "Colour",
	Swatches:                  "Swatches",
	SaturationBrightnessValue: "saturation {saturation, number, percent}, brightness {brightness, number, percent}",
	LoadingImage:              "Loading image",
	Done:                      "Done",
	PickADate:                 "Pick a date",
	NotADate:                  "Not a date",
	DateNotAllowed:            "This date cannot be chosen",
	StatusOnline:              "Online",
	StatusAway:                "Away",
	StatusBusy:                "Busy",
	StatusOffline:             "Offline",
	PlaybackPosition:          "Playback position",
	Play:                      "Play",
	Pause:                     "Pause",
	PreviousTrack:             "Previous track",
	NextTrack:                 "Next track",
	Mute:                      "Mute",
	Unmute:                    "Unmute",
	Volume:                    "Volume",
	FullScreen:                "Full screen",
	LeaveFullScreen:           "Leave full screen",
	PlaybackSettings:          "Playback settings",
	Speed:                     "Speed",
	NormalSpeed:               "Normal",
	AudioTrack:                "Audio track",
	Subtitles:                 "Subtitles",
	Chapters:                  "Chapters",
	Off:                       "Off",
	VideoPlayer:               "Video player",
	SearchSettings:            "Search settings",
	SettingsCategories:        "Categories",
	FilterShortcuts:           "Filter",
	Shortcut:                  "Shortcut",
	KeyboardShortcuts:         "Keyboard shortcuts",
	ChangeShortcut:            "Change",
	AddShortcut:               "Add",
	ClearShortcuts:            "Clear",
	ResetShortcuts:            "Reset",
	ResetAllShortcuts:         "Reset All",
	PressShortcut:             "Press a shortcut, or Escape to cancel",
	ShortcutConflict:          "(conflict)",
	ShortcutUsedBy:            "Also used by",
	TasksRunning:              "{count, plural, one {# task} other {# tasks}}",
	Differences:               "Differences",
	LineAdded:                 "Added",
	LineRemoved:               "Removed",
	Back:                      "Back",
	Next:                      "Next",
	Finish:                    "Finish",
	Retry:                     "Retry",
	Steps:                     "Steps",
	Navigation:                "Navigation",
	ToggleNavigation:          "Toggle navigation",
	Untitled:                  "Untitled",
	SaveChanges:               "Save changes?",
	UnsavedChangesLost:        "Your changes will be lost if you don't save them.",
	DontSave:                  "Don't Save",
	Save:                      "Save",
	SaveAs:                    "Save As…",
	NewDocument:               "New",
	OpenDocument:              "Open…",
	CouldNotOpen:              "Could not open the file",
	CouldNotSave:              "Could not save the file",
	EditCell:                  "Edit cell",
	Hour:                      "Hour",
	Minute:                    "Minute",
	Second:                    "Second",
	DayPeriod:                 "AM/PM",
	Location:                  "Location",
	RichBold:                  "Bold",
	RichItalic:                "Italic",
	RichStrikethrough:         "Strikethrough",
	RichCode:                  "Code",
	RichLink:                  "Link",
	RichHeading1:              "Heading 1",
	RichHeading2:              "Heading 2",
	RichHeading3:              "Heading 3",
	RichParagraph:             "Paragraph",
	RichNumberedList:          "Numbered list",
	RichBulletedList:          "Bulleted list",
	RichChecklist:             "Checklist",
	RichQuote:                 "Quote",
	RichCodeBlock:             "Code block",
	OpenLink:                  "Open Link",
	EditLink:                  "Edit Link",
	RemoveLink:                "Remove Link",
	LinkText:                  "Text",
	LinkAddress:               "Address",
	ApplyLink:                 "Apply",
	RichNotBold:               "Not bold",
	RichNotItalic:             "Not italic",
	RichNotStrikethrough:      "Not strikethrough",
	RichNotCode:               "Not code",
	RichHeading4:              "Heading 4",
	RichHeading5:              "Heading 5",
	RichHeading6:              "Heading 6",
	RichTaskChecked:           "Checked",
	RichTaskNotChecked:        "Not checked",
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

// StringsFor returns radui's built-in text for locale t: the table
// radui ships for t's language (and script, so zh-Hant does not get
// zh-Hans), with every field it lacks in English. A language radui has
// no table for gives English. Regions share their language's table
// (pt-PT gets pt, which is Brazilian Portuguese). An app that wants one
// table whatever the locale, such as English, passes it whole to
// Root.SetStrings: a table with no empty field hides the locale's.
//
// The tables cover de, es, fr, it, ja, nl, pl, pt, ru and zh-Hans.
func StringsFor(t locale.Tag) Strings {
	if tab := shippedStrings(t); tab != nil {
		return fillStrings(*tab, englishStrings)
	}
	return englishStrings
}

// shippedStrings finds the shipped table for t: by language and script,
// then by language alone when t's script is the language's usual one.
func shippedStrings(t locale.Tag) *Strings {
	lang, script := t.Language, t.Script
	if lang == "" || lang == "und" {
		return nil
	}
	if m, err := t.Maximize(); err == nil {
		script = m.Script
	}
	if tab := translations[lang+"-"+script]; tab != nil {
		return tab
	}
	if tab := translations[lang]; tab != nil {
		if m, err := (locale.Tag{Language: lang}).Maximize(); err == nil && m.Script == script {
			return tab
		}
	}
	return nil
}

// Strings returns the text radui shows in this Root's widgets: the
// table given to SetStrings, its empty fields filled from StringsFor
// the locale of the Root's text. That is the locale given to SetLocale,
// or until SetLocale is called the environment's messages locale
// (LANGUAGE, LC_ALL, LC_MESSAGES, LANG; see Root.Locale). A nil Root
// gives the English table.
func (r *Root) Strings() Strings {
	if r == nil {
		return englishStrings
	}
	if r.strTab == nil {
		s := StringsFor(r.textLocale())
		if r.strings != nil {
			s = fillStrings(*r.strings, s)
		}
		r.strTab = &s
	}
	return *r.strTab
}

// SetStrings overrides the text radui shows in this Root's widgets,
// such as to translate it for a language radui has no table for, or to
// change a few entries. Empty fields keep the text for the locale of
// the Root's text (see Strings and StringsFor); SetStrings(Strings{})
// drops every override and goes back to that locale's table.
// Widgets already showing pick up the new text, and everything is laid
// out again.
func (r *Root) SetStrings(s Strings) {
	r.strings, r.strTab = &s, nil
	r.notifyStrings()
}

// notifyStrings tells every widget that copies text from the table
// that it changed, runs the stringsHooks and lays everything out again.
func (r *Root) notifyStrings() {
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

// formatString formats the MessageFormat pattern pick chooses from w's
// Root's table in the locale of the Root's text, whose plural rules the
// table's patterns are written for (English and en for a widget in no
// tree). A pattern that fails, say one an app got wrong, falls back to
// the English one.
func formatString(w Widget, pick func(*Strings) string, args message.Args) string {
	r := w.WidgetBase().root
	tag := "en"
	if r != nil {
		tag = r.textLocale().String()
	}
	str := r.Strings()
	f := messageFormatter(tag)
	if s, err := f.Format(pick(&str), args); err == nil {
		return s
	}
	en := englishStrings
	s, _ := f.Format(pick(&en), args)
	return s
}

var (
	msgFmtMu sync.Mutex
	msgFmts  = map[string]*message.Formatter{}
)

// messageFormatter returns a cached Formatter for tag, or en's when tag
// has none. The cache keeps a few locales; past that it starts again.
func messageFormatter(tag string) *message.Formatter {
	msgFmtMu.Lock()
	defer msgFmtMu.Unlock()
	if f := msgFmts[tag]; f != nil {
		return f
	}
	f, err := plainMessage(tag, message.Options{})
	if err != nil {
		if f, err = plainMessage("en", message.Options{}); err != nil {
			panic("widget: no en message formatter: " + err.Error())
		}
	}
	if len(msgFmts) >= 16 {
		clear(msgFmts)
	}
	msgFmts[tag] = f
	return f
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
