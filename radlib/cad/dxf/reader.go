package dxf

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/expand"
	"git.radon.win/radon/radgo/radlib/cad/internal/ocs"
	isheet "git.radon.win/radon/radgo/radlib/cad/internal/sheet"
	"git.radon.win/radon/radgo/radlib/text/textenc"
)

// Default limits for [Read].
const (
	// DefaultMaxEntities is the default limit on entities kept.
	DefaultMaxEntities = 1 << 20
	// DefaultMaxVertices is the default limit on polyline and hatch
	// vertices, spline control points and knots, summed over the file.
	DefaultMaxVertices = 1 << 24
	// DefaultMaxLineLength is the default limit on one line of the
	// file, in bytes. DXF strings are at most 2049 bytes.
	DefaultMaxLineLength = 1 << 16
)

// ErrTooLarge is returned, wrapped, when a file goes over a [ReadOptions]
// limit.
var ErrTooLarge = errors.New("dxf: file too large")

// SyntaxError reports a malformed group: a group code that is not an
// integer, a value that is not a number where one is required, or a file
// that ends inside a pair.
type SyntaxError struct {
	Line int // 1-based line number in the file
	Msg  string
}

// Error returns the message with its line number.
func (e *SyntaxError) Error() string { return fmt.Sprintf("dxf: line %d: %s", e.Line, e.Msg) }

// ReadOptions are options for [Read]. The zero value and nil are the
// defaults, which are safe for untrusted input.
//
// A negative limit means no limit, for trusted files only: Read keeps
// what it reads in memory, so a hostile file can then make it use up
// memory (with no line limit, one line of the whole file is held at
// once).
type ReadOptions struct {
	// MaxEntities limits the entities kept. Zero means
	// DefaultMaxEntities; a negative value means no limit.
	MaxEntities int
	// MaxVertices limits the vertices, control points and knots kept,
	// summed over the file, and the layer, linetype and text style
	// table entries, which count against it too. It also bounds the
	// groups of one kept record to eight per allowed vertex plus
	// 4096. Zero means
	// DefaultMaxVertices; a negative value means no limit.
	MaxVertices int
	// MaxLineLength limits one line of the file, in bytes. Zero means
	// DefaultMaxLineLength; a negative value means no limit.
	MaxLineLength int
	// Expand also reads what CAD programs keep in blocks and in entity
	// types that cad/drawing doesn't model, as entities that it does
	// model: see "Expanding" at [Read]. It is off by default because the
	// drawing then no longer says what was a block or a dimension.
	//
	// Every copy of a block counts, with all in it, against MaxEntities
	// and MaxVertices; against MaxVertices also the bytes beyond 256 of
	// its names and text. MaxEntities also limits the block definitions with
	// their entities, and the work: a file whose copies hold more than
	// four times as many things to look at is ErrTooLarge even if they
	// give no entity.
	//
	// Where MaxEntities or MaxVertices is zero, the copies are also limited
	// by the size of the file: 262,144 entities and 16 for each byte, and
	// 2,097,152 vertices and 256 for each byte. CAD programs write far fewer;
	// set the limit to read a small file that stands for more.
	//
	// Experimental: new in 0.6.
	Expand bool
	// Skipped, if not nil, is set to how many model space entities are not
	// in the drawing, by the DXF name of their type, such as "INSERT" or
	// "3DSOLID"; to nil if there are none. It is set only when Read returns
	// a drawing. DIMENSION stands for all kinds of dimension. With Expand,
	// entities in blocks count once for each copy of the block, and what
	// CAD programs do not show either (invisible entities, attribute
	// definitions in blocks) does not count. A file with more than 256
	// types has the rest under "other".
	//
	// Experimental: new in 0.6.
	Skipped *map[string]int
}

// ReadFile reads the DXF file at path, as [Read] does.
func ReadFile(path string, opt *ReadOptions) (*drawing.Drawing, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Read(f, opt)
}

// readLimits returns opt with its limits resolved.
func readLimits(opt *ReadOptions) ReadOptions {
	var o ReadOptions
	if opt != nil {
		o = *opt
	}
	o.MaxEntities = limit(o.MaxEntities, DefaultMaxEntities)
	o.MaxVertices = limit(o.MaxVertices, DefaultMaxVertices)
	o.MaxLineLength = limit(o.MaxLineLength, DefaultMaxLineLength)
	return o
}

// limit resolves a limit: zero is def and a negative value is no limit.
func limit(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return math.MaxInt
	}
	return v
}

// recordLimit is the most groups a kept record may have, given the
// vertex limit: eight per vertex plus 4096, or math.MaxInt where that
// would overflow.
func recordLimit(maxVertices int) int {
	if maxVertices > (math.MaxInt-4096)/8 {
		return math.MaxInt
	}
	return 8*maxVertices + 4096
}

