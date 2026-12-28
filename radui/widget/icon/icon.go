// Package icon is a set of line icons for widget.Button.Icon,
// widget.MenuItem.Icon, toolbars and search fields.
//
// # Quick start
//
// Pass an icon to a button, a menu item or a toolbar:
//
//	b := widget.NewIconButton(icon.Search, "Search", find)
//
// The icons are drawn as vector strokes on a 24-unit grid with 2-unit
// round lines, so they stay sharp at any size and scale and take the
// colour the widget asks for (the text colour, or the accent text on a
// hovered menu item).
//
// Every icon is just a widget.Icon, a function, so an app mixes these
// with its own drawings, bitmaps (widget.ImageIcon) or recoloured
// versions (widget.TintIcon) on an equal footing. Lookup finds an icon
// by its name, for toolbars configured from a settings file.
//
// In a right-to-left layout (widget.Base.SetDirection) the icons that
// point along the reading direction are mirrored: Back, Forward, Undo
// and Redo (see widget.DirectionalIcon). All others, ChevronLeft and
// ChevronRight included, are drawn the same in both directions; the
// media icons (Play, SkipPrevious, SkipNext) are never mirrored, as
// media controls are not on any platform.
//
// Icons are drawn, not bitmaps, so there is nothing to load and nothing
// to free. They do not cover every need: for a brand logo or a file-type
// picture use widget.ImageIcon.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package icon

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/icons"
)

func wrap(f icons.Func) widget.Icon {
	return func(p *widget.Painter, r gfx.Rect, c gfx.Color) { f(p.Canvas, r, c) }
}

// The icons. Each draws centred in the square that fits its rectangle.
var (
	Add          = wrap(icons.Add)          // plus sign
	Remove       = wrap(icons.Remove)       // minus sign
	Close        = wrap(icons.Close)        // diagonal cross
	Check        = wrap(icons.Check)        // tick
	ChevronLeft  = wrap(icons.ChevronLeft)  // points left (Back follows the direction)
	ChevronRight = wrap(icons.ChevronRight) // points right (Forward follows the direction)
	ChevronUp    = wrap(icons.ChevronUp)    // collapse, move up
	ChevronDown  = wrap(icons.ChevronDown)  // expand, move down
	Menu         = wrap(icons.Menu)         // three bars: an app menu
	More         = wrap(icons.More)         // three dots in a row: more actions
	MoreVertical = wrap(icons.MoreVertical) // three dots stacked
	Search       = wrap(icons.Search)       // magnifying glass
	Settings     = wrap(icons.Settings)     // gear
	Refresh      = wrap(icons.Refresh)      // circular arrow
	Edit         = wrap(icons.Edit)         // pencil
	Delete       = wrap(icons.Delete)       // bin
	Copy         = wrap(icons.Copy)         // two overlapping sheets
	File         = wrap(icons.File)         // sheet with a folded corner
	FileText     = wrap(icons.FileText)     // sheet with lines: a document or note
	NewFile      = wrap(icons.NewFile)      // sheet with a plus
	Folder       = wrap(icons.Folder)       // folder
	Download     = wrap(icons.Download)     // arrow down onto a line: save, export
	Upload       = wrap(icons.Upload)       // arrow up from a line: import, share
	Bold         = wrap(icons.Bold)         // B
	Italic       = wrap(icons.Italic)       // slanted I
	// Strikethrough, NumberedList, Checklist and Quote are new in 0.3,
	// for RichEditor's format actions.
	Strikethrough = wrap(icons.Strikethrough) // S struck through
	Heading       = wrap(icons.Heading)       // H
	List          = wrap(icons.List)          // bulleted list
	NumberedList  = wrap(icons.NumberedList)  // list numbered 1, 2, 3
	Checklist     = wrap(icons.Checklist)     // list with tick boxes
	Quote         = wrap(icons.Quote)         // quotation marks
	Code          = wrap(icons.Code)          // angle brackets
	Link          = wrap(icons.Link)          // chain links
	Image         = wrap(icons.Image)         // picture frame with a hill
	Info          = wrap(icons.Info)          // i in a circle
	Warning       = wrap(icons.Warning)       // ! in a triangle
	Error         = wrap(icons.Error)         // cross in a circle
	Eye           = wrap(icons.Eye)           // eye: preview, show
	Star          = wrap(icons.Star)          // five-pointed star: favourite
	Tag           = wrap(icons.Tag)           // luggage tag: labels
	Clock         = wrap(icons.Clock)         // clock face: history, recent
	Calendar      = wrap(icons.Calendar)      // calendar sheet
	Sun           = wrap(icons.Sun)           // light theme
	Moon          = wrap(icons.Moon)          // dark theme
	Sidebar       = wrap(icons.Sidebar)       // window with a side panel: toggle the sidebar
	Play          = wrap(icons.Play)          // filled triangle pointing right
	Pause         = wrap(icons.Pause)         // two bars
	Stop          = wrap(icons.Stop)          // filled square
	SkipPrevious  = wrap(icons.SkipPrevious)  // triangle pointing left at a bar: previous track
	SkipNext      = wrap(icons.SkipNext)      // triangle pointing right at a bar: next track
	Volume        = wrap(icons.Volume)        // speaker with two sound waves
	VolumeLow     = wrap(icons.VolumeLow)     // speaker with one sound wave
	VolumeMute    = wrap(icons.VolumeMute)    // speaker with a cross: muted
	// FullScreen, LeaveFullScreen and Subtitles are new in 1.3.
	FullScreen      = wrap(icons.FullScreen)      // four corners pointing out
	LeaveFullScreen = wrap(icons.LeaveFullScreen) // four corners pointing in
	Subtitles       = wrap(icons.Subtitles)       // screen with lines of text at its foot
)

