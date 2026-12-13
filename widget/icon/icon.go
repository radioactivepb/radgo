// Package icon is a set of line icons for widget.Button.Icon,
// widget.MenuItem.Icon, toolbars and search fields.
//
// The icons are drawn as vector strokes on a 24-unit grid with 2-unit
// round lines, so they stay sharp at any size and scale and take the
// colour the widget asks for (the text colour, or the accent text on a
// hovered menu item). Use them directly:
//
//	b := widget.NewIconButton(icon.Search, "Search", find)
//
// Every icon is just a widget.Icon, a function, so an app mixes these
// with its own drawings, bitmaps (widget.ImageIcon) or recoloured
// versions (widget.TintIcon) on an equal footing. Lookup finds an icon
// by its name, for toolbars configured from a settings file.
//
// Icons are drawn, not bitmaps, so there is nothing to load and nothing
// to free. They do not cover every need: for a brand logo or a file-type
// picture use widget.ImageIcon.
package icon

import (
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/internal/icons"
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
	ChevronLeft  = wrap(icons.ChevronLeft)  // back, previous
	ChevronRight = wrap(icons.ChevronRight) // forward, next, collapsed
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
	Undo         = wrap(icons.Undo)         // arrow turning back left
	Redo         = wrap(icons.Redo)         // arrow turning back right
	File         = wrap(icons.File)         // sheet with a folded corner
	FileText     = wrap(icons.FileText)     // sheet with lines: a document or note
	NewFile      = wrap(icons.NewFile)      // sheet with a plus
	Folder       = wrap(icons.Folder)       // folder
	Download     = wrap(icons.Download)     // arrow down onto a line: save, export
	Upload       = wrap(icons.Upload)       // arrow up from a line: import, share
	Bold         = wrap(icons.Bold)         // B
	Italic       = wrap(icons.Italic)       // slanted I
	Heading      = wrap(icons.Heading)      // H
	List         = wrap(icons.List)         // bulleted list
	Code         = wrap(icons.Code)         // angle brackets
	Link         = wrap(icons.Link)         // chain links
	Image        = wrap(icons.Image)        // picture frame with a hill
	Info         = wrap(icons.Info)         // i in a circle
	Warning      = wrap(icons.Warning)      // ! in a triangle
	Error        = wrap(icons.Error)        // cross in a circle
	Eye          = wrap(icons.Eye)          // eye: preview, show
	Star         = wrap(icons.Star)         // five-pointed star: favourite
	Tag          = wrap(icons.Tag)          // luggage tag: labels
	Clock        = wrap(icons.Clock)        // clock face: history, recent
	Calendar     = wrap(icons.Calendar)     // calendar sheet
	Sun          = wrap(icons.Sun)          // light theme
	Moon         = wrap(icons.Moon)         // dark theme
	Sidebar      = wrap(icons.Sidebar)      // window with a side panel: toggle the sidebar
)

var byName = func() map[string]widget.Icon {
	m := make(map[string]widget.Icon, len(icons.All))
	for _, e := range icons.All {
		m[e.Name] = wrap(e.Draw)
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
	out := make([]string, len(icons.All))
	for i, e := range icons.All {
		out[i] = e.Name
	}
	return out
}