// Read reads an ASCII DXF file into a drawing. It keeps the model space
// entities of the types cad/drawing models (LINE, CIRCLE, ARC,
// LWPOLYLINE, ELLIPSE, SPLINE, TEXT, and HATCH with polyline boundary
// loops), the LAYER, LTYPE and STYLE tables, the sheets, and the
// $INSUNITS, $EXTMIN and $EXTMAX header variables; everything else is
// skipped. A sheet is a layout with a paper size and a viewport that looks
// straight down on the model without a turn; of several the largest
// counts, and its scale gives the window for the whole paper. Entities
// drawn on the sheet itself are skipped, and a sheet with a bad number is
// left out without an error. More than 65,536 sheets are ErrTooLarge.
// Strings in files before R2007 are decoded from the $DWGCODEPAGE code
// page, \U+XXXX escapes are expanded, and the TEXT control codes %%d,
// %%p, %%c and %%% become °, ±, Ø and %. A TEXT height of 0, which
// DXF reads as the height of the text style, becomes the fixed height
// of the STYLE entry the text names (Standard if none; the first entry
// of a name counts, and shape file entries do not) when that is
// positive; otherwise, for a style with no fixed height or one the file
// does not define, the height stays 0.
//
// A layer reads with its colour index, true colour, lineweight, linetype
// and states (see [drawing.Layer]). A state or weight that is not a number
// reads as if it were not there, and a linetype the file does not define
// keeps its name, which [Write] writes as Continuous. DEFPOINTS (in any
// case) reads as NoPlot, whatever the file says.
//
// In a string "^ " reads as the ^ it stands for, and in a TEXT value ^I, ^J
// and ^M, a tab and line breaks, read as spaces. Other pairs with a ^ stay as
// they are, because files of radgo 0.5.1 and before have a lone ^ there.
//
// A polyline's constant width reads as Style.LineWidth, also where every
// vertex has that same width; one whose width changes along it, or is
// negative, reads as 0.
//
// ARC, CIRCLE, LWPOLYLINE, TEXT and HATCH coordinates are taken from the
// entity's object coordinate system (OCS, set by its extrusion, groups
// 210/220/230) to the world by the DXF arbitrary axis algorithm, and
// ELLIPSE parameters follow its extrusion, so mirrored entities
// (extrusion 0,0,-1) read where CAD programs draw them: angles and the
// direction of arcs and bulges turn. The drawing is the world XY plane;
// an entity in a plane tilted from it reads as its projection: a circle
// or arc becomes an Ellipse, and polylines and hatches with only
// straight segments keep their projected vertices. Read leaves out what
// a projection cannot keep: tilted polylines and hatches with bulges,
// tilted TEXT, circles, arcs and ellipses whose plane is seen edge on,
// and entities with a zero extrusion. Mirrored TEXT reads in the form
// AutoCAD draws with MIRRTEXT=0: readable, over the same box, with the
// rotation negated, left and right alignment swapped and the text
// anchored at the other end of its box.
//
// # Expanding
//
// With [ReadOptions].Expand, Read also takes the following, in the place
// they have in the order of the file:
//
//   - INSERT: the entities of the block, with the insert's scales (which
//     may differ in x and y), rotation, mirroring, array and nested blocks,
//     and its ATTRIB texts. ByBlock colours, linetypes and lineweights
//     become the insert's, and entities on layer 0 come on the insert's
//     layer. If that layer is frozen, all of the block comes on it.
//     The clipping of an insert (XCLIP) is not looked at: all of the
//     block shows.
//   - DIMENSION, ARC_DIMENSION, LARGE_RADIAL_DIMENSION and ACAD_TABLE:
//     the block that holds their picture.
//   - MTEXT, and attributes of several lines: one Text for each line. The
//     height, width, slant and colour codes at the start of a line count
//     for all of it; other formatting is dropped, fractions read as 1/2,
//     and columns as one. Where the text wraps by itself, Read estimates
//     the breaks, because it has no fonts.
//   - POLYLINE, in two dimensions with bulges and in three as its
//     projection; meshes are left out.
//   - LEADER: its line, without the arrowhead, and straight also where it
//     is a spline.
//   - SOLID and TRACE: a solid Hatch. 3DFACE: its visible edges.
//   - POINT: a Line without length.
//   - ATTDEF outside of blocks: its tag, as CAD programs show it.
//   - HATCH with a boundary of lines and circular arcs, if it is solid. A
//     hatch with a pattern, which without Expand reads as if it were
//     solid, is left out.
//
// Invisible entities are skipped. Left out are, among others, XLINE and
// RAY, which have no end, MULTILEADER, MLINE, images, solids and
// everything whose plane is tilted from world XY where the projection
// cannot be kept, such as inserts and text. [ReadOptions].Skipped counts
// what was left out, with and without Expand. $ATTMODE, which hides or shows
// all attributes, is not looked at.
//
// Read streams r; it returns a *SyntaxError for malformed input, an
// error wrapping ErrTooLarge past a limit, one wrapping ErrUnsupported
// for a binary DXF file, or the error from r.
func Read(r io.Reader, opt *ReadOptions) (*drawing.Drawing, error) {
	o := readLimits(opt)
	read := &counted{r: r}
	br := bufio.NewReaderSize(read, 1<<16)
	if b, _ := br.Peek(18); string(b) == "AutoCAD Binary DXF" {
		return nil, fmt.Errorf("%w: binary DXF", ErrUnsupported)
	}
	p := &parser{r: br, o: o, d: &drawing.Drawing{}, enc: textenc.Lookup("windows-1252"), budget: o.MaxVertices}
	if o.Expand {
		p.x = newExpansion()
		p.x.read = read
		p.x.anyEntities = opt == nil || opt.MaxEntities == 0
		p.x.anyVertices = opt == nil || opt.MaxVertices == 0
	}
	if err := p.run(); err != nil {
		return nil, err
	}
	if err := p.finish(); err != nil {
		return nil, err
	}
	if o.Skipped != nil {
		*o.Skipped = p.leftOut.Map()
	}
	return p.d, nil
}

