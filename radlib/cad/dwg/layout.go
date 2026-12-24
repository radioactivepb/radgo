package dwg

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
)

// sheet is a paper space layout to write.
type sheet struct {
	name                       []byte // the tab, as stored
	block                      string // the BLOCK: *Paper_Space, *Paper_Space0, ...
	record, blk, endblk        uint64
	layout                     uint64
	own, model                 uint64          // its viewports, see isheet.Viewports
	l                          *drawing.Layout // nil for the empty Layout1
	vpentOff, vpentOwn, vpentM uint64          // the viewport headers, of the first sheet only
}

// prepareSheets names the sheets and gives out their handles. The first
// one uses the fixed handles.
func (b *builder) prepareSheets() {
	h := &b.h
	ls := b.d.Layouts
	b.sheets = []sheet{{name: []byte("Layout1"), block: "*Paper_Space", record: h.psRecord, blk: h.psBlock, endblk: h.psEndblk, layout: h.layoutPaper}}
	store := func(s string, max int) string {
		e := escape(s)
		if b.ver >= r2007 { // max counts UTF-16 units there
			return strings.TrimSpace(string(escape(string(utf16.Decode(cutUTF16(utf16Of(e), max))))))
		}
		return strings.TrimSpace(string(e[:eedCut(e, max)]))
	}
	for i, n := range isheet.Names(ls, store, decodeString) {
		if i > 0 {
			b.sheets = append(b.sheets, sheet{block: "*Paper_Space" + strconv.Itoa(i-1), record: b.alloc(), blk: b.alloc(), endblk: b.alloc(), layout: b.alloc()})
		}
		s := &b.sheets[i]
		s.name, s.l = []byte(n), &ls[i]
		s.own, s.model = b.alloc(), b.alloc()
	}
	if len(ls) > 0 {
		if b.ver < R2004 {
			b.sheets[0].vpentOff, b.sheets[0].vpentOwn, b.sheets[0].vpentM = b.alloc(), b.alloc(), b.alloc()
		}
		b.layerFor(isheet.ViewportLayer)
	}
}

// writeSheets writes the block records of the sheets with their
// viewports, the viewport headers and the layouts.
func (b *builder) writeSheets() {
	var vpents []uint64
	for i := range b.sheets {
		s := &b.sheets[i]
		c := entityCommon{mode: entPspace, color: 256, layer: b.h.layer0, lweight: lwCodeByLayer}
		name := s.block
		if i > 0 {
			// AutoCAD gives the entities of these sheets an owner, and
			// all the records one name (PROVENANCE.md, "Observed").
			c.mode, c.owner = entOwned, s.record
			name = "*Paper_Space"
		}
		b.writeBlockRecord(s.record, s.blk, s.endblk, s.layout, name, s.block, c, s.viewports())
		b.writeLayout(s.layout, s.record, s.name, 0, int32(i+1), s)
		if s.l == nil {
			continue
		}
		own, model := isheet.Viewports(s.l)
		co, cm := c, c
		co.next = s.model
		cm.prev, cm.layer = s.own, b.layerFor(isheet.ViewportLayer)
		b.writeViewport(s.own, &co, own, s.vpentOwn)
		b.writeViewport(s.model, &cm, model, s.vpentM)
		if i == 0 && b.ver < R2004 {
			vpents = []uint64{s.vpentOff, s.vpentOwn, s.vpentM}
			b.writeVpent(s.vpentOff, 0, 0)
			b.writeVpent(s.vpentOwn, s.own, s.vpentM)
			b.writeVpent(s.vpentM, s.model, 0)
		}
	}
	if b.ver < R2004 { // later versions have no viewport headers (§9 p. 78)
		b.control(typeVpEntCtl, b.h.vpentCtl, vpents)
	}
}

// viewports returns the handles of the viewports of s.
func (s *sheet) viewports() []uint64 {
	if s.l == nil {
		return nil
	}
	return []uint64{s.own, s.model}
}

// tabEntries are the entries of the layout dictionary, sorted by name as
// AutoCAD sorts them: from R2007 on by the characters in lower case, which puts
// "Plan_2" before "PlanB" (PROVENANCE.md).
func (b *builder) tabEntries() []dictEntry {
	es := []dictEntry{{"Model", b.h.layoutModel}}
	for _, s := range b.sheets {
		es = append(es, dictEntry{string(s.name), s.layout})
	}
	sortKey := func(name string) string {
		if b.ver >= r2007 {
			return strings.ToLower(expandEscapes(name))
		}
		return strings.ToUpper(name)
	}
	slices.SortFunc(es, func(x, y dictEntry) int { return cmp.Compare(sortKey(x.name), sortKey(y.name)) })
	return es
}

