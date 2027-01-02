package widget

import (
	"weak"

	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget/internal/fonthook"
)

// A laid-out text, a face and a theme each hold their fonts, and a font
// holds its whole file: some 33 MB a theme on a desktop. A widget that
// keeps one of them lets go of it in releaseFonts, which is called when
// its theme may have changed and when it leaves its Root's tree. A widget
// that is not shown (on a tab not selected, a closed toast) would
// otherwise keep the fonts until it is shown again, which may be never
// (#352). What releaseFonts drops is made again when next needed.
//
// ThemeChanged is not enough for this: it is not called for a widget
// that left the tree, and it only has to make the next layout new, not
// drop the old one.
type fontHolder interface{ releaseFonts() }

// faceID names a face without keeping it, and so its fonts, in memory.
type faceID = weak.Pointer[text.Face]

// releaseFonts has w let go of what it keeps that holds a font.
func releaseFonts(w Widget) {
	if h, ok := w.(fontHolder); ok {
		h.releaseFonts()
	}
	if f := w.WidgetBase().release; f != nil {
		f()
	}
}

func init() {
	fonthook.OnRelease = func(w any, release func()) {
		w.(Widget).WidgetBase().release = release
	}
}

func (l *Label) releaseFonts()            { l.layout, l.layoutOK = nil, false }
func (b *Button) releaseFonts()           { b.lay = nil }
func (t *toggle) releaseFonts()           { t.lay = nil }
func (b *Badge) releaseFonts()            { b.lay = nil }
func (c *Chip) releaseFonts()             { c.lay = nil }
func (a *Avatar) releaseFonts()           { a.lay = nil }
func (t *tooltip) releaseFonts()          { t.lay = nil }
func (t *Tabs) releaseFonts()             { t.lays = nil }
func (b *MenuBar) releaseFonts()          { b.lays = nil }
func (m *menu) releaseFonts()             { m.lays, m.keys = nil, nil }
func (r *navRow) releaseFonts()           { r.lay, r.blay = nil, nil }
func (s *wizardSteps) releaseFonts()      { s.lays = nil }
func (t *TabBar) releaseFonts()           { t.ThemeChanged() }
func (s *SegmentedControl) releaseFonts() { s.ThemeChanged() }
func (b *Breadcrumb) releaseFonts()       { b.ThemeChanged() }
func (c *CodeEditor) releaseFonts()       { c.ThemeChanged() }
func (d *DiffView) releaseFonts() {
	d.ThemeChanged()
	d.cacheFace = nil
}
func (t *RichText) releaseFonts()  { t.lay, t.acc = nil, richTextAccess{} }
func (l *List) releaseFonts()      { l.textCache, l.cacheFace = nil, nil }
func (t *Tree[N]) releaseFonts()   { t.List.releaseFonts(); t.labels = nil }
func (g *GridView) releaseFonts()  { g.textCache, g.cacheFace = nil, nil }
func (t *Table) releaseFonts()     { t.cells, t.cellFace = nil, nil }
func (f *TextField) releaseFonts() { f.ed.releaseFonts() }
func (a *TextArea) releaseFonts()  { a.ed.releaseFonts() }
func (s *SeekBar) releaseFonts()   { s.face = nil }

// releaseFonts is where a ScrollView hears of new fonts before they move
// its content: it notes where a document's reader is.
func (sv *ScrollView) releaseFonts() { sv.holdPlace() }

// releaseFonts drops the editor's layouts, unless the editor still has
// the face they were made with: reshaping a long text for a theme that
// only changed colours is work for nothing. current lays the text out
// again for what reads the layout before the next frame.
func (ed *editor) releaseFonts() {
	if ed.owner.Theme() != nil && ed.pcache.face == ed.face() {
		return
	}
	if ed.releasing != nil {
		ed.releasing()
	}
	if ed.lay != nil {
		ed.dropped = true
	}
	ed.lay, ed.layOK = nil, false
	ed.pcache.face, ed.pcache.m = nil, nil
}

// current returns the layout, nil before the text was first laid out.
// One that releaseFonts dropped is made again, at the width it had.
func (ed *editor) current() *paraLayout {
	if ed.lay == nil && ed.dropped && ed.owner.Theme() != nil {
		return ed.layout(ed.layW)
	}
	return ed.lay
}

// textKeeper is a widget whose text may be long: TextArea, and what
// embeds one.
type textKeeper interface{ keptText() *editor }

func (a *TextArea) keptText() *editor { return &a.ed }

// keepText reports whether w, which is leaving r's tree, may keep its
// text laid out. Widgets come and go often: a Dock takes a panel's
// content out when another tab is picked, and laying out a megabyte of
// text again each time would hold the window up for a second. So the text
// stays laid out while the window shows the same fonts, and the Root that
// has the theme (the owner of a dialog or tool window's) lets go of it
// when that changes (dropKept).
func (r *Root) keepText(w Widget) bool {
	k, ok := w.(textKeeper)
	if !ok {
		return false
	}
	for o := r.ownerRoot(); o != nil; o = r.ownerRoot() {
		r = o
	}
	ed := k.keptText()
	if ed.pcache.face == nil || ed.pcache.face != ed.faceIn(r.theme) || r.hostClosed() {
		return false
	}
	if len(r.kept) >= 64 {
		for p := range r.kept { // those gone or shown again
			if e := p.Value(); e == nil || e.owner.root != nil {
				delete(r.kept, p)
			}
		}
	}
	if r.kept == nil {
		r.kept = map[weak.Pointer[editor]]struct{}{}
	}
	r.kept[weak.Make(ed)] = struct{}{}
	return true
}

// dropKept has the removed text that keepText kept let go of its fonts,
// unless the theme still has them. A closed window's Root gets no more
// themes, so all of it does then.
func (r *Root) dropKept() {
	closed := r.hostClosed()
	for p := range r.kept {
		ed := p.Value()
		if ed != nil && ed.owner.root == nil {
			if !closed && ed.pcache.face == ed.faceIn(r.theme) {
				continue
			}
			ed.releaseFonts()
		}
		delete(r.kept, p)
	}
}