// counted counts the bytes read of a file.
type counted struct {
	r io.Reader
	n int64
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.n += int64(n)
	return n, err
}

type pair struct {
	code int
	val  string
}

type parser struct {
	r        *bufio.Reader
	o        ReadOptions
	d        *drawing.Drawing
	line     int
	peeked   *pair
	ver      string
	enc      *textenc.Encoding
	budget   int // vertices left
	units    int // $INSUNITS
	unitsSet bool
	seen     map[string]bool // table entries read, by kind and upper-case name
	// styleHeight is the fixed height (0 for none) of the first text
	// STYLE entry of each upper-case name; zero-height TEXT takes it in
	// finish.
	styleHeight map[string]float64
	// layouts and viewports are the sheets found, joined in finish; the
	// viewports by the handle of their block record.
	layouts   []rdLayout
	viewports map[string]*rdViewports
	// flags are those of the last record read, kept or not.
	flags   recordFlags
	leftOut expand.Tally
	x       *expansion // nil without ReadOptions.Expand
}

// recordFlags are common groups that say whether an entity shows.
type recordFlags struct {
	paper  bool // 67: in paper space
	hidden bool // 60: invisible
}

// entry reports whether a table entry is new, and counts it against the
// vertex budget; the d.Ensure* methods search a slice, which would make a
// file of many entries quadratic.
func (p *parser) entry(kind, name string) (bool, error) {
	if err := p.take(1); err != nil {
		return false, err
	}
	if p.seen == nil {
		p.seen = map[string]bool{}
	}
	k := kind + "\x00" + name
	if p.seen[k] {
		return false, nil
	}
	p.seen[k] = true
	return true, nil
}

func (p *parser) readLine() (string, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := p.r.ReadLine()
		if err != nil {
			if err == io.EOF && buf != nil {
				break
			}
			return "", err
		}
		if len(buf)+len(chunk) > p.o.MaxLineLength {
			return "", fmt.Errorf("%w: line %d longer than %d bytes", ErrTooLarge, p.line+1, p.o.MaxLineLength)
		}
		buf = append(buf, chunk...)
		if !isPrefix {
			break
		}
	}
	p.line++
	if p.line == 1 {
		buf = bytes.TrimPrefix(buf, []byte("\xef\xbb\xbf"))
	}
	return string(buf), nil
}

// next returns the next group, or io.EOF at a clean end of file.
func (p *parser) next() (pair, error) {
	if p.peeked != nil {
		g := *p.peeked
		p.peeked = nil
		return g, nil
	}
	cs, err := p.readLine()
	if err != nil {
		return pair{}, err
	}
	code, err := strconv.Atoi(strings.TrimSpace(cs))
	if err != nil {
		return pair{}, &SyntaxError{p.line, fmt.Sprintf("group code %q is not an integer", trim(cs))}
	}
	v, err := p.readLine()
	if err == io.EOF {
		return pair{}, &SyntaxError{p.line, "file ends after a group code"}
	}
	if err != nil {
		return pair{}, err
	}
	return pair{code, strings.TrimRight(v, "\r")}, nil
}

func trim(s string) string {
	if len(s) > 20 {
		return s[:20] + "..."
	}
	return s
}

// record reads the groups up to the next group 0. It keeps them only if
// keep is set, so that skipped records (blocks, objects, entities this
// package does not model) cost no memory; a kept record of more than
// eight groups per allowed vertex is too large.
func (p *parser) record(keep bool) ([]pair, error) {
	var gs []pair
	limit := recordLimit(p.o.MaxVertices)
	p.flags = recordFlags{}
	classes, layer := 0, false
	for {
		g, err := p.next()
		if err == io.EOF {
			return gs, nil
		}
		if err != nil {
			return nil, err
		}
		if g.code == 0 {
			p.peeked = &g
			return gs, nil
		}
		switch {
		case g.code == 100:
			classes++
		case classes > 1 && layer: // past the groups all entities have
		case g.code == 8:
			layer = classes <= 1
		case g.code == 67:
			p.flags.paper = strings.TrimSpace(g.val) == "1"
		case g.code == 60:
			p.flags.hidden = strings.TrimSpace(g.val) == "1"
		}
		if !keep {
			continue
		}
		if len(gs) >= limit {
			return nil, fmt.Errorf("%w: record near line %d has more than %d groups", ErrTooLarge, p.line, limit)
		}
		gs = append(gs, g)
	}
}