// writeViewport writes a VIEWPORT (§20.4.38) seen from above. vpent is
// its VP ENT HDR, or 0.
func (b *builder) writeViewport(handle uint64, c *entityCommon, v isheet.Viewport, vpent uint64) {
	o := b.newEntity(typeViewport, handle, c)
	m := &o.main
	m.bd3(v.Center.X, v.Center.Y, 0)
	m.bd(v.Width)
	m.bd(v.Height)
	m.bd3(0, 0, 0) // target
	m.bd3(0, 0, 1) // direction
	m.bd(0)        // twist
	m.bd(v.ViewHeight)
	m.bd(50) // lens length
	m.bd(0)  // front clip
	m.bd(0)  // back clip
	m.bd(0)  // snap angle
	m.rd2(v.View.X, v.View.Y)
	m.rd2(0, 0)   // snap base
	m.rd2(10, 10) // snap spacing
	m.rd2(10, 10) // grid spacing
	m.bs(1000)    // circle zoom
	if b.ver >= r2007 {
		m.bs(5) // major grid lines
	}
	m.bl(0) // frozen layers
	m.bl(int32(v.Flags))
	m.text(nil)    // style sheet
	m.rc(0)        // render mode
	m.bit(false)   // UCS at origin
	m.bit(true)    // UCS per viewport
	m.bd3(0, 0, 0) // UCS origin
	m.bd3(1, 0, 0)
	m.bd3(0, 1, 0)
	m.bd(0) // UCS elevation
	m.bs(0) // UCS orthographic type
	if b.ver >= R2004 {
		m.bs(0) // shade plot mode, as displayed
	}
	if b.ver >= r2007 {
		m.lights()
	}
	o.hs.handle(hardPointer, 0) // clip boundary
	if b.ver < R2004 {
		o.hs.handle(hardPointer, vpent) // VP ENT HDR
	}
	o.hs.handle(hardPointer, 0) // named UCS
	o.hs.handle(hardPointer, 0) // base UCS
	if b.ver >= r2007 {
		o.hs.handle(softPointer, 0) // background
		o.hs.handle(hardPointer, b.h.visual)
		o.hs.handle(softPointer, 0) // shade plot
		o.hs.handle(hardOwner, 0)   // sun
	}
	b.add(o)
}

// writeVpent writes a VP ENT HDR (§20.4.70) for a viewport, with the
// next one of the list. Without a viewport it is off.
func (b *builder) writeVpent(handle, viewport, next uint64) {
	o := b.newPlainObject(typeVpEntHdr, handle, nil)
	tableEntry(&o.main, nil)
	o.main.bit(viewport != 0)
	o.ownerAndXdict(b.h.vpentCtl)
	o.hs.handle(hardPointer, 0) // external reference block
	o.hs.handle(softPointer, viewport)
	o.hs.handle(hardPointer, next)
	b.add(o)
}

// layouts reads the sheets: the entries of the layout dictionary that
// show the model through a viewport. A sheet that is damaged, or holds
// something this package does not read, is left out, so that paper space
// does not stop Read. The strict test reader wants all of them.
func (f *rdFile) layouts() ([]drawing.Layout, error) {
	dict := f.hv("DICT_LAYOUTS")
	if dict == 0 {
		return nil, nil
	}
	hs, err := f.layoutEntries(dict)
	if err != nil && f.strict {
		return nil, err
	}
	type tab struct {
		at int32
		l  drawing.Layout
	}
	var tabs []tab
	seen := map[uint64]bool{0: true}
	for _, h := range hs {
		if seen[h] {
			continue
		}
		seen[h] = true
		l, at, ok, err := f.layout(h)
		if err != nil && f.strict {
			return nil, fmt.Errorf("layout %X: %w", h, err)
		}
		if err == nil && ok {
			tabs = append(tabs, tab{at, l})
		}
	}
	slices.SortStableFunc(tabs, func(a, b tab) int { return cmp.Compare(a.at, b.at) })
	var ls []drawing.Layout
	for _, t := range tabs {
		ls = append(ls, t.l)
	}
	return ls, nil
}

// layoutEntries returns the entries of the layout dictionary h.
func (f *rdFile) layoutEntries(h uint64) (hs []uint64, err error) {
	o, err := f.obj(h, typeDictionary)
	if err != nil {
		return nil, err
	}
	n := int(o.main.bl())
	if n < 0 || n > o.hs.left()/8 || n > len(f.omap) {
		return nil, formatErr("layout dictionary: %d entries", n)
	}
	for i := 0; i < n && o.hs.err == nil; i++ {
		hs = append(hs, o.ref(2).h)
	}
	if o.hs.err != nil {
		return nil, formatErr("layout dictionary: %v", o.hs.err)
	}
	return hs, nil
}