// Icons that point along the reading direction: mirrored in a
// right-to-left layout (see widget.DirectionalIcon). ChevronLeft and
// ChevronRight always point the way they say.
var (
	Back    = widget.DirectionalIcon(ChevronLeft, ChevronRight)          // toward the start: left, or right in a right-to-left layout
	Forward = widget.DirectionalIcon(ChevronRight, ChevronLeft)          // toward the end: next
	Undo    = widget.DirectionalIcon(wrap(icons.Undo), wrap(icons.Redo)) // arrow turning back toward the start
	Redo    = widget.DirectionalIcon(wrap(icons.Redo), wrap(icons.Undo)) // arrow turning back toward the end
)

// all lists every icon by name, in the order the gallery shows them:
// the internal set, with the directional ones in place of the drawings
// they choose between and Back and Forward after the chevrons.
var all = func() []struct {
	name string
	ic   widget.Icon
} {
	var out []struct {
		name string
		ic   widget.Icon
	}
	add := func(n string, ic widget.Icon) {
		out = append(out, struct {
			name string
			ic   widget.Icon
		}{n, ic})
	}
	for _, e := range icons.All {
		switch e.Name {
		case "undo":
			add(e.Name, Undo)
		case "redo":
			add(e.Name, Redo)
		default:
			add(e.Name, wrap(e.Draw))
		}
		if e.Name == "chevron-down" {
			add("back", Back)
			add("forward", Forward)
		}
	}
	return out
}()

var byName = func() map[string]widget.Icon {
	m := make(map[string]widget.Icon, len(all))
	for _, e := range all {
		m[e.name] = e.ic
	}
	return m
}()

// Lookup returns the icon with the given kebab-case name, such as
// "chevron-left" or "new-file", as Names lists them. It reports false,
// with a nil Icon, for a name it does not know.
func Lookup(name string) (widget.Icon, bool) {
	ic, ok := byName[name]
	return ic, ok
}

// Names returns every icon's name, grouped by use: arrows and
// controls, actions, files, text formatting, status and the rest.
func Names() []string {
	out := make([]string, len(all))
	for i, e := range all {
		out[i] = e.name
	}
	return out
}