func (p *parser) run() error {
	section := ""
	for {
		g, err := p.next()
		if err == io.EOF {
			break // tolerate a missing EOF marker
		}
		if err != nil {
			return err
		}
		if g.code == 999 { // comment
			continue
		}
		if g.code != 0 {
			return &SyntaxError{p.line, fmt.Sprintf("group %d outside a record", g.code)}
		}
		kind := strings.TrimSpace(g.val)
		keep := kind == "SECTION" || section == "TABLES" || (section == "ENTITIES" && modeled(kind)) ||
			kind == "VIEWPORT" || (section == "OBJECTS" && kind == "LAYOUT") ||
			(p.x != nil && (section == "ENTITIES" || section == "BLOCKS") && expanded(kind))
		rec, err := p.record(keep)
		if err != nil {
			return err
		}
		switch kind {
		case "EOF":
			return nil
		case "SECTION":
			section = ""
			if len(rec) > 0 && rec[0].code == 2 {
				section = strings.TrimSpace(rec[0].val)
			}
			if section == "HEADER" {
				if err := p.header(rec[1:]); err != nil {
					return err
				}
			}
			continue
		case "ENDSEC":
			section = ""
			continue
		}
		var err2 error
		switch {
		case section == "OBJECTS" && kind == "LAYOUT":
			err2 = p.layout(rec)
		case kind == "VIEWPORT" && (section == "ENTITIES" || section == "BLOCKS"):
			err2 = p.viewport(rec)
		}
		if err2 != nil {
			return err2
		}
		switch section {
		case "TABLES":
			err2 = p.table(kind, rec)
		case "ENTITIES", "BLOCKS":
			if p.x != nil {
				err2 = p.expandable(section, kind, rec)
			} else if section == "ENTITIES" {
				err2 = p.entity(kind, rec)
			}
		}
		if err2 != nil {
			return err2
		}
	}
	return nil
}

func (p *parser) finish() error {
	p.finishLayouts()
	// TEXT height 0 means the height of the text style: take the style's
	// fixed height where it has one (the STYLE table may come after the
	// entities), and keep 0 where it has none or the style is missing.
	// ALIGNED text (72=3) is drawn at a height set by its alignment
	// points; Read reports group 40 for it all the same.
	if len(p.styleHeight) > 0 {
		for _, e := range p.d.Entities {
			t, ok := e.(*drawing.Text)
			if !ok || t.Height != 0 {
				continue
			}
			name := t.TextStyle
			if name == "" {
				name = "Standard"
			}
			if h := p.styleHeight[strings.ToUpper(name)]; h > 0 {
				t.Height = h
			}
		}
	}
	if err := p.finishExpansion(); err != nil {
		return err
	}
	switch p.units {
	case 1:
		p.d.Units = drawing.Inches
	case 0:
		if p.ver != "" && p.unitsSet {
			p.d.Units = drawing.Points
		}
	}
	return nil
}

// header reads the HEADER section variables, given as groups after the
// SECTION record's name.
func (p *parser) header(rec []pair) error {
	// The HEADER section is one record: groups 9 name a variable and the
	// following groups give its value.
	name := ""
	for _, g := range rec {
		if g.code == 9 {
			name = strings.TrimSpace(g.val)
			continue
		}
		switch name {
		case "$ACADVER":
			if g.code == 1 {
				p.ver = strings.TrimSpace(g.val)
			}
		case "$DWGCODEPAGE":
			if g.code == 3 {
				if e := codePage(g.val); e != nil {
					p.enc = e
				}
			}
		case "$INSUNITS":
			if g.code == 70 {
				n, err := p.int(g)
				if err != nil {
					return err
				}
				p.units, p.unitsSet = n, true
			}
		case "$EXTMIN", "$EXTMAX":
			f, err := p.float(g)
			if err != nil {
				return err
			}
			pt := &p.d.Min
			if name == "$EXTMAX" {
				pt = &p.d.Max
			}
			switch g.code {
			case 10:
				pt.X = f
			case 20:
				pt.Y = f
			}
		}
	}
	return nil
}

// codePage maps a $DWGCODEPAGE value to an encoding, or nil if unknown.
func codePage(v string) *textenc.Encoding {
	v = strings.ToUpper(strings.TrimSpace(v))
	switch v {
	case "ANSI_932", "DOS932":
		return textenc.Lookup("shift_jis")
	case "ANSI_936":
		return textenc.Lookup("gbk")
	case "ANSI_949":
		return textenc.Lookup("euc-kr")
	case "ANSI_950":
		return textenc.Lookup("big5")
	}
	if n, ok := strings.CutPrefix(v, "ANSI_"); ok {
		return textenc.Lookup("windows-" + n)
	}
	return nil
}

func (p *parser) int(g pair) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(g.val))
	if err != nil {
		return 0, &SyntaxError{p.line, fmt.Sprintf("group %d: %q is not an integer", g.code, trim(g.val))}
	}
	return n, nil
}