// layout reads the LAYOUT h (§20.4.84) and its viewports. It reports
// false for the model and for a sheet that does not show the model.
func (f *rdFile) layout(h uint64) (l drawing.Layout, tab int32, ok bool, err error) {
	o, err := f.obj(h, -1)
	if err != nil {
		return l, 0, false, err
	}
	if !f.isLayout(o.typ) {
		return l, 0, false, nil
	}
	m := o.main
	var r isheet.Read
	m.text() // page setup name
	m.text() // printer
	m.bs()   // plot flags
	for i := 0; i < 4; i++ {
		m.bd() // margins
	}
	r.Paper.Width, r.Paper.Height = m.bd(), m.bd()
	m.text()
	m.bd() // plot origin
	m.bd()
	r.Paper.Units, r.Rotation = int(m.bs()), int(m.bs())
	m.bs()
	for i := 0; i < 4; i++ {
		m.bd() // window
	}
	r2004 := f.ver >= R2004
	if !r2004 {
		m.text() // plot view name
	}
	r.Paper.Num, r.Paper.Den = m.bd(), m.bd()
	m.text()
	m.bs()
	for i := 0; i < 3; i++ {
		m.bd()
	}
	if r2004 { // shade plot
		m.bs()
		m.bs()
		m.bs()
	}
	r.Name = m.tv()
	tab = m.bl()
	m.bs()
	m.bd3r()
	r.Corner = drawing.Point{X: m.rd(), Y: m.rd()} // limits
	m.rd()
	m.rd()
	for i := 0; i < 3; i++ {
		m.bd3r()
	}
	m.bd()
	m.bs()
	m.bd3r()
	m.bd3r()
	viewports := 0
	if r2004 {
		viewports = int(m.bl())
		o.ref(5) // plot view
	}
	if f.ver >= r2007 {
		o.ref(4) // visual style
	}
	rec := o.ref(4).h
	o.ref(4)
	o.ref(5)
	o.ref(5)
	if viewports < 0 || viewports > o.hs.left()/8 {
		return l, 0, false, formatErr("layout %X: %d viewports", h, viewports)
	}
	for i := 0; i < viewports; i++ {
		o.ref(4)
	}
	if err := o.done(); err != nil {
		return l, 0, false, err
	}
	if tab <= 0 || rec == 0 || !r.Usable() {
		return l, 0, false, nil
	}
	if r2004 {
		if err := f.claim(rec); err != nil {
			return l, 0, false, err
		}
	}
	br, err := f.blockRecord(rec)
	if err != nil {
		return l, 0, false, err
	}
	// The first viewport is the sheet's own. The largest other one that
	// shows the model from above counts.
	var best isheet.Viewport
	own := true
	err = f.walk(br, func(eo *rdObj) error {
		if eo.lacks != nil && !f.lim.SkipUnsupported {
			return eo.lacks
		}
		if !eo.entity {
			return formatErr("object %X of type %#x in a sheet", eo.handle, eo.typ)
		}
		if eo.typ == typeViewport {
			v, shows, err := f.viewport(eo)
			if err != nil {
				return err
			}
			if !own && shows && v.Width*v.Height > best.Width*best.Height {
				best = v
			}
			own = false
		}
		return nil
	})
	if err != nil {
		return l, 0, false, err
	}
	if best.Width == 0 {
		return l, 0, false, nil
	}
	l, ok = r.Layout(best)
	return l, tab, ok, nil
}

// viewport reads a VIEWPORT and reports whether it shows the model from
// above.
func (f *rdFile) viewport(o *rdObj) (v isheet.Viewport, shows bool, err error) {
	m := o.main
	c := m.bd3r()
	v.Center = drawing.Point{X: c[0], Y: c[1]}
	v.Width, v.Height = m.bd(), m.bd()
	target, dir := m.bd3r(), m.bd3r()
	twist := m.bd()
	v.ViewHeight = m.bd()
	for i := 0; i < 4; i++ {
		m.bd() // lens, front and back clip, snap angle
	}
	v.View = drawing.Point{X: m.rd(), Y: m.rd()}
	for i := 0; i < 6; i++ {
		m.rd() // snap base, snap and grid spacing
	}
	m.bs()
	if f.ver >= r2007 {
		m.bs() // major grid lines
	}
	frozen := int(m.bl())
	v.Flags = int(m.bl())
	m.text()
	m.rc()
	m.bit()
	m.bit()
	for i := 0; i < 3; i++ {
		m.bd3r()
	}
	m.bd()
	m.bs()
	pointer, rest := hardPointer, 3 // clip boundary, two UCSs
	if f.ver >= R2004 {
		m.bs()                // shade plot mode
		pointer = softPointer // §20.4.38 p. 134
	} else {
		rest = 4 // VP ENT HDR too
	}
	if f.ver >= r2007 {
		m.bit()      // default lights
		m.rc()       // their type
		m.bd()       // brightness
		m.bd()       // contrast
		m.cmc(f.ver) // ambient light
	}
	if frozen < 0 || frozen > o.hs.left()/8 {
		return v, false, formatErr("viewport %X: %d frozen layers", o.handle, frozen)
	}
	for i := 0; i < frozen; i++ {
		o.ref(pointer)
	}
	for i := 0; i < rest; i++ {
		o.ref(hardPointer)
	}
	if f.ver >= r2007 {
		o.ref(softPointer) // background
		o.ref(hardPointer) // visual style
		o.ref(softPointer) // shade plot
		o.ref(hardOwner)   // sun
	}
	v.View.X += target[0]
	v.View.Y += target[1]
	return v, v.Shows(dir, twist), o.done()
}
