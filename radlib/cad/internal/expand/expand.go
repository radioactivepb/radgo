// Package expand turns what CAD files keep in blocks into the entities of
// cad/drawing: it places block references with everything in them, lays
// out multiline text and transforms entities. It knows no file format;
// cad/dxf reads into its types.
//
// # Rules for looks
//
// An entity on layer 0 of a block comes on the layer of the block's
// insert. A ByBlock colour, linetype or lineweight becomes the insert's.
// Where the insert's is ByLayer and the entity is on another layer, it
// becomes the setting of the insert's layer. An insert on a frozen layer
// hides all of its block, so the entities then come on that layer, and
// keep the looks their own layers give them.
//
// # Limits
//
// A few hundred bytes of nested blocks can stand for more entities than
// any memory holds. An [Expander] counts every entity and every vertex,
// and as steps every copy of a block and all it looks at in one, also what
// gives no entity, and stops with an error at its limits. So the time is
// bounded by them, too. A block that holds itself, at any
// depth, is left out where it does, and so is one nested deeper than
// [MaxDepth].
//
// Copies share their strings, so a small file can make a long name or text
// stand in a great many entities, each of which a program that draws or
// saves the drawing goes through. The bytes beyond 256 of a copy's layer,
// linetype, text style and text count against MaxVertices, one each.
//
// Values are not safe for concurrent use.
package expand

