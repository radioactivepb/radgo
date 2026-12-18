package widget

import "reflect"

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

	// Close is the accessible name of a Toast's close button.
	Close string // "Close"

	// The text-editing context menu of TextField, TextArea and
	// CodeEditor.
	Undo      string // "Undo"
	Redo      string // "Redo"
	Cut       string // "Cut"
	Copy      string // "Copy"
	Paste     string // "Paste"
	SelectAll string // "Select All"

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
}

// englishStrings is the default table.
var englishStrings = Strings{
	OK:                   "OK",
	Cancel:               "Cancel",
	Close:                "Close",
	Undo:                 "Undo",
	Redo:                 "Redo",
	Cut:                  "Cut",
	Copy:                 "Copy",
	Paste:                "Paste",
	SelectAll:            "Select All",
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
	Opacity:              "Opacity",
	Colour:               "Colour",
	Swatches:             "Swatches",
	Done:                 "Done",
	PickADate:            "Pick a date",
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