func (p *parser) float(g pair) (float64, error) {
	f, err := strconv.ParseFloat(strings.TrimSpace(g.val), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, &SyntaxError{p.line, fmt.Sprintf("group %d: %q is not a number", g.code, trim(g.val))}
	}
	return f, nil
}

// text decodes a string value and expands its \U+XXXX.
func (p *parser) text(v string) string {
	v = p.decode(v)
	if !strings.Contains(v, `\U+`) {
		return v
	}
	var b strings.Builder
	for i := 0; i < len(v); {
		if r, n := expand.UnicodeEscape(v[i:]); n > 0 {
			b.WriteRune(r)
			i += n
			continue
		}
		b.WriteByte(v[i])
		i++
	}
	return b.String()
}

// decode decodes a string value from the file's code page.
func (p *parser) decode(v string) string {
	if p.ver >= "AC1021" || p.enc == nil {
		return strings.ToValidUTF8(v, "�")
	}
	if !isASCII(v) {
		return p.enc.DecodeString([]byte(v))
	}
	return v
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// name decodes a string that is not the value of a TEXT, such as the name of
// a layer: text, with "^ " for a ^.
func (p *parser) name(v string) string { return strings.ReplaceAll(p.text(v), "^ ", "^") }

// carets decodes ^ in the value of a TEXT: "^ " is the ^ itself, and a tab
// or a line break is a space, as Write makes them. Any other pair stays.
var carets = strings.NewReplacer("^ ", "^", "^I", " ", "^J", " ", "^M", " ")

// controlCodes expands the TEXT %% codes.
func controlCodes(s string) string {
	if !strings.Contains(s, "%%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && s[i+1] == '%' {
			switch s[i+2] {
			case 'd', 'D':
				b.WriteRune('°')
			case 'p', 'P':
				b.WriteRune('±')
			case 'c', 'C':
				b.WriteRune('Ø')
			case '%':
				b.WriteByte('%')
			case 'u', 'U', 'o', 'O': // underline and overline toggles
			default:
				b.WriteString(s[i : i+3])
			}
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (p *parser) take(n int) error {
	p.budget -= n
	if p.budget < 0 {
		return fmt.Errorf("%w: more than %d vertices", ErrTooLarge, p.o.MaxVertices)
	}
	return nil
}

func (p *parser) table(kind string, rec []pair) error {
	switch kind {
	case "LAYER":
		var l drawing.Layer
		aci, tc, hasTC := 7, drawing.Color{}, false
		for _, g := range rec {
			switch g.code {
			case 2:
				l.Name = p.name(g.val)
			case 62:
				n, err := p.int(g)
				if err != nil {
					return err
				}
				aci = n
			case 420:
				n, err := p.int(g)
				if err != nil {
					return err
				}
				tc, hasTC = drawing.Color{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n)}, true
			case 6:
				l.Linetype = p.name(g.val)
			case 70, 290, 370:
				// A bad number reads as if the group were not there, as
				// before Read looked at these.
				if n, err := strconv.Atoi(strings.TrimSpace(g.val)); err == nil {
					layerNumber(&l, g.code, n)
				}
			}
		}
		if aci < 0 {
			aci, l.Off = -aci, true
		}
		l.Color = drawing.ACIColor(aci)
		if validACI(aci) {
			l.ACI = aci
		}
		if hasTC {
			l.Color, l.TrueColor = tc, true
		}
		switch strings.ToUpper(strings.TrimSpace(l.Linetype)) {
		case "BYBLOCK", "BYLAYER", "CONTINUOUS":
			l.Linetype = ""
		}
		if strings.EqualFold(l.Name, isheet.ViewportLayer) {
			l.NoPlot = true // it never plots, whatever the file says
		}
		if l.Name != "" {
			if ok, err := p.entry("L", l.Name); err != nil {
				return err
			} else if ok {
				p.d.Layers = append(p.d.Layers, l)
			}
		}
	case "LTYPE":
		var lt drawing.Linetype
		for _, g := range rec {
			switch g.code {
			case 2:
				lt.Name = p.name(g.val)
			case 3:
				lt.Description = p.name(g.val)
			case 49:
				f, err := p.float(g)
				if err != nil {
					return err
				}
				if err := p.take(1); err != nil {
					return err
				}
				lt.Pattern = append(lt.Pattern, f)
			}
		}
		switch strings.ToUpper(lt.Name) {
		case "", "BYBLOCK", "BYLAYER", "CONTINUOUS":
		default:
			if ok, err := p.entry("T", lt.Name); err != nil {
				return err
			} else if ok {
				p.d.Linetypes = append(p.d.Linetypes, lt)
			}
		}
	case "STYLE":
		var ts drawing.TextStyle
		var height float64
		look := expand.Style{Width: 1}
		shape := false
		inACAD := false
		for _, g := range rec {
			switch g.code {
			case 2:
				ts.Name = p.name(g.val)
			case 40:
				// A bad fixed height reads as none, as before Read
				// looked at it.
				if f, err := p.float(g); err == nil {
					height = f
				}
			case 41, 50:
				if f, err := p.float(g); err != nil {
				} else if g.code == 41 && f > 0 {
					look.Width = f
				} else if g.code == 50 {
					look.Oblique = f
				}
			case 70:
				// Flag 1 marks a shape file entry, not a text style; a
				// bad flag reads as none.
				if n, err := strconv.Atoi(strings.TrimSpace(g.val)); err == nil {
					shape = n&1 != 0
				}
			case 3:
				ts.FontFile = p.name(g.val)
			case 1001:
				inACAD = strings.TrimSpace(g.val) == "ACAD"
			case 1000:
				if inACAD {
					ts.Family = p.name(g.val)
				}
			case 1071:
				if inACAD {
					n, err := p.int(g)
					if err != nil {
						return err
					}
					ts.Bold = n&0x2000000 != 0
					ts.Italic = n&0x1000000 != 0
				}
			}
		}
		if u := strings.ToUpper(ts.Name); u != "" && !shape {
			if p.styleHeight == nil {
				p.styleHeight = map[string]float64{}
			}
			if _, ok := p.styleHeight[u]; !ok { // the first entry of a name wins, whatever its height
				p.styleHeight[u] = height
				if p.x != nil {
					look.Height = max(height, 0)
					look.SHX = expand.SHXFont(ts.FontFile)
					p.x.styles[u] = look
				}
			}
		}
		if ts.Name != "" && !strings.EqualFold(ts.Name, "Standard") {
			if ok, err := p.entry("S", ts.Name); err != nil {
				return err
			} else if ok {
				p.d.TextStyles = append(p.d.TextStyles, ts)
			}
		}
	}
	return nil
}

// layerNumber sets the fields of l that group code of a LAYER gives.
func layerNumber(l *drawing.Layer, code, n int) {
	switch code {
	case 70:
		l.Frozen, l.Locked = n&layerFrozen != 0, n&layerLocked != 0
	case 290:
		l.NoPlot = n == 0
	case 370:
		// Negative codes mean the default: a layer has no ByLayer or
		// ByBlock. Other values are kept, as for an entity.
		l.Lineweight, l.Hairline = max(n, 0), n == 0
	}
}

// style reads the common entity groups; it reports false for an entity
// in paper space.
func (p *parser) style(rec []pair) (drawing.Style, bool, error) {
	st := drawing.Style{ACI: drawing.ACIByLayer, Lineweight: drawing.LineweightByLayer}
	tc := false
	for _, g := range rec {
		switch g.code {
		case 8:
			st.Layer = p.name(g.val)
		case 6:
			if lt := p.name(g.val); !strings.EqualFold(lt, "BYLAYER") {
				st.Linetype = lt
			}
		case 62:
			n, err := p.int(g)
			if err != nil {
				return st, false, err
			}
			switch {
			case n == 0:
				st.ACI = drawing.ACIByBlock
			case n > 0 && n <= 256:
				st.ACI = n
			}
			if !tc && n > 0 && n < 256 {
				st.Color = drawing.ACIColor(n)
			}
		case 420:
			n, err := p.int(g)
			if err != nil {
				return st, false, err
			}
			st.Color, st.TrueColor, tc = drawing.Color{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n)}, true, true
		case 370:
			n, err := p.int(g)
			if err != nil {
				return st, false, err
			}
			switch {
			case n == 0:
				st.Lineweight, st.Hairline = 0, true
			case n == -3:
				st.Lineweight = 0
			default:
				st.Lineweight = n
			}
		case 67:
			if strings.TrimSpace(g.val) == "1" {
				return st, false, nil
			}
		}
	}
	if st.Layer == "0" {
		st.Layer = ""
	}
	return st, true, nil
}

// fields collects the numeric groups an entity needs: the first value of
// each code in want, as floats.
func (p *parser) fields(rec []pair, want ...int) (map[int]float64, error) {
	m := make(map[int]float64, len(want))
	for _, g := range rec {
		for _, c := range want {
			if g.code == c {
				if _, ok := m[c]; ok {
					break
				}
				f, err := p.float(g)
				if err != nil {
					return nil, err
				}
				m[c] = f
				break
			}
		}
	}
	return m, nil
}

// modeled reports whether kind is an entity type that Read keeps.
func modeled(kind string) bool {
	switch kind {
	case "LINE", "CIRCLE", "ARC", "LWPOLYLINE", "ELLIPSE", "SPLINE", "TEXT", "HATCH":
		return true
	}
	return false
}

// entity adds an entity of the ENTITIES section to the drawing.
func (p *parser) entity(kind string, rec []pair) error {
	var e drawing.Entity
	model := !p.flags.paper
	if modeled(kind) {
		if len(p.d.Entities) >= p.o.MaxEntities {
			return p.tooMany()
		}
		var err error
		if e, model, err = p.read(kind, rec); err != nil {
			return err
		}
	}
	switch {
	case e != nil:
		p.d.Entities = append(p.d.Entities, e)
	case model && drawn(kind):
		p.leftOut.Add(typeName(kind))
	}
	return nil
}

func (p *parser) tooMany() error {
	return fmt.Errorf("%w: more than %d entities", ErrTooLarge, p.o.MaxEntities)
}

// typeName is the name under which a kind is counted.
func typeName(kind string) string {
	switch kind {
	case "ARC_DIMENSION", "LARGE_RADIAL_DIMENSION":
		return "DIMENSION"
	}
	return kind
}

// drawn reports whether kind is an entity that shows something, and not a
// part of another one or a sheet's viewport.
func drawn(kind string) bool {
	switch kind {
	case "VERTEX", "SEQEND", "VIEWPORT", "BLOCK", "ENDBLK":
		return false
	}
	return true
}

// read reads an entity of a modeled kind. It returns nil for one that the
// drawing cannot hold; model is false for one in paper space.
func (p *parser) read(kind string, rec []pair) (e drawing.Entity, model bool, err error) {
	st, model, err := p.style(rec)
	if err != nil || !model {
		return nil, false, err
	}
	e, err = p.readModel(kind, rec, st)
	return e, true, err
}

func (p *parser) readModel(kind string, rec []pair, st drawing.Style) (drawing.Entity, error) {
	// LINE and SPLINE are in world coordinates; the others need their
	// extrusion.
	var o ocs.System
	var err error
	if kind != "LINE" && kind != "SPLINE" {
		var ok bool
		if o, ok, err = p.extrusion(rec); err != nil || !ok {
			return nil, err
		}
	}
	var e drawing.Entity
	switch kind {
	case "LINE":
		f, err := p.fields(rec, 10, 20, 11, 21)
		if err != nil {
			return nil, err
		}
		e = &drawing.Line{Style: st, P1: drawing.Point{X: f[10], Y: f[20]}, P2: drawing.Point{X: f[11], Y: f[21]}}
	case "CIRCLE", "ARC":
		f, err := p.fields(rec, 10, 20, 30, 40, 50, 51)
		if err != nil {
			return nil, err
		}
		e = o.Circle(st, f[10], f[20], f[30], f[40], kind == "CIRCLE", f[50], f[51])
	case "ELLIPSE":
		f, err := p.fields(rec, 10, 20, 11, 21, 31, 40, 41, 42)
		if err != nil {
			return nil, err
		}
		e = o.Ellipse(st, drawing.Point{X: f[10], Y: f[20]}, [3]float64{f[11], f[21], f[31]}, f[40], f[41], f[42])
	case "LWPOLYLINE":
		pl := &drawing.Polyline{Style: st}
		var elev float64
		var narrowest, widest float64 // of the vertices' widths
		widths := 0
		for _, g := range rec {
			switch g.code {
			case 40, 41:
				f, err := p.float(g)
				if err != nil {
					return nil, err
				}
				if widths == 0 {
					narrowest, widest = f, f
				}
				widths++
				narrowest, widest = math.Min(narrowest, f), math.Max(widest, f)
			case 43:
				if pl.LineWidth, err = p.float(g); err != nil {
					return nil, err
				}
			case 38:
				if elev, err = p.float(g); err != nil {
					return nil, err
				}
			case 70:
				n, err := p.int(g)
				if err != nil {
					return nil, err
				}
				pl.Closed = n&1 != 0
			case 10:
				if err := p.take(1); err != nil {
					return nil, err
				}
				x, err := p.float(g)
				if err != nil {
					return nil, err
				}
				pl.Vertices = append(pl.Vertices, drawing.Vertex{P: drawing.Point{X: x}})
			case 20, 42:
				if len(pl.Vertices) == 0 {
					continue
				}
				f, err := p.float(g)
				if err != nil {
					return nil, err
				}
				if g.code == 20 {
					pl.Vertices[len(pl.Vertices)-1].P.Y = f
				} else {
					pl.Vertices[len(pl.Vertices)-1].Bulge = f
				}
			}
		}
		// Widths at the vertices, a start and an end at each and 0 where one
		// is missing, count instead of the constant one.
		if widths > 0 {
			pl.LineWidth = 0
			if narrowest == widest && widths == 2*len(pl.Vertices) {
				pl.LineWidth = widest
			}
		}
		pl.LineWidth = math.Max(pl.LineWidth, 0)
		if !o.Vertices(pl.Vertices, elev) {
			return nil, nil
		}
		e = pl
	case "SPLINE":
		sp := &drawing.Spline{Style: st}
		for _, g := range rec {
			switch g.code {
			case 70:
				n, err := p.int(g)
				if err != nil {
					return nil, err
				}
				sp.Closed = n&1 != 0
			case 71:
				n, err := p.int(g)
				if err != nil {
					return nil, err
				}
				sp.Degree = n
			case 40:
				if err := p.take(1); err != nil {
					return nil, err
				}
				f, err := p.float(g)
				if err != nil {
					return nil, err
				}
				sp.Knots = append(sp.Knots, f)
			case 10:
				if err := p.take(1); err != nil {
					return nil, err
				}
				f, err := p.float(g)
				if err != nil {
					return nil, err
				}
				sp.ControlPoints = append(sp.ControlPoints, drawing.Point{X: f})
			case 20:
				if len(sp.ControlPoints) == 0 {
					continue
				}
				f, err := p.float(g)
				if err != nil {
					return nil, err
				}
				sp.ControlPoints[len(sp.ControlPoints)-1].Y = f
			}
		}
		e = sp
	case "TEXT":
		t, err := p.textEntity(st, &o, rec, 73)
		if err != nil || t == nil {
			return nil, err
		}
		e = t
	case "HATCH":
		h, err := p.hatch(st, rec)
		if err != nil || h == nil {
			return nil, err
		}
		f, err := p.fields(rec, 30) // the elevation point's z comes first
		if err != nil {
			return nil, err
		}
		for _, l := range h.Loops {
			if !o.Vertices(l, f[30]) {
				return nil, nil
			}
		}
		e = h
	}
	return e, nil // nil when degenerate after projection (see ocs.System.Circle)
}

// extrusion reads the extrusion direction of an entity record. ok is
// false for a zero extrusion, which fixes no plane: the entity is left
// out.
func (p *parser) extrusion(rec []pair) (o ocs.System, ok bool, err error) {
	f, err := p.fields(rec, 210, 220, 230)
	if err != nil {
		return o, false, err
	}
	n := [3]float64{f[210], f[220], 1}
	if z, set := f[230]; set {
		n[2] = z
	}
	o, ok = ocs.New(n)
	return o, ok, nil
}

// textEntity reads a TEXT, or an ATTRIB or ATTDEF, which have the same
// groups but for the vertical alignment, group vcode. It returns nil for
// one in a tilted plane.
func (p *parser) textEntity(st drawing.Style, o *ocs.System, rec []pair, vcode int) (*drawing.Text, error) {
	if o.Tilted() {
		return nil, nil // the glyphs would be distorted, not just moved
	}
	f, err := p.fields(rec, 10, 20, 30, 11, 21, 31, 40, 41, 50, 51, 71, 72, vcode)
	if err != nil {
		return nil, err
	}
	gen := int(f[71])
	t := &drawing.Text{Style: st, Insert: drawing.Point{X: f[10], Y: f[20]}, Align: drawing.Point{X: f[11], Y: f[21]},
		Height: f[40], WidthScale: f[41], Rotation: f[50], Oblique: f[51], HAlign: drawing.HAlign(f[72]), VAlign: drawing.VAlign(f[vcode]),
		Backwards: gen&2 != 0, UpsideDown: gen&4 != 0}
	o.Text(t, f[30], f[31])
	for _, g := range rec {
		switch g.code {
		case 1:
			t.Value = controlCodes(carets.Replace(p.text(g.val)))
		case 7:
			if s := p.name(g.val); !strings.EqualFold(s, "Standard") {
				t.TextStyle = s
			}
		}
	}
	return t, nil
}

// hatch reads a HATCH with polyline boundary loops, and with
// Expand also ones of lines and circular arcs. It returns nil for a hatch
// with other boundaries.
func (p *parser) hatch(st drawing.Style, rec []pair) (*drawing.Hatch, error) {
	h := &drawing.Hatch{Style: st}
	i := 0
	for ; i < len(rec) && rec[i].code != 91; i++ {
	}
	if i == len(rec) {
		return h, nil
	}
	nloops, err := p.int(rec[i])
	if err != nil {
		return nil, err
	}
	i++
	for l := 0; l < nloops; l++ {
		for ; i < len(rec) && rec[i].code != 92; i++ {
		}
		if i == len(rec) {
			return nil, &SyntaxError{p.line, "HATCH has fewer boundary loops than group 91 says"}
		}
		flags, err := p.int(rec[i])
		if err != nil {
			return nil, err
		}
		i++
		if flags&2 == 0 {
			if p.x == nil {
				return nil, nil // edge boundary: only with Expand
			}
			loop, n, err := p.edges(rec[i:])
			if err != nil || loop == nil {
				return nil, err
			}
			h.Loops = append(h.Loops, loop)
			i += n
			continue
		}
		var loop []drawing.Vertex
		n := -1
		for ; i < len(rec); i++ {
			g := rec[i]
			if g.code == 92 || g.code == 97 || g.code == 75 {
				break
			}
			switch g.code {
			case 93:
				if n, err = p.int(g); err != nil {
					return nil, err
				}
			case 10:
				if err := p.take(1); err != nil {
					return nil, err
				}
				f, err := p.float(g)
				if err != nil {
					return nil, err
				}
				loop = append(loop, drawing.Vertex{P: drawing.Point{X: f}})
			case 20, 42:
				if len(loop) == 0 {
					continue
				}
				f, err := p.float(g)
				if err != nil {
					return nil, err
				}
				if g.code == 20 {
					loop[len(loop)-1].P.Y = f
				} else {
					loop[len(loop)-1].Bulge = f
				}
			}
		}
		if n >= 0 && n != len(loop) {
			return nil, &SyntaxError{p.line, fmt.Sprintf("HATCH loop has %d vertices, group 93 says %d", len(loop), n)}
		}
		h.Loops = append(h.Loops, loop)
	}
	return h, nil
}