import (
	"errors"
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// MaxDepth is how deep blocks may be nested.
const MaxDepth = 128

// longString is more than CAD programs write in a name or a TEXT. What a
// copy holds beyond it counts against MaxVertices: copies share the string,
// but whoever draws or writes the drawing goes through each one's.
const longString = 256

// What the copies of the blocks of a file may come to, where the program
// that reads it sets no limit of its own: a part for any file and a part for
// each of its bytes. A file of a few hundred bytes then stands for tens of
// megabytes at most, not for hundreds. CAD programs write far fewer copies
// for each byte than this.
const (
	fileEntities, byteEntities = 1 << 18, 16
	fileVertices, byteVertices = 1 << 21, 256
)

// ForFile returns the MaxEntities and MaxVertices for a file of size bytes,
// no larger than the ones given.
func ForFile(size int64, maxEntities, maxVertices int) (entities, vertices int) {
	n := min(max(size, 0), 1<<40) // not to overflow
	return int(min(int64(maxEntities), fileEntities+byteEntities*n)),
		int(min(int64(maxVertices), fileVertices+byteVertices*n))
}

// Errors of [Expander.Run].
var (
	// ErrEntities means that there are more than MaxEntities.
	ErrEntities = errors.New("expand: too many entities")
	// ErrVertices means that there are more than MaxVertices.
	ErrVertices = errors.New("expand: too many vertices")
)

// Item is one thing a block holds. One of Entity, Insert and MText is
// set.
type Item struct {
	Kind   string // the file's name of the type, for the tally
	Entity drawing.Entity
	Insert *Insert
	MText  *MText
}

// Block is a block definition.
type Block struct {
	Base    drawing.Point
	Items   []Item
	LeftOut Counts // entities in it that the reader could not take

	prepared, active bool
}

// Insert places a block.
type Insert struct {
	Style drawing.Style
	Block string // any case
	// M maps the block, moved so that its base point is the origin, to
	// the coordinates of the block that holds the insert.
	M Matrix
	// Cols and Rows make an array when over 1; Col and Row are the steps,
	// in the coordinates of the holder.
	Cols, Rows int
	Col, Row   drawing.Point
	// Attribs are entities that belong to the insert and are placed once.
	// They are in the coordinates of the holder and take the insert's
	// looks as the entities of the block do.
	Attribs []Item
}

// Style is what a text style gives to text that doesn't say it itself.
type Style struct {
	Height  float64 // 0 for none
	Width   float64 // width factor; 0 means 1
	Oblique float64 // degrees
	SHX     bool    // the font is one of AutoCAD's stroke fonts
}

// Expander places blocks. Set the fields, then call Run once.
type Expander struct {
	Blocks map[string]*Block         // by upper-case name
	Layers map[string]*drawing.Layer // by upper-case name
	Styles map[string]Style          // by upper-case name
	// MaxEntities limits the entities returned and the lines laid out from
	// MText, each on its own. The steps may be four times as many.
	MaxEntities int
	// MaxVertices limits the vertices, control points and knots of the
	// copies made, with the bytes of their strings beyond 256 a string.
	MaxVertices int
	LeftOut     *Tally

	out   []drawing.Entity
	steps int               // see step
	lines int               // of MText
	upped map[string]string // see upper
}

// upper returns the key of a name in the maps. It keeps those of long names,
// which many entities of a small file can share.
func (x *Expander) upper(name string) string {
	if len(name) <= 64 {
		return strings.ToUpper(name)
	}
	u, ok := x.upped[name]
	if !ok {
		if x.upped == nil {
			x.upped = map[string]string{}
		}
		u = strings.ToUpper(name)
		x.upped[name] = u
	}
	return u
}

// Layers indexes the layers of a drawing for [Expander.Layers]. The first of
// a name counts.
func Layers(ls []drawing.Layer) map[string]*drawing.Layer {
	m := make(map[string]*drawing.Layer, len(ls))
	for i := range ls {
		if n := strings.ToUpper(ls[i].Name); m[n] == nil {
			m[n] = &ls[i]
		}
	}
	return m
}

// context is what a placed block takes from its insert.
type context struct {
	style drawing.Style // of the insert, resolved
	// hide is the frozen layer that hides the insert, or "". Layer 0 is "0"
	// here.
	hide string
}

// step counts work in a placed block: 1, and more for names longer than
// CAD programs write them, which take time to look up.
func (x *Expander) step(names ...string) error {
	n := 1
	for _, s := range names {
		n += len(s) / 256
	}
	if x.steps/4 >= x.MaxEntities {
		return ErrEntities
	}
	x.steps += n
	return nil
}

// Run returns the entities of top, with everything it inserts, in order.
// Entities that top holds itself are returned as they are, not copied.
func (x *Expander) Run(top *Block) ([]drawing.Entity, error) {
	if err := x.block(top, Identity, nil, 0); err != nil {
		return nil, err
	}
	return x.out, nil
}

func (x *Expander) block(b *Block, m Matrix, c *context, depth int) error {
	if err := x.prepare(b); err != nil {
		return err
	}
	b.active = true
	defer func() { b.active = false }()
	for range b.LeftOut {
		if err := x.step(); err != nil {
			return err
		}
	}
	x.LeftOut.addAll(b.LeftOut)
	return x.items(b.Items, m, c, depth)
}

func (x *Expander) items(items []Item, m Matrix, c *context, depth int) error {
	for i := range items {
		it := &items[i]
		if c != nil {
			var err error
			if it.Insert != nil {
				err = x.step(it.Insert.Style.Layer, it.Insert.Block, c.style.Layer, c.hide)
			} else {
				err = x.step(it.Entity.EntityStyle().Layer, c.style.Layer, c.hide)
			}
			if err != nil {
				return err
			}
		}
		if it.Insert != nil {
			if err := x.insert(it, m, c, depth); err != nil {
				return err
			}
			continue
		}
		if len(x.out) >= x.MaxEntities {
			return ErrEntities
		}
		e := it.Entity
		if c != nil {
			n := cost(e, m)
			if n > x.MaxVertices {
				return ErrVertices
			}
			x.MaxVertices -= n
			if e = Transform(e, m); e == nil {
				x.LeftOut.Add(it.Kind)
				continue
			}
			st := e.EntityStyle()
			*st = x.resolve(*st, c)
			if err := x.takeStrings(e); err != nil {
				return err
			}
		}
		x.out = append(x.out, e)
	}
	return nil
}

// takeStrings counts the long strings of an entity that shares them with
// others against MaxVertices.
func (x *Expander) takeStrings(e drawing.Entity) error {
	st := e.EntityStyle()
	n := over(st.Layer) + over(st.Linetype)
	if t, ok := e.(*drawing.Text); ok {
		n += over(t.TextStyle) + over(t.Value)
	}
	if n > x.MaxVertices {
		return ErrVertices
	}
	x.MaxVertices -= n
	return nil
}

// over is how much of s is beyond longString.
func over(s string) int { return max(len(s)-longString, 0) }

func (x *Expander) insert(it *Item, m Matrix, c *context, depth int) error {
	in := it.Insert
	next := &context{style: in.Style}
	if c != nil {
		next.style = x.resolve(in.Style, c)
		next.hide = c.hide
	}
	if next.hide == "" {
		if l := x.layer(next.style.Layer); l != nil && l.Frozen {
			next.hide = next.style.Layer
			if next.hide == "" {
				next.hide = "0"
			}
		}
	}
	b := x.Blocks[x.upper(in.Block)]
	switch {
	case b == nil || b.active || depth >= MaxDepth || !in.M.Valid():
		x.LeftOut.Add(it.Kind)
	case len(b.Items) > 0 || len(b.LeftOut) > 0:
		base := in.M.Mul(Translate(b.Base.Scale(-1)))
		for r := 0; r < max(in.Rows, 1); r++ {
			for k := 0; k < max(in.Cols, 1); k++ {
				if err := x.step(); err != nil {
					return err
				}
				at := in.Row.Scale(float64(r)).Add(in.Col.Scale(float64(k)))
				if err := x.block(b, m.Mul(Translate(at)).Mul(base), next, depth+1); err != nil {
					return err
				}
			}
		}
	}
	return x.items(in.Attribs, m, next, depth+1)
}

// prepare lays out the MText of b and gives text without a height that of
// its style, the first time b is used.
func (x *Expander) prepare(b *Block) (err error) {
	if b.prepared {
		return nil
	}
	b.prepared = true
	b.Items, err = x.prepareItems(b.Items)
	return err
}

func (x *Expander) prepareItems(items []Item) ([]Item, error) {
	any := false
	for i := range items {
		it := &items[i]
		if t, ok := it.Entity.(*drawing.Text); ok && t.Height == 0 {
			t.Height = x.style(t.TextStyle).Height
		}
		if it.Insert != nil {
			var err error
			if it.Insert.Attribs, err = x.prepareItems(it.Insert.Attribs); err != nil {
				return nil, err
			}
		}
		any = any || it.MText != nil
	}
	if !any {
		return items, nil
	}
	out := make([]Item, 0, len(items))
	for _, it := range items {
		if it.MText == nil {
			out = append(out, it)
			continue
		}
		ts, ok := it.MText.layout(x.style(it.MText.TextStyle), x.MaxEntities-x.lines)
		if !ok {
			return nil, ErrEntities
		}
		x.lines += len(ts)
		// The lines share the names of the one MText.
		if n := over(it.MText.Style.Layer) + over(it.MText.Style.Linetype) + over(it.MText.TextStyle); n > 0 && len(ts) > 1 {
			if len(ts)-1 > x.MaxVertices/n {
				return nil, ErrVertices
			}
			x.MaxVertices -= n * (len(ts) - 1)
		}
		for _, t := range ts {
			if e := Transform(t, it.MText.M); e != nil {
				out = append(out, Item{Kind: it.Kind, Entity: e})
			} else {
				x.LeftOut.Add(it.Kind)
			}
		}
	}
	return out, nil
}

func (x *Expander) style(name string) Style {
	if name == "" {
		name = "Standard"
	}
	return x.Styles[x.upper(name)]
}

func (x *Expander) layer(name string) *drawing.Layer {
	if name == "" {
		name = "0"
	}
	return x.Layers[x.upper(name)]
}

// resolve gives the style of an entity, or of an insert, in a placed
// block (see the package documentation).
func (x *Expander) resolve(st drawing.Style, c *context) drawing.Style {
	p := &c.style
	if st.Layer == "" {
		st.Layer = p.Layer
	}
	// from is the insert's looks as an entity on st.Layer has to say them.
	from := *p
	if !sameLayer(st.Layer, p.Layer) {
		x.explicit(&from)
	}
	if st.ACI == drawing.ACIByBlock && !st.TrueColor {
		st.ACI, st.Color, st.TrueColor = from.ACI, from.Color, from.TrueColor
	}
	if st.Lineweight == drawing.LineweightByBlock {
		st.Lineweight, st.Hairline = from.Lineweight, from.Hairline
	}
	if strings.EqualFold(st.Linetype, "ByBlock") {
		st.Linetype = from.Linetype
	}
	if c.hide != "" && !sameLayer(st.Layer, c.hide) {
		x.explicit(&st)
		if st.Layer = c.hide; c.hide == "0" {
			st.Layer = ""
		}
	}
	return st
}

// sameLayer compares layer names, of which "" is another one of layer 0.
func sameLayer(a, b string) bool {
	if a == "" {
		a = "0"
	}
	if b == "" {
		b = "0"
	}
	return strings.EqualFold(a, b)
}

// explicit replaces what st leaves to its layer by the layer's settings.
func (x *Expander) explicit(st *drawing.Style) {
	l := x.layer(st.Layer)
	if l == nil {
		l = &drawing.Layer{ACI: 7, Color: drawing.ACIColor(7)}
	}
	if st.ACI == drawing.ACIByLayer && !st.TrueColor {
		st.ACI, st.Color, st.TrueColor = l.ACI, l.Color, l.TrueColor
		if st.ACI <= 0 || st.ACI > 255 {
			st.ACI = drawing.NearestACI(l.Color)
		}
	}
	if st.Lineweight == drawing.LineweightByLayer {
		st.Lineweight, st.Hairline = max(l.Lineweight, 0), l.Hairline
	}
	if st.Linetype == "" || strings.EqualFold(st.Linetype, "ByLayer") {
		if st.Linetype = l.Linetype; st.Linetype == "" {
			st.Linetype = "Continuous"
		}
	}
}

// Other is the name under which a [Tally] counts the types after the
// first maxKinds.
const Other = "other"

const maxKinds = 256

// Tally counts entities by type. The zero value is ready; a nil Tally
// counts nothing.
type Tally struct {
	names  []string
	index  map[string]int
	counts []int
}

// Counts are the counts of a block. The types are by their numbers in a
// [Tally].
type Counts []Count

// Count is how many entities of a type there are.
type Count struct{ ID, N int }

// ID returns the number of a type, for [Counts.Add]. A file has the same
// few types over and over; past maxKinds they all are Other.
func (t *Tally) ID(kind string) int {
	if i, ok := t.index[kind]; ok {
		return i
	}
	if len(t.names) >= maxKinds {
		kind = Other
		if i, ok := t.index[kind]; ok {
			return i
		}
	}
	if t.index == nil {
		t.index = map[string]int{}
	}
	t.names = append(t.names, kind)
	t.index[kind] = len(t.names) - 1
	return len(t.names) - 1
}

// Add counts one entity.
func (t *Tally) Add(kind string) {
	if t != nil {
		t.add(t.ID(kind), 1)
	}
}

func (t *Tally) addAll(c Counts) {
	if t == nil {
		return
	}
	for _, k := range c {
		t.add(k.ID, k.N)
	}
}

// Map returns the counts by type, or nil when there are none.
func (t *Tally) Map() map[string]int {
	var m map[string]int
	for i, n := range t.counts {
		if n > 0 {
			if m == nil {
				m = map[string]int{}
			}
			m[t.names[i]] = n
		}
	}
	return m
}

// add adds n to the count of type id, up to the largest int.
func (t *Tally) add(id, n int) {
	for len(t.counts) <= id {
		t.counts = append(t.counts, 0)
	}
	t.counts[id] += min(n, math.MaxInt-t.counts[id])
}

// Add counts one entity of type id.
func (c *Counts) Add(id int) {
	for i := range *c {
		if (*c)[i].ID == id {
			(*c)[i].N++
			return
		}
	}
	*c = append(*c, Count{id, 1})
}
