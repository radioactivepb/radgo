package dwg

import (
	"bytes"
	"cmp"
	"encoding/binary"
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
	// DefaultMaxFileSize is the default limit on the file size, in
	// bytes. Read holds the whole file in memory.
	DefaultMaxFileSize = 256 << 20
	// DefaultMaxObjects is the default limit on the entries of the
	// file's object map (every object, not only entities).
	DefaultMaxObjects = 1 << 22
	// DefaultMaxEntities is the default limit on entities kept, and
	// separately on layer, linetype and text style table entries
	// counted together across the three tables.
	DefaultMaxEntities = 1 << 20
	// DefaultMaxVertices is the default limit on polyline and hatch
	// vertices, hatch paths, spline control points and knots and
	// linetype dashes, summed over the file. From R2004 on a cap that
	// grows with the file applies too; see [ReadOptions].
	DefaultMaxVertices = 1 << 24
)

var (
	// ErrTooLarge is returned, wrapped, when a file goes over a
	// [ReadOptions] limit, or when its objects overlap so much that
	// decoding them would take far more work than the file's size
	// warrants.
	ErrTooLarge = errors.New("dwg: file too large")
	// ErrFormat is returned, wrapped with details, for a file that is
	// not a well-formed DWG file: a bad sentinel or CRC, a section or
	// object outside the file, a dangling handle, a truncated object.
	ErrFormat = errors.New("dwg: malformed file")
)

// ReadOptions are options for [Read]. The zero value and nil are the
// defaults, which are safe for untrusted input.
//
// The memory Read uses follows these limits, not the file size alone:
// a decoded entity takes more memory than its bytes in the file. With
// MaxFileSize set to 1 MiB and the other limits at their defaults, a
// file can still make Read allocate 20 MiB or more (a 0.6 MB file of
// 20,000 circles allocates about 13 MB). Lower MaxEntities and
// MaxVertices too to bound memory more tightly.
//
// A negative limit means no limit, for trusted files only: a hostile
// file can then make Read use up memory. With no MaxFileSize, Read
// reads the whole stream into memory, however long it is; with no
// MaxObjects, MaxEntities or MaxVertices, a small file can still
// decode into far more memory than its size. Read's cap on decoding
// work for overlapping objects, and on what the pages of a file from R2004 on
// decompress to (64 times the file, plus 4 MiB), which grow with the file
// size, apply whatever the limits. So does a cap on the vertices, control
// points, knots and dashes of a file from R2004 on: 65,536 and one more for every
// two bytes that its objects decompress to, which no file with that many
// different points reaches.
type ReadOptions struct {
	// MaxFileSize limits the file size, in bytes, and from R2004 on, whose
	// pages are compressed, their decompressed size too. Zero means
	// DefaultMaxFileSize; a negative value means no limit, which is
	// math.MaxInt-1, as is any value above it. Read holds the file in
	// memory, so a limit beyond what the machine can allocate can
	// fail as the Go runtime does when out of memory.
	MaxFileSize int64
	// MaxObjects limits the object map entries. Zero means
	// DefaultMaxObjects; a negative value means no limit.
	MaxObjects int
	// MaxEntities limits the entities kept, and separately the layer,
	// linetype and text style table entries, counted together across
	// the three tables. Zero means DefaultMaxEntities; a negative
	// value means no limit.
	MaxEntities int
	// MaxVertices limits the vertices, control points, knots and
	// linetype dashes kept, summed over the file; each hatch path
	// counts as one more. Zero means DefaultMaxVertices; a negative
	// value means no limit.
	MaxVertices int
	// SkipUnsupported makes Read do with an entity that the drawing model
	// cannot hold what cad/dxf's Read does, where it otherwise returns
	// ErrUnsupported. It leaves out the types it does not know, such as an
	// INSERT or MTEXT.
	//
	// An entity it knows that does not lie in the XY plane, by its height or
	// its extrusion, reads as it looks from above: lines and splines lose
	// their Z, mirrored entities (extrusion 0,0,-1) read where CAD programs
	// draw them, and a circle or arc in a tilted plane becomes an Ellipse.
	// Left out is what this cannot keep: polylines and hatches with bulges and
	// TEXT in a tilted plane, circles, arcs and ellipses seen edge on, an
	// extrusion of zero, and a projection too large for a float64. A thickness
	// is dropped; so are the pattern or gradient of a HATCH, its link to the
	// objects it fills, and the backwards or upside down flag of a TEXT, which
	// then read as a solid hatch and a plain text. A polyline whose width
	// changes reads with a LineWidth of 0.
	//
	// Still left out are hatches bounded by edges instead of polylines, as in
	// cad/dxf, and, unlike there, LWPOLYLINEs without points, hatch paths of
	// fewer than two, and rational splines. A spline that the file stores as fit
	// points only reads as the cubic through them, also where it may miss them
	// by a tolerance. Left out too are curve-fit POLYLINEs; cad/dxf reads POLYLINEs with
	// its Expand only.
	//
	// A damaged file is still ErrFormat, and what
	// concerns the whole file still ErrUnsupported: its version,
	// encryption, and a block record with a count of inserts in R2000 and R2004
	// files.
	//
	// Experimental: may change or be removed in a minor release.
	SkipUnsupported bool
	// Expand also reads what CAD programs keep in blocks and in entity types
	// that cad/drawing doesn't model, as entities that it does model: see
	// "Expanding" at [Read]. The result is that of cad/dxf's Read with its
	// Expand, but for what is said there.
	//
	// Expand includes SkipUnsupported: what cannot be shown even so is left
	// out and counted in Skipped, and setting both is the same as Expand
	// alone. It is off by default because the drawing then no longer says
	// what was a block or a dimension.
	//
	// Every copy of a block counts, with all in it, against MaxEntities and
	// MaxVertices; against MaxVertices also the bytes beyond 256 of its
	// names and text. MaxEntities also limits the blocks that are read, with their
	// entities, and the work: a file whose copies hold more than four times as
	// many things to look at is ErrTooLarge even if they give no entity. The
	// cap on vertices that grows with the file limits what is read from it,
	// not the copies.
	//
	// Where MaxEntities or MaxVertices is zero, the copies are also limited
	// by the size of the file: 262,144 entities and 16 for each byte, and
	// 2,097,152 vertices and 256 for each byte. CAD programs write far fewer;
	// set the limit to read a small file that stands for more.
	//
	// Experimental: may change or be removed in a minor release.
	Expand bool
	// Skipped, if not nil, is where Read puts how many entities
	// SkipUnsupported or Expand left out, by the name of their type in DXF
	// ("INSERT", "MTEXT", "HATCH"; a type that the file does not name is
	// "type" and its number): a new map, or nil if there were none.
	// A POLYLINE counts once, without its vertices. With Expand, entities in
	// blocks count once for each copy of the block, invisible entities and
	// attribute definitions in blocks do not count, DIMENSION stands for all
	// kinds of dimension, and a file with more than 256 types has the rest
	// under "other".
	// Read sets it only when it returns a drawing, so set it to nil before
	// Read uses the options again, and do not use options with Skipped in two
	// calls at once. The names of types that other programs made come from
	// the file; they can be long, or hold any character.
	//
	// Experimental: may change or be removed in a minor release.
	Skipped *map[string]int
}

// ReadFile reads the DWG file at path, as [Read] does.
func ReadFile(path string, opt *ReadOptions) (*drawing.Drawing, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Read(f, opt)
}

// Read reads a DWG file of AutoCAD 2000 (AC1015), 2004 (AC1018), 2007
// (AC1021), 2010 (AC1024), 2013 (AC1027) or 2018 (AC1032) into a drawing; the
// file says which it is. It reads what [Write] stores, so that files can be
// checked, for example against the DXF of the same drawing: the model
// space LINE, CIRCLE, ARC, 2D POLYLINE (with its VERTEX and SEQEND
// entities), LWPOLYLINE, ELLIPSE, SPLINE, TEXT and solid HATCH entities, the LAYER,
// LTYPE and STYLE tables, the INSUNITS, EXTMIN and EXTMAX header
// variables, and the sheets (Drawing.Layouts). A sheet is a layout with a
// paper size and, besides the sheet's own, a viewport that looks straight
// down on the model without a turn; of several the largest counts, and
// its scale gives the window for the whole paper. Entities drawn on the
// sheet itself are skipped, a sheet that is damaged or holds something
// Write does not store is left out without an error, and so are the other objects of the file (the
// dimension and multiline styles, for example).
//
// The result follows what cad/dxf's Read returns for the same drawing
// written as DXF, so the two can be compared: Style.Layer is empty for
// layer "0", Style.Color is the palette colour of an ACI from 1 to 255,
// a TEXT that names the Standard style has an empty TextStyle, the
// Standard style and the ByLayer, ByBlock and Continuous linetypes are
// left out of the tables, units other than inches (INSUNITS 1) and
// unitless (0) read as millimetres, \U+XXXX escapes are expanded, the
// TEXT control codes %%d, %%p, %%c and %%% become °, ±, Ø and %, and a
// TEXT of height 0 takes its style's fixed height. Arc angles, stored
// in radians, read in degrees (so they can differ from the DXF values
// in the last bits), and a TEXT width factor of 0, which Write stores
// as 1, reads as 1. A polyline's constant width is kept in
// Style.LineWidth. Up to R2004 bytes outside ASCII,
// which Write never stores, are read by the code page the file names, if
// that is 1250, 1251 or 1252, and as Windows-1252 otherwise; from R2007 on
// the strings of a file are Unicode. Escapes have four
// hex digits, with characters beyond U+FFFF as surrogate pairs, as
// cad/dxf and Write store them.
//
// A layer reads with its colour index, lineweight, linetype and states
// (see [drawing.Layer]). A layer's weight code that is not one of the
// standard lineweights reads as the default weight, and a linetype handle
// that names no linetype as Continuous (an empty Linetype). DEFPOINTS (in
// any case) reads as NoPlot, whatever the file says.
//
// AutoCAD stores its polylines as LWPOLYLINE, and Write does from R2004 on. One
// reads as a [drawing.Polyline] with its bulges, its closed flag and, where
// all its widths are the same, that width; by default its elevation, thickness and
// normal must be the plain ones.
//
// The true colours of files from R2004 on set TrueColor and Color, as those
// of a DXF file do. So does a colour from a colour book from R2007 on; the
// names of the colour and its book are not kept.
//
// Read has read four R2004 files that AutoCAD 2004 saved: lines, layers with
// every setting, each entity Write stores with sheets and text styles, and
// 3,301 entities. Beside the DXF files they were made from, AutoCAD had
// worked out again the extents, where aligned text starts, how wide fitted
// text is, the index beside an entity's true colour and the font file of a
// bold style.
//
// It has also been tried on drawings that AutoCAD 2007 and later saved in the
// 2007, 2010, 2013 and 2018 formats. Everything in them that Read knows gives what
// cad/dxf's Read gives for the DXF files beside them, but for the extents and
// a few small things that PROVENANCE.md lists. Most of them hold an entity that Read refuses, though, as the next
// paragraphs say.
//
// Two values read without an error although cad/dxf's Read keeps them:
// an entity colour index outside 0 to 256 reads as ByLayer, and a
// lineweight code that is not one of the standard lineweights or
// ByLayer, ByBlock or Default reads as the default lineweight (the
// zero Style.Lineweight).
//
// Read returns an error wrapping ErrUnsupported for another DWG
// version, and for any entity or field in model space that Write does
// not produce and the drawing model cannot hold, such as an INSERT,
// MTEXT or a 3D entity, a pattern-filled or associative hatch, a
// rational spline, a curve-fit polyline, a polyline whose width changes or
// that has an elevation, an entity with thickness or
// a non-default extrusion, a hatch with a gradient, or an encrypted file. Files from
// other programs commonly hold some of these;
// [ReadOptions].SkipUnsupported projects such entities on the XY plane, simplifies
// them or leaves them out instead, as cad/dxf's Read does, and Expand also reads
// blocks and more types. Read returns an error
// wrapping ErrFormat for a malformed file (including a NaN or infinite
// coordinate, size, angle, knot or dash, which cad/dxf's Read refuses
// too, and an object of a file from R2004 on that two blocks or polylines, or one
// twice, list as their own), one wrapping ErrTooLarge past a limit, or the error from r.
// Read never panics on bad input. The memory it uses is bounded by a
// multiple of the file size and the ReadOptions limits: for a file
// Write wrote (20,000 circles, or lines, text and circles), Read
// allocates in total about 12 times the file size at the default
// limits when r's size is known (a regular *os.File, *bytes.Reader,
// *strings.Reader or *bytes.Buffer) and about 15
// to 17 times when it is not, and the heap peaks at about 5 to 9
// times it. Those are measured figures, and an entity mix with more
// small objects can cost more (up to about 23 times in total). A
// crafted object map adds no more than an honest file of the same
// size costs (about 9 times the file size; see
// TestReadHostileObjectMap and TestReadObjectMapAtCapAlloc). Those are
// figures for R2000. An LWPOLYLINE takes the least space for its points: a
// crafted R2000 file of equal ones can cost up to about 50 times its size,
// up to MaxVertices.
//
// Files from R2004 on are compressed: 20,000 circles cost about 40 times the file
// size. What a crafted file can cost goes by what its pages decompress to:
// Read allocates in total up to about 30 times that, plus 2 MB (measured
// with files of each entity and table that Write makes; circles, layers and
// knots cost the most, 26 to 30 times, and linetypes without dashes 31 times
// from R2007 on). The pages decompress to 64 times the
// file size plus 4 MiB at most, and never to more than MaxFileSize, so for
// untrusted files on a small machine lower MaxFileSize: 8 MiB, say, keeps
// Read under about 250 MB. With Expand, copies of blocks and short lines of MTEXT
// cost more, up to about 400 bytes for each byte; MaxEntities and
// MaxVertices bound it.
//
// The header, entity and object CRCs are checked (the spec gives their
// seeds), and every checksum of the pages of a file from R2004 on; the object map CRCs,
// and the class section CRC of R2000, are not, because the
// spec does not give theirs (see PROVENANCE.md).
//
// # Expanding
//
// With [ReadOptions].Expand, Read also takes the following, in the place
// they have in the file, as cad/dxf's Read does with its Expand:
//
//   - INSERT and MINSERT: the entities of the block, with the insert's scales
//     (which may differ in x and y), rotation, mirroring, array and nested
//     blocks, and its ATTRIB texts. ByBlock colours, linetypes and lineweights
//     become the insert's, and entities on layer 0 come on the insert's
//     layer. If that layer is frozen, all of the block comes on it.
//     The clipping of an insert (XCLIP) is not looked at: all of the
//     block shows. Inserts of an external reference are left out.
//   - All kinds of dimension, and tables: the block that holds their picture.
//   - MTEXT, and from R2018 on attributes of several lines: one Text for
//     each line. The height, width, slant and colour codes at the start of a line
//     count for all of it; other formatting is dropped, fractions read as
//     1/2, and columns as one. Where the text wraps by itself, Read
//     estimates the breaks, because it has no fonts.
//   - POLYLINE, in two dimensions with bulges and in three as its
//     projection, also with a curve fit, as the points of the curve;
//     meshes are left out.
//   - LEADER: its line, without the arrowhead, and straight also where it
//     is a spline.
//   - SOLID and TRACE: a solid Hatch. 3DFACE: its visible edges.
//   - POINT: a Line without length.
//   - ATTDEF outside of blocks: its tag, as CAD programs show it.
//   - HATCH with a boundary of lines and circular arcs, if it is solid. A
//     hatch with a pattern, which SkipUnsupported alone reads as if it were
//     solid, is left out.
//   - Rational SPLINEs, without their weights, as in cad/dxf.
//
// Invisible entities are skipped. Left out are, among others, XLINE and
// RAY, which have no end, MULTILEADER, MLINE, images, solids and everything
// in a tilted plane where the projection cannot be kept, such as inserts and
// text, and polylines and hatch paths of fewer than two points, which cad/dxf
// gives as they are. The variable ATTMODE, which hides or shows all attributes, is not
// looked at.
//
// The same drawing saved as DXF gives the same entities, but for what only
// one of the files holds: the short last line of a LEADER beside its text is
// in the DXF; a SPLINE that passes its fit points at a distance, within a
// tolerance, goes through them here; the size of the text in table cells can differ,
// because the DWG says it more exactly; and the start of aligned text and the
// width of fitted text are what the program that saved the file worked out.
//
// A block is read when something shows it, so damage in one that nothing
// shows is not noticed, and it does not count against MaxEntities. An
// insert that names no block is left out; one whose block is no block of the file
// is ErrFormat. In R2000 and R2004 files Expand also takes common fields that
// are ErrUnsupported otherwise, because they come with blocks: counts of
// inserts, entities linked in short form or by relative handles, proxy
// graphics and plot style handles. These follow the specification and have
// not been tried on R2000 files that AutoCAD saved.
//
// Read reads all of r into memory first. It is safe for concurrent
// use.
func Read(r io.Reader, opt *ReadOptions) (*drawing.Drawing, error) {
	lim := readLimits(opt)
	var head [6]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("%w: file too short", ErrFormat)
		}
		return nil, err
	}
	if err := checkVersion(head[:]); err != nil {
		return nil, err
	}
	buf := make([]byte, 0, initialCap(r, int64(len(head)), lim.MaxFileSize))
	b, err := readAll(append(buf, head[:]...), io.LimitReader(r, lim.MaxFileSize-int64(len(head))+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > lim.MaxFileSize {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrTooLarge, lim.MaxFileSize)
	}
	f, err := parseFile(b, lim, false)
	if err != nil {
		return nil, err
	}
	f.fileSize = int64(len(b))
	f.anyEntities = opt == nil || opt.MaxEntities == 0
	f.anyVertices = opt == nil || opt.MaxVertices == 0
	return f.toDrawing()
}

// initialCap is the capacity to allocate for the file's bytes, given r
// after its first n bytes were read. The size is taken only from types
// whose reported size is the data itself: a regular *os.File (Stat,
// less the bytes before its current offset), *bytes.Reader,
// *strings.Reader and *bytes.Buffer (Len, the unread bytes, which are
// already in memory). Any other reader starts small and readAll grows
// the buffer, so a Len or Size method that lies costs nothing; that
// includes *io.SectionReader, whose Size is only the bound it was built
// with, not the data under it. A known size gets a
// byte over, for the read that finds the end of the file, and at most
// one byte past maxSize, the largest Read accepts.
func initialCap(r io.Reader, n, maxSize int64) int {
	const small = 512
	var total int64
	switch v := r.(type) {
	case *os.File:
		if fi, err := v.Stat(); err == nil && fi.Mode().IsRegular() {
			total = fi.Size()
			if off, err := v.Seek(0, io.SeekCurrent); err == nil && off >= n {
				total -= off - n // a file not read from its start
			}
		}
	case *bytes.Reader:
		total = n + int64(v.Len())
	case *strings.Reader:
		total = n + int64(v.Len())
	case *bytes.Buffer:
		total = n + int64(v.Len())
	}
	if total <= 0 {
		return small
	}
	total++
	if total > maxSize+1 {
		total = maxSize + 1
	}
	if total < small {
		return small
	}
	return int(total)
}

// readAll appends r to b until EOF, as io.ReadAll does. Unlike
// bytes.Buffer, which panics past about half of math.MaxInt, it only
// grows by append, so a MaxFileSize the platform cannot address fails
// as an allocation, not as a panic in Read.
func readAll(b []byte, r io.Reader) ([]byte, error) {
	for {
		n, err := r.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err != nil {
			if err == io.EOF {
				return b, nil
			}
			return nil, err
		}
		if len(b) == cap(b) {
			b = append(b, 0)[:len(b)]
		}
	}
}

func readLimits(opt *ReadOptions) ReadOptions {
	var o ReadOptions
	if opt != nil {
		o = *opt
	}
	switch {
	case o.MaxFileSize == 0:
		o.MaxFileSize = DefaultMaxFileSize
	case o.MaxFileSize < 0 || o.MaxFileSize > math.MaxInt-1:
		// No limit. The file must fit in a []byte, with the byte
		// past the limit that shows a file is too large.
		o.MaxFileSize = math.MaxInt - 1
	}
	o.MaxObjects = limit(o.MaxObjects, DefaultMaxObjects)
	o.MaxEntities = limit(o.MaxEntities, DefaultMaxEntities)
	o.MaxVertices = limit(o.MaxVertices, DefaultMaxVertices)
	o.SkipUnsupported = o.SkipUnsupported || o.Expand
	return o
}

// limit resolves a count limit: zero is def and a negative value is no
// limit.
func limit(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return math.MaxInt
	}
	return v
}

// checkVersion checks the version ID (§3.2.1 p. 19).
func checkVersion(b []byte) error {
	switch v := string(b[:6]); {
	case v == string(R2000), v == string(R2004), v == string(r2007), v == string(r2010), v == string(r2013), v == string(r2018):
		return nil
	case strings.HasPrefix(v, "AC1") && len(strings.Trim(v[3:], "0123456789")) == 0:
		return fmt.Errorf("%w: version %s (%s, %s, %s, %s, %s and %s are read)", ErrUnsupported, v, R2000, R2004, r2007, r2010, r2013, r2018)
	}
	return fmt.Errorf("%w: not a DWG file", ErrFormat)
}

// rdObj is one decoded object: its framing and, for entities, the
// common entity data (§20.1, §20.2, §20.4.1-2).
type rdObj struct {
	typ    int
	handle uint64
	at     int
	main   *bitReader // positioned after the common data
	hs     *bitReader // handle stream, positioned after the common handles
	noXdic bool       // no extension dictionary handle is stored
	end    int        // bit position where the data ends: up to R2004 the handle stream starts there
	size   int        // bytes after the MS size, before the CRC
	// Values Read does not use, kept for the strict test reader.
	reactors int
	reactor  uint64 // the last one
	xdic     uint64
	ltscale  float64
	invis    int
	// entity common data
	entity  bool
	mode    int
	owner   uint64
	prev    uint64
	next    uint64
	nolinks bool
	color   color
	book    uint64 // the colour object, if any
	ltflags int
	ltype   uint64
	layer   uint64
	lweight int
	eedAt   int // bit position of the extended data in main
	f       *rdFile
}

type rdClass struct {
	dxf    string
	entity bool
}

// strictChecks are the strict test reader's checks of values Write
// fixes, run when set (never by Read).
type strictChecks struct {
	file       func(f *rdFile, d *drawing.Drawing) error
	layer      func(f *rdFile, name string, flags int, plotStyle, ltype uint64) error
	modelSpace func(f *rdFile, name string, blk, endblk, layout uint64) error
}

// objInfo is what the strict test reader's index keeps of each object.
type objInfo struct {
	typ    int
	at     int
	owner  uint64
	entity bool
}

type rdFile struct {
	ver      Version
	b        []byte // what object offsets count in: the file, or from R2004 on the objects section
	lim      ReadOptions
	strict   bool // the test reader: check every value Write fixes
	exact    bool // a test of files that others wrote: check the end of every object
	chk      *strictChecks
	hdr      map[string]any
	classes  map[int]rdClass
	omap     map[uint64]int
	recs     map[int][2]int // section locators: number -> offset, size
	imageAt  int
	template []byte            // for the strict test reader
	page     *textenc.Encoding // of the text before R2007; nil is Windows-1252
	// longSizes: the sizes of the header and classes sections have 64 bits
	// (§9 p. 70, §10.2 p. 85).
	longSizes bool
	backed    int64 // bytes of b that pages of the file hold: all but R2004's pages of zeros
	fileSize  int64 // bytes of the file
	// The caller set no limit, so copies of blocks go by the file's size.
	anyEntities, anyVertices bool
	work                     int64            // bytes left in the decode budget
	verts                    int              // vertices left
	vertsMax                 int              // the limit they started from
	books                    map[uint64]color // the colour objects read, by handle
	claimed                  map[uint64]bool  // R2004: the objects found in a list of owned ones
	tab                      *tables          // for tests
	// Filled by the strict test reader only.
	objs map[uint64]objInfo
	refs []href // every handle reference seen
}

// formatErr wraps ErrFormat.
func formatErr(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrFormat}, a...)...)
}

// unsupported wraps ErrUnsupported.
func unsupported(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrUnsupported}, a...)...)
}

// tooLarge wraps ErrTooLarge.
func tooLarge(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrTooLarge}, a...)...)
}

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// parseFile reads the file header, the header variables, the classes
// and the object map. Objects are decoded when they are looked up.
func parseFile(b []byte, lim ReadOptions, strict bool) (*rdFile, error) {
	f := &rdFile{
		b: b, lim: lim, strict: strict,
		classes: map[int]rdClass{}, recs: map[int][2]int{},
		vertsMax: lim.MaxVertices, backed: int64(len(b)),
	}
	if len(b) < 0x19 {
		return nil, formatErr("file too short")
	}
	f.ver = Version(b[:6]) // Read has checked it
	f.page = codePages[int(b[0x13])|int(b[0x14])<<8]
	f.longSizes = f.ver >= r2018 || f.ver >= r2010 && b[0x0B] > 3
	var header, classes, omap []byte
	var err error
	if f.ver >= R2004 {
		header, classes, omap, err = f.sectionsR2004()
	} else {
		header, classes, omap, err = f.sectionsR2000()
	}
	if err != nil {
		return nil, err
	}
	// Each object is decoded about twice (looked up from its table or
	// list, and from its parent); overlapping objects could make that
	// quadratic, so the work is capped.
	f.work = 4*f.backed + 1<<20
	if f.ver >= R2004 {
		// A page of equal points or knots takes almost nothing in the
		// file, and two to four bits each in the objects.
		f.vertsMax = int(min(int64(f.vertsMax), f.backed/minVertexBytes+1<<16))
	}
	f.verts = f.vertsMax

	// §9: the header variables section.
	hd, err := f.sentinelSection(header, sentHeaderStart, sentHeaderEnd, true)
	if err != nil {
		return nil, fmt.Errorf("header: %w", err)
	}
	if f.hdr, err = f.readHeaderVars(hd); err != nil {
		return nil, err
	}
	if err := f.readClasses(classes); err != nil {
		return nil, err
	}

	// §23: object map. The first pass checks it and counts its
	// entries, so the map is allocated once at its final size.
	n, err := f.objectMap(omap, nil)
	if err != nil {
		return nil, err
	}
	f.omap = make(map[uint64]int, n)
	if _, err := f.objectMap(omap, f.omap); err != nil {
		return nil, err
	}
	return f, nil
}

// sectionReader reads the sections of a file from R2004 on, each once: a
// containerReader, or for R2007 a reader2007.
type sectionReader interface {
	section(name string) ([]byte, error)
	// backed says how many bytes of a section that was read are in the
	// file; the others belong to pages of zeros, which are not stored.
	backed(name string) int64
}

// openSections opens the container of the file b of version ver.
func openSections(b []byte, ver Version, max int64, strict bool) (sectionReader, error) {
	if ver == r2007 {
		return open2007(b, max)
	}
	return openContainer(b, max, strict)
}

// sectionsR2004 opens the container of a file from R2004 on and returns
// three of its sections. From then on f.b is the section of the objects.
func (f *rdFile) sectionsR2004() (header, classes, omap []byte, err error) {
	con, err := openSections(f.b, f.ver, f.lim.MaxFileSize, f.strict)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, s := range []struct {
		name string
		to   *[]byte
	}{{secHeader, &header}, {secClasses, &classes}, {secHandles, &omap}, {secObjects, &f.b}} {
		if *s.to, err = con.section(s.name); err != nil {
			return nil, nil, nil, err
		}
	}
	f.backed = con.backed(secObjects)
	return header, classes, omap, nil
}

// sectionsR2000 reads the file header of an R2000 file and returns the
// sections its locators name.
func (f *rdFile) sectionsR2000() (header, classes, omap []byte, err error) {
	b, strict := f.b, f.strict
	bad := func(format string, a ...any) ([]byte, []byte, []byte, error) {
		return nil, nil, nil, formatErr(format, a...)
	}
	// §3.2.1: six zeros and a one after the version ID.
	if strict && !bytes.Equal(b[6:13], []byte{0, 0, 0, 0, 0, 0, 1}) {
		return bad("bytes 6-12 % x", b[6:13])
	}
	f.imageAt = int(le32(b[0x0D:]))
	// §3.2.6: section locator records of RC number, RL seeker, RL size.
	n := int(le32(b[0x15:]))
	if n < 3 || n > 6 || strict && n != 5 {
		return bad("%d section locators", n)
	}
	p := 0x19
	if p+9*n+18 > len(b) {
		return bad("file too short")
	}
	for i := 0; i < n; i++ {
		at, size := int64(le32(b[p+1:])), int64(le32(b[p+5:]))
		if at+size > int64(len(b)) {
			return bad("section %d outside the file", b[p])
		}
		f.recs[int(b[p])] = [2]int{int(at), int(size)}
		p += 9
	}
	// §3.2.6: CRC from the start of the file, seed 0, XOR 0x3CC4 for
	// five records.
	crc := crc8(0, b[:p])
	if n == 5 {
		crc ^= crcXor5
	}
	if strict || n == 5 {
		if crc != binary.LittleEndian.Uint16(b[p:]) {
			return bad("file header CRC")
		}
	}
	if !bytes.Equal(b[p+2:p+18], sentFileHeader[:]) {
		return bad("file header sentinel")
	}
	for i := 0; i < 3; i++ {
		if _, ok := f.recs[i]; !ok {
			return bad("no section locator %d", i)
		}
	}
	part := func(i int) []byte { return b[f.recs[i][0] : f.recs[i][0]+f.recs[i][1]] }
	return part(0), part(1), part(2), nil
}

// readClasses reads the classes section (§10.1 p. 84, §10.2 pp. 84-85).
func (f *rdFile) readClasses(s []byte) error {
	// Of R2000's classes section only AutoCAD's files say what the CRC is.
	cd, err := f.sentinelSection(s, sentClassesStart, sentClassesEnd, f.strict || f.ver >= R2004)
	if err != nil {
		return fmt.Errorf("classes: %w", err)
	}
	cr := &bitReader{b: cd}
	end := len(cd)*8 - 8*8 + 1 // too few bits for a class are left from there on
	if f.ver >= r2007 {
		if cr, _, err = f.wideSection(cd); err != nil {
			return fmt.Errorf("classes: %w", err)
		}
		end = cr.end
	}
	highest := 0
	if f.ver >= R2004 {
		highest = int(cr.bs())
		cr.rc()
		cr.rc()
		cr.bit()
	}
	last := 0
	for cr.p < end && cr.err == nil {
		num := int(cr.bs())
		cr.bs() // version, proxy flags
		cr.text()
		cr.text()
		dxf := cr.text()
		cr.bit()
		id := cr.bs()
		if f.ver >= R2004 {
			cr.bl() // count of objects
			cr.bl() // DWG version
			cr.bl() // maintenance version
			cr.bl() // unknown
			cr.bl()
		}
		if cr.err == nil && id != 0x1F2 && id != 0x1F3 {
			return formatErr("class %d item class id %#x", num, id)
		}
		f.classes[num] = rdClass{dxf: dxf, entity: id == 0x1F2}
		last = num
	}
	if cr.err != nil {
		return formatErr("classes: %v", cr.err)
	}
	if f.ver >= r2007 && cr.p != end {
		return formatErr("classes end at bit %d, not %d", cr.p, end)
	}
	if f.strict && f.ver >= R2004 && (last != highest || f.ver < r2007 && cr.left() > 7) {
		return formatErr("classes: the last is %d, not %d, %d bits left", last, highest, cr.left())
	}
	return nil
}

// minObjectBytes is the fewest bytes of a file an object of a
// well-formed file takes: its object map entry (an MC handle offset and
// an MC location offset, a byte each at least), its MS size (read in
// 2-byte units, so 2 bytes at least, as readMS does), its data and its
// CRC (2). The data holds at least a BS type (2 bits), an
// RL size (32), a nonzero handle (16: code and length, then a byte) and
// a BS extended data size (2), so 7 bytes. The true minimum is
// therefore 2 + 2 + 7 + 2 = 13; the cap stays at 12, which is safely
// below it. A map with more entries than len(b)/minObjectBytes cannot
// be well formed; refusing it keeps the memory a hostile map costs
// (about 40 bytes an entry) within about 9 times the file size. An object
// of R2010 has a shorter type and no RL, but the size of its handle stream
// and a handle for its owner: no fewer than 12 bytes with its map entry.
const minObjectBytes = 2 + 1 + 7 + 2

// minVertexBytes is the fewest bytes of an R2004 file's objects that Read
// expects a vertex, control point, knot or dash to take, on average over
// the file and beyond the first 65,536. Points that differ in one
// coordinate take 4.5 bytes or more (§2.9 p. 12).
const minVertexBytes = 2

// maxMapSection is the largest size of an object map section that Read
// takes. The spec cuts them off at 2032 (§23.1 p. 243), but AutoCAD 2004
// goes to 2033: it seems to end a section with the entry that reaches 2032,
// and an entry takes up to 18 bytes.
const maxMapSection = 2031 + 18

// objectMap reads the object map sections in om (§23.1) and returns the
// count of entries. When omap is not nil, the entries are stored in it.
func (f *rdFile) objectMap(om []byte, omap map[uint64]int) (int, error) {
	b := f.b
	maxN := int(f.backed / minObjectBytes)
	n := 0
	for {
		// The offsets start again from 0 in each section.
		var lastH uint64
		lastLoc := int64(0)
		if len(om) < 4 {
			return 0, formatErr("object map truncated")
		}
		size := int(om[0])<<8 | int(om[1])
		if size < 2 || size > maxMapSection || size+2 > len(om) {
			return 0, formatErr("object map section size %d", size)
		}
		if f.strict && crc8(crcSeedSection, om[:size]) != uint16(om[size])<<8|uint16(om[size+1]) {
			return 0, formatErr("object map CRC")
		}
		data := om[2:size]
		for len(data) > 0 {
			dh, k, err := readUMC(data)
			if err != nil || dh == 0 {
				return 0, formatErr("object map handle offset %d", dh)
			}
			data = data[k:]
			dl, k, err := readMC(data)
			if err != nil {
				return 0, formatErr("object map location: %v", err)
			}
			data = data[k:]
			if lastH+dh < lastH {
				return 0, formatErr("object map handle over 64 bits")
			}
			lastH += dh
			if dl < -int64(len(b)) || dl > int64(len(b)) {
				return 0, formatErr("object map location offset %d", dl)
			}
			lastLoc += dl
			if lastLoc < 0 || lastLoc >= int64(len(b)) {
				return 0, formatErr("object %X at %d, outside the file", lastH, lastLoc)
			}
			if n >= f.lim.MaxObjects {
				return 0, fmt.Errorf("%w: more than %d objects", ErrTooLarge, f.lim.MaxObjects)
			}
			if n >= maxN {
				return 0, formatErr("object map has more entries than %d bytes can hold", f.backed)
			}
			n++
			if omap != nil {
				if _, dup := omap[lastH]; dup {
					return 0, formatErr("object map lists object %X twice", lastH)
				}
				omap[lastH] = int(lastLoc)
			}
		}
		om = om[size+2:]
		if size == 2 {
			break
		}
	}
	if f.strict && len(om) != 0 {
		return 0, formatErr("%d bytes after the object map", len(om))
	}
	return n, nil
}

// sentinelSection checks the section s framed by sentinels with an RL size
// and a CRC seeded 0xC0C1 over size and data (§9 pp. 70, 80; §10.1
// p. 84), and returns the data. The CRC is checked when checkCRC is set.
func (f *rdFile) sentinelSection(s []byte, start, end [16]byte, checkCRC bool) ([]byte, error) {
	if f.strict && f.ver >= R2004 && start == sentClassesStart {
		// Eight unknown bytes follow, zeros from Write (§10.1 p. 84). Read
		// goes by the size alone.
		end := max(0, len(s)-8)
		if !bytes.Equal(s[end:], make([]byte, 8)) {
			return nil, formatErr("after the end sentinel: % x", s[end:])
		}
		s = s[:end]
	}
	if len(s) < 38 || !bytes.Equal(s[:16], start[:]) {
		return nil, formatErr("start sentinel")
	}
	n, at := int64(le32(s[16:])), int64(20)
	if f.longSizes {
		if at = 24; le32(s[20:]) != 0 {
			return nil, formatErr("size over 32 bits")
		}
	}
	if at+n+2+16 > int64(len(s)) || f.strict && at+n+2+16 != int64(len(s)) {
		return nil, formatErr("size %d does not fit section size %d", n, len(s))
	}
	if checkCRC && crc8(crcSeedSection, s[16:at+n]) != binary.LittleEndian.Uint16(s[at+n:]) {
		return nil, formatErr("CRC")
	}
	if !bytes.Equal(s[at+n+2:at+n+18], end[:]) {
		return nil, formatErr("end sentinel")
	}
	return s[at : at+n], nil
}

// readObject decodes the framing and common data of the object at file
// offset at (§20.1 pp. 100-101, §20.2 pp. 101-103, §20.4.1-2
// pp. 106-108).
func (f *rdFile) readObject(at int) (*rdObj, error) {
	b := f.b
	if at < 0 || at >= len(b) {
		return nil, formatErr("object offset %d out of range", at)
	}
	size, k, err := readMS(b[at:])
	if err != nil {
		return nil, formatErr("object size: %v", err)
	}
	hbits := uint64(0) // of the handle stream
	if f.ver >= r2010 {
		var n int
		if hbits, n, err = readUMC(b[at+k:]); err != nil || hbits > 8*uint64(size) {
			return nil, formatErr("object handle stream of %d bits", hbits)
		}
		k += n
	}
	start := at + k
	if int64(size) > int64(len(b)-start-2) {
		return nil, formatErr("object size %d past the end", size)
	}
	f.work -= int64(size)
	if f.work < 0 {
		return nil, fmt.Errorf("%w: objects overlap", ErrTooLarge)
	}
	end := start + int(size)
	if crc8(crcSeedSection, b[at:end]) != binary.LittleEndian.Uint16(b[end:]) {
		return nil, formatErr("object CRC")
	}
	data := b[start:end]
	r := &bitReader{b: data, page: f.page}
	o := &rdObj{at: at, size: int(size), main: r, f: f}
	if f.ver >= r2010 {
		o.typ = r.ot()
		o.end = len(data)*8 - int(hbits)
	} else {
		o.typ = int(r.bs())
		o.end = int(r.rl())
	}
	hsAt := o.end
	if f.ver >= r2007 && r.err == nil {
		var str *bitReader
		if o.end, str, err = splitStrings(data, hsAt); err != nil {
			return nil, formatErr("object: %v", err)
		}
		r.setStrings(str)
	}
	h := r.handle()
	if r.err == nil && h.code != 0 {
		return nil, formatErr("object handle code %d", h.code)
	}
	o.handle = h.h
	// Extended data (§28 p. 261): skipped here without allocating;
	// styleEED reads it again for a STYLE.
	o.eedAt = r.p
	for r.err == nil {
		n := int(r.bs())
		if n == 0 {
			break
		}
		f.note(r.handle())
		r.skip(n)
	}
	if r.err != nil {
		return nil, formatErr("object: %v", r.err)
	}
	if o.end > len(data)*8 || o.end < r.p {
		return nil, formatErr("object handle stream at bit %d, outside %d..%d", o.end, r.p, len(data)*8)
	}
	o.hs = &bitReader{b: data, p: hsAt}
	o.entity = f.isEntity(o.typ)
	if o.entity {
		if r.bit() { // a graphic image
			n := uint64(0)
			if f.ver >= r2010 {
				n = r.bll()
			} else {
				n = uint64(uint32(r.rl()))
			}
			r.skip(int(min(n, math.MaxInt32)))
		}
		o.mode = r.bb()
		o.reactors = int(r.bl())
		o.noXdic = f.ver >= R2004 && r.bit()
		if f.ver < R2004 { // the spec has it in R2004 too, AutoCAD does not
			o.nolinks = r.bit()
		}
		if f.ver >= r2013 {
			r.bit() // has data in the data store (chapter 24)
		}
		colorRef := false
		if f.ver >= R2004 {
			o.color, colorRef = r.enc()
		} else {
			o.color = r.cmc(f.ver)
		}
		o.ltscale = r.bd()
		o.ltflags = r.bb()
		more := 0        // handles after the linetype, all hard pointers
		if r.bb() == 3 { // plot style
			more++
		}
		if f.ver >= r2007 {
			if r.bb() == 3 { // material
				more++
			}
			r.rc() // shadows
		}
		for i := 0; f.ver >= r2010 && i < 3; i++ {
			if r.bit() { // full, face and edge visual style
				more++
			}
		}
		o.invis = int(r.bs())
		o.lweight = int(r.rc())
		if err := o.common(); err != nil {
			return nil, err
		}
		switch {
		case f.ver >= R2004:
		case o.nolinks: // its neighbours have the handles beside its own
			o.prev, o.next = o.handle-1, o.handle+1
		default:
			o.prev = o.ref(4).h
			o.next = o.ref(4).h
		}
		if colorRef {
			o.book = o.ref(5).h
		}
		o.layer = o.ref(5).h
		if o.ltflags == 3 {
			o.ltype = o.ref(5).h
		}
		for ; more > 0; more-- {
			o.ref(5)
		}
	} else {
		o.reactors = int(r.bl())
		o.noXdic = f.ver >= R2004 && r.bit()
		if f.ver >= r2013 {
			r.bit() // has data in the data store
		}
		if err := o.common(); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(r.err, o.hs.err); errors.Is(err, ErrUnsupported) {
		return nil, fmt.Errorf("object %X: %w", o.handle, err)
	} else if err != nil {
		return nil, formatErr("object %X: %v", o.handle, err)
	}
	if f.strict {
		if err := o.strictCommon(); err != nil {
			return nil, formatErr("object %X: %v", o.handle, err)
		}
	}
	return o, nil
}

// common reads the owner, reactor and extension dictionary handles that
// start the handle stream (§20.1 p. 101, §20.4.2 pp. 107-108).
func (o *rdObj) common() error {
	if o.reactors < 0 || o.reactors > o.hs.left()/8 {
		return formatErr("object %X: %d reactors", o.handle, o.reactors)
	}
	if !o.entity || o.mode == 0 {
		o.owner = o.ref(4).h
	}
	for i := 0; i < o.reactors; i++ {
		o.reactor = o.ref(4).h
	}
	if !o.noXdic {
		o.xdic = o.ref(3).h
	}
	return nil
}

// strictCommon checks the common values Write fixes.
func (o *rdObj) strictCommon() error {
	// The dictionary an object is in is its one reactor.
	want := 0
	if o.owner != 0 && (o.typ == typeDictionary || o.typ == typeMlinestyle || o.typ == typePlaceholder || o.typ == typeLayout || o.typ >= 500) {
		want = 1
	}
	switch {
	case o.reactors != want:
		return fmt.Errorf("%d reactors, want %d", o.reactors, want)
	case want == 1 && o.reactor != o.owner:
		return fmt.Errorf("reactor %X, want the owner %X", o.reactor, o.owner)
	case o.f.ver >= R2004 && !o.noXdic:
		return fmt.Errorf("an extension dictionary")
	case o.xdic != 0:
		return fmt.Errorf("xdictionary %X", o.xdic)
	case o.entity && o.ltscale != 1:
		return fmt.Errorf("linetype scale %v", o.ltscale)
	case o.entity && o.invis != 0:
		return fmt.Errorf("invisible %d", o.invis)
	}
	return nil
}

// isEntity reports whether objects of type typ carry the common entity
// data: the fixed entity types of §20.3 pp. 104-105 and classes marked
// as entities (item class ID 0x1F2, §10.1 p. 84).
func (f *rdFile) isEntity(typ int) bool {
	switch {
	case typ >= 500:
		return f.classes[typ].entity
	case typ > 0 && typ < 0x2A:
		return true
	}
	switch typ {
	case 0x2B, 0x4A, typeProxyEntity: // OLEFRAME, OLE2FRAME
		return true
	case 0x2C, 0x2D, 0x2E, 0x2F, 0x4D, 0x4E:
		return true
	}
	return false
}

// typeNames are the DXF names of the entities with a fixed type (§20.3
// pp. 104-105) that a block can hold.
var typeNames = map[int]string{
	0x01: "TEXT", 0x02: "ATTRIB", 0x03: "ATTDEF", 0x07: "INSERT", 0x08: "INSERT", // MINSERT
	0x0F: "POLYLINE", 0x10: "POLYLINE", 0x11: "ARC", 0x12: "CIRCLE", 0x13: "LINE",
	0x14: "DIMENSION", 0x15: "DIMENSION", 0x16: "DIMENSION", 0x17: "DIMENSION",
	0x18: "DIMENSION", 0x19: "DIMENSION", 0x1A: "DIMENSION",
	0x1B: "POINT", 0x1C: "3DFACE", 0x1D: "POLYLINE", 0x1E: "POLYLINE", 0x1F: "SOLID",
	0x20: "TRACE", 0x21: "SHAPE", 0x22: "VIEWPORT", 0x23: "ELLIPSE", 0x24: "SPLINE",
	0x25: "REGION", 0x26: "3DSOLID", 0x27: "BODY", 0x28: "RAY", 0x29: "XLINE",
	0x2B: "OLEFRAME", 0x2C: "MTEXT", 0x2D: "LEADER", 0x2E: "TOLERANCE", 0x2F: "MLINE",
	0x4A: "OLE2FRAME", typeLwpolyline: "LWPOLYLINE", typeHatch: "HATCH", typeProxyEntity: "ACAD_PROXY_ENTITY",
}

// typeName is the DXF name of an entity type, that of its class if it has
// one, or its number if the file does not name it.
func (f *rdFile) typeName(typ int) string {
	name := typeNames[typ]
	if typ >= 500 {
		name = f.classes[typ].dxf
	}
	return cmp.Or(name, "type "+strconv.Itoa(typ))
}

// isLayout reports whether objects of type typ are LAYOUTs: by the fixed
// number or that of a class (§20.3 p. 105).
func (f *rdFile) isLayout(typ int) bool {
	return typ == typeLayout || typ >= 500 && f.classes[typ].dxf == "LAYOUT"
}

// note records a handle reference for the strict test reader.
func (f *rdFile) note(h href) {
	if f.strict || f.exact {
		f.refs = append(f.refs, h)
	}
}

// ref reads a handle reference with the expected code. Read takes the
// absolute codes 0 and 2-5, whatever the code (they only say how the
// handle owns or points); the strict test reader wants the code Write
// uses. The relative codes 6, 8, A and C (§2.13 pp. 14-15) count from the
// object's own handle; any other code is unsupported.
func (o *rdObj) ref(code int) href {
	r := o.hs
	h := r.handle()
	if !o.f.strict {
		h = h.absolute(o.handle)
	}
	switch {
	case r.err != nil:
	case h.code > 5:
		r.fail(unsupported("handle reference of code %d", h.code))
	case o.f.strict && h.code != code:
		r.fail(fmt.Errorf("handle code %d, want %d", h.code, code))
	}
	o.f.note(h)
	return h
}

// done checks that the object decoded cleanly. The strict test reader
// also checks that the main stream ended at the handle stream and the
// handle stream in the last byte.
func (o *rdObj) done() error {
	if err := errors.Join(o.main.err, o.hs.err); err != nil {
		if errors.Is(err, ErrUnsupported) {
			return err
		}
		return formatErr("object %X type %#x: %v", o.handle, o.typ, err)
	}
	if o.f.ver >= r2007 && o.main.p > o.end {
		return formatErr("object %X type %#x: data of %d bits ends at bit %d", o.handle, o.typ, o.end, o.main.p)
	}
	if !o.f.strict && !o.f.exact {
		return nil
	}
	if s := o.main.str; s != nil && s.p != s.end {
		return formatErr("type %#x: strings end at bit %d, not %d", o.typ, s.end, s.p)
	}
	if o.main.p != o.end {
		return formatErr("type %#x: data ends at bit %d, RL says %d", o.typ, o.main.p, o.end)
	}
	if o.typ == typeSeqend && !o.f.strict && o.f.ver >= r2007 && o.hs.left() >= 8 {
		o.ref(5) // AutoCAD writes a null handle more in some, and nothing says so
	}
	if pad := o.size*8 - o.hs.p; pad < 0 || pad > 7 {
		return formatErr("type %#x: %d bits after the handles", o.typ, pad)
	}
	return nil
}

// obj decodes the object with handle h, which must have type typ (any
// type if typ < 0).
func (f *rdFile) obj(h uint64, typ int) (*rdObj, error) {
	at, ok := f.omap[h]
	if !ok {
		return nil, formatErr("no object %X", h)
	}
	o, err := f.readObject(at)
	if err != nil {
		return nil, err
	}
	if o.handle != h {
		return nil, formatErr("object at %#x has handle %X, map says %X", at, o.handle, h)
	}
	if typ >= 0 && o.typ != typ {
		return nil, formatErr("object %X has type %#x, want %#x", h, o.typ, typ)
	}
	return o, nil
}

// take counts n vertices against the limit.
func (f *rdFile) take(n int) error {
	f.verts -= n
	if n < 0 || f.verts < 0 {
		return tooLarge("more than %d vertices", f.vertsMax)
	}
	return nil
}

// claim takes the object h as one that a block or a polyline of an R2004
// file lists as its own, or a sheet as its block. An object has one owner,
// which lists it once; without the check, lists that name the same objects
// again and again make Read decode far more than the file holds.
func (f *rdFile) claim(h uint64) error {
	if f.claimed[h] {
		return formatErr("object %X has two owners, or one that lists it twice", h)
	}
	if f.claimed == nil {
		f.claimed = map[uint64]bool{}
	}
	f.claimed[h] = true
	return nil
}

// readHeaderVars reads the R2000 header variables (§9 pp. 70-80),
// keeping the few Read uses and the handles the strict test reader
// checks.
func (f *rdFile) readHeaderVars(d []byte) (map[string]any, error) {
	r := &bitReader{b: d}
	hs := r // the handles are between the data, or from R2007 on after it
	wide := f.ver >= r2007
	if wide {
		var err error
		if r, hs, err = f.wideSection(d); err != nil {
			return nil, err
		}
	}
	v := map[string]any{}
	if f.ver >= r2013 {
		r.bll() // REQUIREDVERSIONS
	}
	if x := r.bd(); f.strict && x != 412148564080.0 {
		return nil, formatErr("header unknown 1: %v", x)
	}
	r.bd()
	r.bd()
	r.bd()
	for i := 0; i < 4; i++ {
		r.text()
	}
	r.bl()
	r.bl()
	r2004 := f.ver >= R2004
	bits, longs := 20, 0
	if r2004 {
		bits, longs = 21, 3
	} else {
		v["VPENT_CURRENT"] = hs.handle().h
	}
	for i := 0; i < bits; i++ {
		r.bit() // DIMASO .. PELLIPSE
	}
	for i := 0; i < 8; i++ {
		r.bs() // PROXYGRAPHICS .. PDMODE
	}
	for i := 0; i < longs; i++ {
		r.bl()
	}
	for i := 0; i < 19; i++ {
		r.bs() // USERI1 .. TEXTQLTY
	}
	for i := 0; i < 21; i++ {
		r.bd() // LTSCALE .. CELTSCALE
	}
	r.text() // MENUNAME, which the spec has up to R2004 only
	for i := 0; i < 8+longs; i++ {
		r.bl() // dates
	}
	v["CECOLOR"] = r.cmc(f.ver).index
	v["HANDSEED"] = r.handle().h // never among the handles (p. 73)
	for _, n := range []string{"CLAYER", "TEXTSTYLE", "CELTYPE", "CMATERIAL", "DIMSTYLE", "CMLSTYLE"} {
		if !wide && n == "CMATERIAL" {
			continue
		}
		v[n] = hs.handle().h
	}
	r.bd() // PSVPSCALE
	space := func(prefix string) {
		r.bd3r() // INSBASE
		v[prefix+"EXTMIN"] = r.bd3r()
		v[prefix+"EXTMAX"] = r.bd3r()
		v[prefix+"LIMITS"] = [4]float64{r.rd(), r.rd(), r.rd(), r.rd()} // LIMMIN, LIMMAX
		r.bd()
		r.bd3r()
		r.bd3r()
		r.bd3r()
		hs.handle()
		hs.handle()
		r.bs()
		hs.handle()
		for i := 0; i < 6; i++ {
			r.bd3r()
		}
	}
	space("P")
	space("")
	r.text() // DIMPOST
	r.text() // DIMAPOST
	for i := 0; i < 9; i++ {
		r.bd() // DIMSCALE .. DIMTM
	}
	if wide {
		r.bd() // DIMFXL
		r.bd() // DIMJOGANG
		r.bs() // DIMTFILL
		r.cmc(f.ver)
	}
	for i := 0; i < 6; i++ {
		r.bit()
	}
	for i := 0; i < 3; i++ {
		r.bs()
	}
	if wide {
		r.bs() // DIMARCSYM
	}
	for i := 0; i < 8; i++ {
		r.bd()
	}
	r.bd()  // DIMALTRND
	r.bit() // DIMALT
	r.bs()  // DIMALTD
	for i := 0; i < 4; i++ {
		r.bit()
	}
	for i := 0; i < 3; i++ {
		r.cmc(f.ver) // DIMCLRD/E/T
	}
	for i := 0; i < 11; i++ {
		r.bs() // DIMADEC .. DIMJUST
	}
	r.bit()
	r.bit()
	for i := 0; i < 4; i++ {
		r.bs()
	}
	r.bit()
	r.bs() // DIMATFIT
	if wide {
		r.bit() // DIMFXLON
	}
	if f.ver >= r2010 {
		r.bit() // DIMTXTDIRECTION
		r.bd()  // DIMALTMZF
		r.text()
		r.bd() // DIMMZF
		r.text()
	}
	v["DIMTXSTY"] = hs.handle().h
	for i := 0; i < 4; i++ {
		hs.handle() // DIMLDRBLK .. DIMBLK2
	}
	if wide {
		for i := 0; i < 3; i++ {
			hs.handle() // DIMLTYPE, DIMLTEX1, DIMLTEX2
		}
	}
	r.bs()
	r.bs() // DIMLWD, DIMLWE
	for _, n := range []string{"BLOCK_CONTROL", "LAYER_CONTROL", "STYLE_CONTROL", "LTYPE_CONTROL", "VIEW_CONTROL", "UCS_CONTROL", "VPORT_CONTROL", "APPID_CONTROL", "DIMSTYLE_CONTROL", "VPENT_CONTROL", "DICT_GROUP", "DICT_MLINESTYLE", "DICT_NAMED"} {
		if r2004 && n == "VPENT_CONTROL" {
			continue
		}
		v[n] = hs.handle().h
	}
	r.bs()
	r.bs()
	r.text()
	r.text()
	for _, n := range []string{"DICT_LAYOUTS", "DICT_PLOTSETTINGS", "DICT_PLOTSTYLES"} {
		v[n] = hs.handle().h
	}
	if r2004 {
		v["DICT_MATERIALS"] = hs.handle().h
		v["DICT_COLORS"] = hs.handle().h
	}
	if wide {
		v["DICT_VISUALSTYLES"] = hs.handle().h
	}
	if f.ver >= r2013 {
		hs.handle() // unknown
	}
	v["FLAGS"] = int(r.bl())
	v["INSUNITS"] = int(r.bs())
	if r.bs() == 3 {
		hs.handle()
	}
	v["FINGERPRINTGUID"] = r.text()
	v["VERSIONGUID"] = r.text()
	if r2004 {
		for i := 0; i < 6; i++ {
			r.rc() // SORTENTS .. HALOGAP
		}
		r.bs() // OBSCUREDCOLOR
		r.bs() // INTERSECTIONCOLOR
		r.rc() // OBSCUREDLTYPE
		r.rc() // INTERSECTIONDISPLAY
		r.text()
	}
	for _, n := range []string{"BR_PAPER", "BR_MODEL", "LT_BYLAYER", "LT_BYBLOCK", "LT_CONTINUOUS"} {
		v[n] = hs.handle().h
	}
	if wide {
		f.viewVars(r, hs)
	}
	for i := 0; i < 4 && (!wide || f.strict); i++ {
		hs.bs() // unknown; from R2007 on after the handles
	}
	if err := cmp.Or(r.err, hs.err); err != nil {
		return nil, formatErr("header variables: %v", err)
	}
	if s := r.str; f.strict && s != nil && s.p != s.end {
		return nil, formatErr("header variables: strings end at bit %d, not %d", s.p, s.end)
	}
	if wide && (r.p > r.end || (f.strict || f.exact) && r.p != r.end) {
		return nil, formatErr("header variables end at bit %d, not %d", r.p, r.end)
	}
	if left := hs.left(); f.strict && (left < 0 || left > 7) {
		return nil, formatErr("header variables: %d bits left over", left)
	}
	return v, nil
}

// viewVars reads the header variables that R2007 added at the end (§9
// pp. 79-80).
func (f *rdFile) viewVars(r, hs *bitReader) {
	r.bit() // CAMERADISPLAY
	r.bl()
	r.bl()
	for i := 0; i < 6; i++ {
		r.bd() // unknown, STEPSPERSEC .. CAMERAHEIGHT
	}
	r.rc() // SOLIDHIST
	r.rc() // SHOWHIST
	for i := 0; i < 6; i++ {
		r.bd() // PSOLWIDTH .. LOFTMAG2
	}
	r.bs() // LOFTPARAM
	r.rc() // LOFTNORMALS
	for i := 0; i < 3; i++ {
		r.bd() // LATITUDE, LONGITUDE, NORTHDIRECTION
	}
	r.bl() // TIMEZONE
	for i := 0; i < 4; i++ {
		r.rc() // LIGHTGLYPHDISPLAY .. DGNFRAME
	}
	r.bit()
	r.cmc(f.ver) // INTERFERECOLOR
	for i := 0; i < 3; i++ {
		hs.handle() // INTERFEREOBJVS, INTERFEREVPVS, DRAGVS
	}
	r.rc() // CSHADOW
	r.bd()
}

func (f *rdFile) hv(name string) uint64 { return f.hdr[name].(uint64) }

// control reads a table control object (§20.4.51 and the other
// controls): the counted entries (soft owner) and extra hard-owned
// entries.
func (f *rdFile) control(h uint64, typ, extra int) (entries, hard []uint64, err error) {
	o, err := f.obj(h, typ)
	if err != nil {
		return nil, nil, err
	}
	if f.strict && o.owner != 0 {
		return nil, nil, formatErr("control %X owner %X", h, o.owner)
	}
	n := int(o.main.bl())
	// A table cannot have more entries than the file has objects.
	if n < 0 || n > o.hs.left()/8 || n > len(f.omap) {
		return nil, nil, formatErr("control %X: %d entries", h, n)
	}
	entries = make([]uint64, 0, n)
	for i := 0; i < n; i++ {
		entries = append(entries, o.ref(2).h)
	}
	for i := 0; i < extra; i++ {
		hard = append(hard, o.ref(3).h)
	}
	return entries, hard, o.done()
}

// noEntry reports whether the entry h that a table's control object lists
// is not in the file. AutoCAD writes a null handle for a deleted entry, and
// opens files whose tables name objects that are missing. What refers to such
// an entry is still ErrFormat.
func (f *rdFile) noEntry(h uint64) bool {
	_, ok := f.omap[h]
	return !ok && !f.strict
}

// tableEntry reads the common table entry fields (§20.4.54 p. 161).
func (o *rdObj) tableEntry(owner uint64) string {
	m := o.main
	name := m.tv()
	m.bit()
	x := int16(0)
	if o.f.ver < r2007 { // later versions do not have it (PROVENANCE.md, "Observed")
		x = m.bs()
	}
	m.bit()
	if o.f.strict {
		if x != 0 {
			m.fail(fmt.Errorf("xrefindex+1 %d", x))
		}
		if o.owner != owner {
			m.fail(fmt.Errorf("entry %q owner %X, want %X", name, o.owner, owner))
		}
	}
	return name
}

// tables holds the table entries entities refer to, by handle.
type tables struct {
	layers      map[uint64]string
	ltypes      map[uint64]string
	styles      map[uint64]string
	styleHeight map[uint64]float64
	looks       map[string]expand.Style // with Expand only: by upper-case name
}

// toDrawing decodes the header values, the tables and the model space
// entities.
func (f *rdFile) toDrawing() (*drawing.Drawing, error) {
	d := &drawing.Drawing{}
	f.claimed = nil
	switch f.hdr["INSUNITS"].(int) {
	case 1:
		d.Units = drawing.Inches
	case 0:
		d.Units = drawing.Points
	}
	mn, mx := f.hdr["EXTMIN"].([3]float64), f.hdr["EXTMAX"].([3]float64)
	d.Min, d.Max = drawing.Point{X: mn[0], Y: mn[1]}, drawing.Point{X: mx[0], Y: mx[1]}
	if !finitePts(d.Min, d.Max) {
		return nil, formatErr("non-finite extents")
	}
	if f.chk != nil {
		if err := f.chk.file(f, d); err != nil {
			return nil, err
		}
	}
	t := &tables{layers: map[uint64]string{}, ltypes: map[uint64]string{}, styles: map[uint64]string{}, styleHeight: map[uint64]float64{}}
	f.tab = t
	seen := map[string]bool{}
	entry := func(kind, name string) (bool, error) {
		k := kind + strings.ToUpper(name)
		if seen[k] {
			return false, nil
		}
		if len(seen) >= f.lim.MaxEntities {
			return false, fmt.Errorf("%w: more than %d table entries", ErrTooLarge, f.lim.MaxEntities)
		}
		seen[k] = true
		return true, nil
	}

	// Layers (§20.4.54 pp. 161-162).
	var layerLT []uint64 // the linetype handles of d.Layers
	lc := f.hv("LAYER_CONTROL")
	ents, _, err := f.control(lc, typeLayerControl, 0)
	if err != nil {
		return nil, err
	}
	for _, h := range ents {
		if _, ok := t.layers[h]; ok || f.noEntry(h) {
			continue // listed twice, or not there
		}
		o, err := f.obj(h, typeLayer)
		if err != nil {
			return nil, err
		}
		name := o.tableEntry(lc)
		flags := int(o.main.bs())
		col := o.main.cmc(f.ver)
		o.ref(5) // xref block
		ps := o.ref(5)
		if f.ver >= r2007 {
			o.ref(5) // material
		}
		lt := o.ref(5)
		if f.ver >= r2013 {
			o.ref(5) // unknown
		}
		if err := o.done(); err != nil {
			return nil, fmt.Errorf("layer %q: %w", name, err)
		}
		if f.chk != nil {
			if err := f.chk.layer(f, name, flags, ps.h, lt.h); err != nil {
				return nil, err
			}
		}
		if col.index == -1 {
			col.index = drawing.NearestACI(col.rgb)
		}
		l := readLayer(name, flags, col.index)
		if col.isTrue {
			l.Color, l.TrueColor = col.rgb, true
		}
		t.layers[h] = name
		if name == "" {
			continue
		}
		if ok, err := entry("L", name); err != nil {
			return nil, err
		} else if ok {
			d.Layers = append(d.Layers, l)
			layerLT = append(layerLT, lt.h)
		}
	}

	// Text styles (§20.4.56 pp. 163-164).
	sc := f.hv("STYLE_CONTROL")
	ents, _, err = f.control(sc, typeStyleControl, 0)
	if err != nil {
		return nil, err
	}
	for _, h := range ents {
		if _, ok := t.styles[h]; ok || f.noEntry(h) {
			continue
		}
		o, err := f.obj(h, typeStyle)
		if err != nil {
			return nil, err
		}
		ts := drawing.TextStyle{Name: o.tableEntry(sc)}
		m := o.main
		// The spec calls the first of the two "vertical" and the second "shape
		// file"; they are the other way round.
		shape := m.bit()
		m.bit() // vertical
		height := m.bd()
		look := expand.Style{Height: max(height, 0), Width: m.bd(), Oblique: deg(m.bd())}
		m.rc() // generation
		m.bd() // last height
		ts.FontFile = m.tv()
		m.text() // big font
		o.ref(5) // xref block
		if err := o.done(); err != nil {
			return nil, fmt.Errorf("style %q: %w", ts.Name, err)
		}
		if err := f.styleEED(o, &ts); err != nil {
			return nil, err
		}
		t.styles[h] = ts.Name
		if !shape {
			t.styleHeight[h] = height
		}
		if u := strings.ToUpper(ts.Name); f.lim.Expand && !shape && u != "" {
			if !finite(look.Height, look.Width, look.Oblique) {
				return nil, formatErr("style %q: non-finite number", ts.Name)
			}
			if _, ok := t.looks[u]; !ok {
				if t.looks == nil {
					t.looks = map[string]expand.Style{}
				}
				look.SHX = expand.SHXFont(ts.FontFile)
				t.looks[u] = look
			}
		}
		if ts.Name == "" || shape || strings.EqualFold(ts.Name, "Standard") {
			continue
		}
		if ok, err := entry("S", ts.Name); err != nil {
			return nil, err
		} else if ok {
			d.TextStyles = append(d.TextStyles, ts)
		}
	}

	// Linetypes (§20.4.58 pp. 165-166): the counted entries, then
	// BYBLOCK and BYLAYER (§20.4.57 p. 165).
	ltc := f.hv("LTYPE_CONTROL")
	ents, hard, err := f.control(ltc, typeLtypeControl, 2)
	if err != nil {
		return nil, err
	}
	if f.strict && (hard[0] != f.hv("LT_BYBLOCK") || hard[1] != f.hv("LT_BYLAYER")) {
		return nil, formatErr("ltype control hard entries %X", hard)
	}
	for _, h := range append(ents, hard...) {
		if _, ok := t.ltypes[h]; ok || f.noEntry(h) {
			continue
		}
		o, err := f.obj(h, typeLtype)
		if err != nil {
			return nil, err
		}
		lt := drawing.Linetype{Name: o.tableEntry(ltc)}
		m := o.main
		lt.Description = m.tv()
		total := m.bd()
		align := m.rc()
		nd := int(m.rc())
		if err := f.take(nd); err != nil {
			return nil, err
		}
		sum, texts := 0.0, false
		for i := 0; i < nd && m.err == nil; i++ {
			v := m.bd()
			lt.Pattern = append(lt.Pattern, v)
			sum += math.Abs(v)
			m.bs() // shape number
			m.rd() // x offset
			m.rd() // y offset
			m.bd() // scale
			m.bd() // rotation
			if m.bs()&ltypeText != 0 {
				texts = true
			}
		}
		switch { // the area of the texts
		case f.ver < r2007:
			m.skip(256)
		case texts:
			m.skip(512)
		}
		o.ref(5) // xref block
		for i := 0; i < nd; i++ {
			o.ref(5) // shape file
		}
		if err := o.done(); err != nil {
			return nil, fmt.Errorf("ltype %q: %w", lt.Name, err)
		}
		if !finite(lt.Pattern...) {
			return nil, formatErr("ltype %q: non-finite dash", lt.Name)
		}
		if f.strict && (align != 'A' || math.Abs(sum-total) > 1e-9*math.Max(1, sum)) {
			return nil, formatErr("ltype %q pattern length %v, dashes sum %v", lt.Name, total, sum)
		}
		t.ltypes[h] = lt.Name
		switch strings.ToUpper(lt.Name) {
		case "", "BYLAYER", "BYBLOCK", "CONTINUOUS":
			continue
		}
		if ok, err := entry("T", lt.Name); err != nil {
			return nil, err
		} else if ok {
			d.Linetypes = append(d.Linetypes, lt)
		}
	}
	for i, h := range layerLT {
		// A handle that names no linetype reads as Continuous: it was
		// ignored before Read looked at it.
		switch lt := t.ltypes[h]; strings.ToUpper(lt) {
		case "BYLAYER", "BYBLOCK", "CONTINUOUS":
		default:
			d.Layers[i].Linetype = lt
		}
	}

	ms, err := f.modelSpace()
	if err != nil {
		return nil, err
	}
	var skipped map[string]int
	if f.lim.Expand {
		if d.Entities, skipped, err = f.expand(ms, t, d.Layers); err != nil {
			return nil, err
		}
		ms = rdBlock{}
	}
	// By type number: a name of the file can be long, and there can be
	// millions of entities.
	left := map[int]int{}
	err = f.walk(ms, func(o *rdObj) error {
		h := o.handle
		if !o.entity || o.mode != 2 {
			return formatErr("model space object %X: type %#x, mode %d", h, o.typ, o.mode)
		}
		if len(d.Entities) >= f.lim.MaxEntities {
			return fmt.Errorf("%w: more than %d entities", ErrTooLarge, f.lim.MaxEntities)
		}
		e, err := f.entity(o, t)
		if f.lim.SkipUnsupported && errors.Is(err, ErrUnsupported) {
			left[o.typ]++
			return nil
		}
		if err != nil {
			return fmt.Errorf("entity %X: %w", h, err)
		}
		if !finiteEntity(e) {
			// cad/dxf's Read refuses these too.
			return formatErr("entity %X: non-finite number", h)
		}
		d.Entities = append(d.Entities, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if f.strict && f.ver < R2004 && (ms.first == 0 && ms.last != 0 || ms.first != 0 && len(d.Entities) == 0) {
		return nil, formatErr("first/last %X/%X", ms.first, ms.last)
	}
	for typ, n := range left {
		if skipped == nil {
			skipped = map[string]int{}
		}
		skipped[f.typeName(typ)] += n
	}
	if d.Layouts, err = f.layouts(); err != nil {
		return nil, err
	}
	if f.lim.Skipped != nil {
		*f.lim.Skipped = skipped
	}
	return d, nil
}

// readLayer returns the layer of a LAYER's name, flags (see layerFlags)
// and colour, without its linetype.
func readLayer(name string, flags, aci int) drawing.Layer {
	l := drawing.Layer{
		Name:   name,
		Off:    flags&layerOff != 0,
		Frozen: flags&layerFrozen != 0,
		Locked: flags&layerLocked != 0,
		NoPlot: flags&layerPlots == 0,
	}
	if aci < 0 {
		aci, l.Off = -aci, true // as the colour of a DXF layer that is off
	}
	l.Color = drawing.ACIColor(aci)
	if validACI(aci) {
		l.ACI = aci
	}
	if strings.EqualFold(name, isheet.ViewportLayer) {
		l.NoPlot = true // it never plots, whatever the file says
	}
	// Any code that is not a standard weight is the default one.
	code := flags >> layerWeightShift & 31
	if ws := drawing.Lineweights(); code < len(ws) {
		l.Lineweight, l.Hairline = ws[code], code == 0
	}
	return l
}

// styleEED reads the TrueType descriptor of a text style from its
// extended data: a 1000 string (code 0, RC length, RS code page, bytes)
// holding the family, then a 1071 long (code 71, four bytes) holding
// the bold and italic flags (§28 p. 261, §20.4.56 p. 163). Other data
// is ignored; the strict test reader requires this form. The items are
// read into one reused buffer, so a STYLE with many items costs no more
// memory than its largest item.
func (f *rdFile) styleEED(o *rdObj, ts *drawing.TextStyle) error {
	r := &bitReader{b: o.main.b, p: o.eedAt}
	var p []byte
	for r.err == nil {
		n := int(r.bs())
		if n == 0 {
			break
		}
		r.handle()
		if n > r.left()/8 {
			r.fail(errShort)
			break
		}
		p = p[:0]
		for i := 0; i < n; i++ {
			p = append(p, r.rc())
		}
		if f.ver >= r2007 {
			// A string of 16-bit characters, without a code page.
			if s := &(bitReader{b: p, p: 8}); len(p) >= 3 && p[0] == 0 {
				if n := int(s.rs()); len(p) >= 3+2*n+5 && p[3+2*n] == 71 {
					ts.Family = expandEscapes(s.utf16(n))
					fl := le32(p[4+2*n:])
					ts.Bold = fl&0x2000000 != 0
					ts.Italic = fl&0x1000000 != 0
				}
			}
		} else if len(p) >= 4 && p[0] == 0 && len(p) >= 4+int(p[1])+5 && p[4+int(p[1])] == 71 {
			ts.Family = expandEscapes(pageText(trimZero(p[4:4+int(p[1])]), f.page))
			fl := le32(p[5+int(p[1]):])
			ts.Bold = fl&0x2000000 != 0
			ts.Italic = fl&0x1000000 != 0
		} else if f.strict {
			return formatErr("style %q EED % x", ts.Name, p)
		}
	}
	if r.err != nil {
		return formatErr("style %q EED: %v", ts.Name, r.err) // readObject read it once
	}
	return nil
}

// modelSpace returns the model space block record.
func (f *rdFile) modelSpace() (br rdBlock, err error) {
	ms := f.hv("BR_MODEL")
	_, hard, err := f.control(f.hv("BLOCK_CONTROL"), typeBlockControl, 2)
	if err != nil {
		return br, err
	}
	if f.strict && (hard[0] != ms || hard[1] != f.hv("BR_PAPER")) {
		return br, formatErr("block control entries %X", hard)
	}
	br, err = f.blockRecord(ms)
	if err != nil {
		return br, fmt.Errorf("model space record: %w", err)
	}
	if f.chk != nil {
		if err := f.chk.modelSpace(f, br.name, br.blk, br.endblk, br.layout); err != nil {
			return br, err
		}
	}
	return br, nil
}

// rdBlock is a block record: its name and handles.
type rdBlock struct {
	name                             string
	blk, first, last, endblk, layout uint64
	owned                            []uint64 // R2004: all its entities, in place of first and last
	base                             [3]float64
	xref                             bool // with Expand only: it is in another file
}

// walk calls fn for the objects of the block b in their order: those that
// follow each other by their next handles (§20.4.2 p. 107), or for R2004
// those the record lists.
func (f *rdFile) walk(b rdBlock, fn func(o *rdObj) error) error {
	if f.ver >= R2004 {
		for _, h := range b.owned {
			if err := f.claim(h); err != nil {
				return err
			}
			o, err := f.obj(h, -1)
			if err != nil {
				return err
			}
			if err := fn(o); err != nil {
				return err
			}
		}
		return nil
	}
	var prev uint64
	var loop loopCheck
	for h := b.first; h != 0; {
		if loop.seen(h) {
			return formatErr("entity list loops")
		}
		o, err := f.obj(h, -1)
		if err != nil {
			return err
		}
		if f.strict && o.prev != prev {
			return formatErr("entity %X: prev %X, want %X", h, o.prev, prev)
		}
		if err := fn(o); err != nil {
			return err
		}
		if h == b.last {
			if f.strict && o.next != 0 {
				return formatErr("last entity has next %X", o.next)
			}
			break
		}
		prev, h = h, o.next
	}
	return nil
}

// owned reads n handles of the objects o holds (R2004). There cannot be
// more than the file has objects.
func (o *rdObj) owned(n int) []uint64 {
	if n < 0 || n > o.hs.left()/8 || n > len(o.f.omap) {
		o.hs.fail(fmt.Errorf("%d owned objects", n))
		return nil
	}
	hs := make([]uint64, 0, n)
	for i := 0; i < n && o.hs.err == nil; i++ {
		hs = append(hs, o.ref(3).h)
	}
	return hs
}

// blockRecord reads the BLOCK HEADER h of model or paper space, or with Expand
// of any block (§20.4.52 pp. 158-160).
func (f *rdFile) blockRecord(h uint64) (b rdBlock, err error) {
	br, err := f.obj(h, typeBlockHeader)
	if err != nil {
		return b, err
	}
	m := br.main
	b.name = br.tableEntry(f.hv("BLOCK_CONTROL"))
	m.bit() // anonymous
	m.bit() // has attributes
	xref := m.bit()
	overlaid := m.bit()
	m.bit() // loaded
	b.xref = (xref || overlaid) && f.lim.Expand
	// An external reference has none of its own (§20.4.52 pp. 158-160).
	owned := 0
	if f.ver >= R2004 && !xref && !overlaid {
		owned = int(m.bl())
	}
	b.base = m.bd3r()
	m.text() // xref path
	inserts := 0
	for m.rc() != 0 && m.err == nil {
		inserts++
	}
	m.text() // description
	m.skip(int(m.bl()))
	if f.ver >= r2007 {
		m.bs()  // insert units
		m.bit() // explodable
		m.rc()  // scaling
	}
	if inserts != 0 && m.err == nil && f.ver < r2007 && !f.lim.Expand {
		return b, unsupported("block record %X with insert count", h)
	}
	br.ref(5) // NULL
	b.blk = br.ref(3).h
	if f.ver >= R2004 {
		b.owned = br.owned(owned)
	} else if !b.xref {
		b.first = br.ref(4).h
		b.last = br.ref(4).h
	}
	b.endblk = br.ref(3).h
	for i := 0; i < inserts && br.hs.err == nil; i++ {
		br.ref(4)
	}
	b.layout = br.ref(5).h
	return b, br.done()
}

// style fills a drawing.Style from the common entity data, as cad/dxf
// reads the DXF groups 8, 6, 62 and 370.
func (f *rdFile) style(o *rdObj, t *tables) (drawing.Style, error) {
	st := drawing.Style{ACI: drawing.ACIByLayer}
	name, ok := t.layers[o.layer]
	if !ok {
		return st, formatErr("layer %X not in the layer table", o.layer)
	}
	if name != "0" {
		st.Layer = name
	}
	if o.book != 0 {
		if c := f.bookColor(o.book); c.isTrue {
			o.color.rgb, o.color.isTrue = c.rgb, true
			if o.color.index == 0 {
				o.color.index = -1
			}
		}
	}
	switch n := o.color.index; {
	case n == -1:
		st.ACI = drawing.NearestACI(o.color.rgb)
	case n == 0:
		st.ACI = drawing.ACIByBlock
	case n > 0 && n <= 256:
		st.ACI = n
		if n < 256 {
			st.Color = drawing.ACIColor(n)
		}
	}
	if o.color.isTrue {
		st.Color, st.TrueColor = o.color.rgb, true
	}
	switch o.ltflags {
	case 1:
		st.Linetype = "ByBlock"
	case 2:
		st.Linetype = "Continuous"
	case 3:
		lt, ok := t.ltypes[o.ltype]
		if !ok {
			return st, formatErr("linetype %X not in the table", o.ltype)
		}
		if !strings.EqualFold(lt, "BYLAYER") {
			st.Linetype = lt
		}
	}
	switch w := drawing.Lineweights(); {
	case o.lweight == lwCodeByLayer, o.lweight == lwCodeNone && !f.strict:
		st.Lineweight = drawing.LineweightByLayer
	case o.lweight == lwCodeByBlock:
		st.Lineweight = drawing.LineweightByBlock
	case o.lweight == 0:
		st.Hairline = true
	case o.lweight < len(w):
		st.Lineweight = w[o.lweight]
	case f.strict && o.lweight != lwCodeDefault:
		return st, formatErr("lineweight code %d", o.lweight)
	}
	return st, nil
}

// bookColor reads the colour object h, which holds a CMC with the names of
// the colour and its book (PROVENANCE.md, "Observed"). It returns no true
// colour if the object is damaged: the entity keeps the index beside it.
func (f *rdFile) bookColor(h uint64) color {
	if c, ok := f.books[h]; ok {
		return c
	}
	var c color
	if o, err := f.obj(h, -1); err == nil && !o.entity && f.classes[o.typ].dxf == "DBCOLOR" {
		if c = o.main.cmc(f.ver); o.done() != nil {
			c = color{}
		}
	}
	if f.books == nil {
		f.books = map[uint64]color{}
	}
	f.books[h] = c
	return c
}

func deg(r float64) float64 { return r * 180 / math.Pi }

// planar checks that an entity lies in the XY plane as Write stores it.
func planar(thickness float64, ext [3]float64) error {
	if thickness != 0 || ext != worldZ {
		return unsupported("thickness or extrusion")
	}
	return nil
}

var worldZ = [3]float64{0, 0, 1} // the default extrusion

// upright returns ext, or worldZ for one that has the same direction: AutoCAD
// writes such as 0,0,1.0000000000000002.
func upright(ext [3]float64) [3]float64 {
	if ext[0] == 0 && ext[1] == 0 && ext[2] > 0 && !math.IsInf(ext[2], 0) {
		return worldZ
	}
	return ext
}

// plane is where an entity lies as stored: its extrusion and its height
// along that.
type plane struct {
	ext    [3]float64
	z      float64
	majorZ float64 // the Z of the major axis of an ELLIPSE
}

// project returns e, whose coordinates are those of the object coordinate
// system of at, as it looks from above in the world, in the form cad/dxf's
// Read gives. SkipUnsupported asks for it. What a projection cannot keep is
// ErrUnsupported, and so is one that overflows.
func project(e drawing.Entity, at plane) (drawing.Entity, error) {
	if at == (plane{ext: worldZ}) {
		return e, nil
	}
	if !finite(at.ext[:]...) || !finite(at.z, at.majorZ) || !finiteEntity(e) {
		return nil, formatErr("non-finite number")
	}
	cs, ok := ocs.New(at.ext)
	if !ok {
		return nil, unsupported("zero extrusion")
	}
	switch v := e.(type) {
	case *drawing.Circle:
		e = cs.Circle(v.Style, v.Center.X, v.Center.Y, at.z, v.Radius, true, 0, 0)
	case *drawing.Arc:
		e = cs.Circle(v.Style, v.Center.X, v.Center.Y, at.z, v.Radius, false, v.StartAngle, v.EndAngle)
	case *drawing.Ellipse: // in world coordinates, but for its parameters
		e = cs.Ellipse(v.Style, v.Center, [3]float64{v.MajorAxis.X, v.MajorAxis.Y, at.majorZ}, v.Ratio, v.StartParam, v.EndParam)
	case *drawing.Text:
		if !cs.Text(v, at.z, at.z) {
			return nil, unsupported("TEXT in a tilted plane")
		}
	case *drawing.Polyline:
		if !cs.Vertices(v.Vertices, at.z) {
			return nil, unsupported("polyline with bulges in a tilted plane")
		}
	case *drawing.Hatch:
		for _, l := range v.Loops {
			if !cs.Vertices(l, at.z) {
				return nil, unsupported("HATCH with bulges in a tilted plane")
			}
		}
	}
	if e == nil {
		return nil, unsupported("circle or ellipse seen edge on")
	}
	if !finiteEntity(e) {
		return nil, unsupported("projection out of range")
	}
	return e, nil
}

// entity decodes one model space entity. With SkipUnsupported it projects an
// entity that does not lie in the XY plane, and drops what cad/dxf's Read
// drops too; otherwise it refuses these.
func (f *rdFile) entity(o *rdObj, t *tables) (drawing.Entity, error) {
	st, err := f.style(o, t)
	if err != nil {
		return nil, err
	}
	m := o.main
	loose := f.lim.SkipUnsupported
	at := plane{ext: worldZ}
	var e drawing.Entity
	switch {
	case o.typ == typeLine:
		// §20.4.21 p. 120. Its points are in the world, whatever the extrusion.
		zIsZero := m.bit()
		if !zIsZero && !loose && m.err == nil {
			return nil, unsupported("LINE with Z")
		}
		x1 := m.rd()
		x2 := m.dd(x1)
		y1 := m.rd()
		y2 := m.dd(y1)
		if !zIsZero {
			m.dd(m.rd())
		}
		if err := planar(m.bt(), upright(m.be())); err != nil && !loose && m.err == nil {
			return nil, err
		}
		e = &drawing.Line{Style: st, P1: drawing.Point{X: x1, Y: y1}, P2: drawing.Point{X: x2, Y: y2}}
	case o.typ == typeCircle, o.typ == typeArc:
		// §20.4.20 pp. 119-120, §20.4.18 p. 118.
		c := m.bd3r()
		r := m.bd()
		thickness := m.bt()
		at.ext, at.z = upright(m.be()), c[2]
		if err := planar(thickness, at.ext); err != nil && !loose && m.err == nil {
			return nil, err
		}
		if c[2] != 0 && !loose && m.err == nil {
			return nil, unsupported("circle with Z")
		}
		if o.typ == typeCircle {
			e = &drawing.Circle{Style: st, Center: drawing.Point{X: c[0], Y: c[1]}, Radius: r}
		} else {
			a1, a2 := m.bd(), m.bd()
			if f.strict && (a1 < 0 || a1 >= 2*math.Pi || a2 < 0 || a2 >= 2*math.Pi) {
				return nil, formatErr("arc angles %v %v", a1, a2)
			}
			e = &drawing.Arc{Style: st, Center: drawing.Point{X: c[0], Y: c[1]}, Radius: r, StartAngle: deg(a1), EndAngle: deg(a2)}
		}
	case o.typ == typeEllipse:
		// §20.4.39 p. 136.
		c, ax, ex := m.bd3r(), m.bd3r(), upright(m.bd3r())
		at.ext, at.majorZ = ex, ax[2]
		if (ex != worldZ || c[2] != 0 || ax[2] != 0) && !loose && m.err == nil {
			return nil, unsupported("ELLIPSE out of the XY plane")
		}
		e = &drawing.Ellipse{Style: st, Center: drawing.Point{X: c[0], Y: c[1]}, MajorAxis: drawing.Point{X: ax[0], Y: ax[1]}, Ratio: m.bd(), StartParam: m.bd(), EndParam: m.bd()}
	case o.typ == typeSpline:
		// §20.4.40 pp. 136-138, scenario 1, or 2 with only fit points.
		sc, param := m.bl(), knotChord
		if f.ver >= r2013 {
			// The scenario is always 1 here. Fit points follow if the spline
			// was made from them and its knots are not custom ones (15).
			if flags, knots := m.bl(), m.bl(); flags&1 != 0 && knots != 15 {
				sc, param = 2, int(knots)
			}
		}
		if sc == 2 && loose && m.err == nil {
			if deg := m.bl(); deg != 3 && m.err == nil {
				return nil, unsupported("SPLINE of degree %d through points", deg)
			}
			m.bd() // fit tolerance
			start, end := m.bd3r(), m.bd3r()
			n := int(m.bl())
			if m.err != nil {
				break
			}
			if n < 0 || n > m.left()/6 {
				return nil, formatErr("spline fit points %d", n)
			}
			// n+2 control points and n+6 knots.
			if err := f.take(2*n + 8); err != nil {
				return nil, err
			}
			pts := make([][3]float64, n)
			for i := range pts {
				pts[i] = m.bd3r()
			}
			if m.err != nil {
				break
			}
			ctrl, knots, ok := fitSpline(pts, start, end, param)
			if !ok {
				return nil, unsupported("SPLINE through fewer than two points")
			}
			e = &drawing.Spline{Style: st, Degree: 3, ControlPoints: ctrl, Knots: knots}
			break
		}
		if sc != 1 && m.err == nil {
			return nil, unsupported("SPLINE scenario %d", sc)
		}
		s := &drawing.Spline{Style: st, Degree: int(m.bl())}
		rational := m.bit()
		s.Closed = m.bit()
		m.bit() // periodic
		m.bd()  // knot tolerance
		m.bd()  // control point tolerance
		nk, nc := int(m.bl()), int(m.bl())
		weights := m.bit()
		if m.err != nil {
			break
		}
		if (rational || weights) && !f.lim.Expand {
			return nil, unsupported("rational SPLINE")
		}
		if nk < 0 || nc < 0 || nk > m.left()/2 || nc > m.left()/6 {
			return nil, formatErr("spline counts %d %d", nk, nc)
		}
		if err := f.take(nk + nc); err != nil {
			return nil, err
		}
		s.Knots = make([]float64, 0, nk)
		for i := 0; i < nk; i++ {
			s.Knots = append(s.Knots, m.bd())
		}
		s.ControlPoints = make([]drawing.Point, 0, nc)
		for i := 0; i < nc; i++ {
			p := m.bd3r()
			if p[2] != 0 && !loose && m.err == nil {
				return nil, unsupported("SPLINE out of the XY plane")
			}
			s.ControlPoints = append(s.ControlPoints, drawing.Point{X: p[0], Y: p[1]})
			if weights {
				m.bd()
			}
		}
		e = s
	case o.typ == typeText:
		te, err := f.text(o, st, t, &at)
		if err != nil {
			return nil, err
		}
		e = te
	case o.typ == typePolyline2D:
		p, err := f.polyline(o, st, &at)
		if err != nil {
			return nil, err
		}
		e = p
	case o.typ == typeLwpolyline, o.typ >= 500 && f.classes[o.typ].dxf == "LWPOLYLINE":
		p, err := f.lwpolyline(o, st, &at)
		if err != nil {
			return nil, err
		}
		e = p
	case o.typ == typeHatch, o.typ >= 500 && f.classes[o.typ].dxf == "HATCH": // the class form is what Write made before 2026-12-23
		h, err := f.hatch(o, st, &at)
		if err != nil {
			return nil, err
		}
		e = h
	default:
		// The name is the file's, and can be long.
		return nil, unsupported("entity type %#x %.64s", o.typ, f.classes[o.typ].dxf)
	}
	if err := o.done(); err != nil {
		return nil, err
	}
	return project(e, at)
}

// text decodes a TEXT (§20.4.3 pp. 108-109, R2000+ form) and sets where it
// lies.
func (f *rdFile) text(o *rdObj, st drawing.Style, t *tables, at *plane) (*drawing.Text, error) {
	m := o.main
	te := &drawing.Text{Style: st}
	fl := m.rc()
	elev := 0.0
	if fl&1 == 0 {
		elev = m.rd()
	}
	te.Insert = drawing.Point{X: m.rd(), Y: m.rd()}
	if fl&2 == 0 {
		te.Align.X = m.dd(te.Insert.X)
		te.Align.Y = m.dd(te.Insert.Y)
	}
	at.ext, at.z = upright(m.be()), elev
	loose := f.lim.SkipUnsupported
	if err := planar(m.bt(), at.ext); err != nil && !loose && m.err == nil {
		return nil, err
	}
	if elev != 0 && !loose && m.err == nil {
		return nil, unsupported("TEXT with elevation")
	}
	if fl&4 == 0 {
		te.Oblique = deg(m.rd())
	}
	if fl&8 == 0 {
		te.Rotation = deg(m.rd())
	}
	te.Height = m.rd()
	te.WidthScale = 1
	if fl&0x10 == 0 {
		te.WidthScale = m.rd()
	}
	te.Value = controlCodes(m.tv())
	gen := 0
	if fl&0x20 == 0 {
		gen = int(m.bs())
	}
	if fl&0x40 == 0 {
		te.HAlign = drawing.HAlign(m.bs())
	}
	if fl&0x80 == 0 {
		te.VAlign = drawing.VAlign(m.bs())
	}
	if m.err != nil {
		return te, nil // done reports it
	}
	if gen != 0 && !loose { // backwards or upside down: cad/dxf reads it as plain
		return nil, unsupported("mirrored TEXT")
	}
	sh := o.ref(5).h
	name, ok := t.styles[sh]
	if !ok && o.hs.err == nil {
		return nil, formatErr("text style %X not in the table", sh)
	}
	if !strings.EqualFold(name, "Standard") {
		te.TextStyle = name
	}
	if te.Height == 0 && t.styleHeight[sh] > 0 {
		te.Height = t.styleHeight[sh]
	}
	return te, nil
}

// polyline decodes a 2D POLYLINE (§20.4.16 pp. 116-117) with its VERTEX
// (2D) entities (§20.4.11 p. 114) and SEQEND (§20.4.8 p. 112), and sets where
// it lies.
func (f *rdFile) polyline(o *rdObj, st drawing.Style, at *plane) (*drawing.Polyline, error) {
	m := o.main
	p := &drawing.Polyline{Style: st}
	fl := m.bs()
	curve := m.bs()
	w1, w2 := m.bd(), m.bd()
	thickness := m.bt()
	elev := m.bd()
	at.ext, at.z = upright(m.be()), elev
	if m.err != nil {
		return p, nil // done reports it
	}
	loose := f.lim.SkipUnsupported
	if (planar(thickness, at.ext) != nil || elev != 0) && !loose {
		return nil, unsupported("POLYLINE out of the XY plane")
	}
	if fl&^(1|128) != 0 || curve != 0 {
		return nil, unsupported("curve-fit or 3D POLYLINE (flags %#x, curve %d)", fl, curve)
	}
	if w1 != w2 && !loose {
		return nil, unsupported("POLYLINE with start width %v and end width %v", w1, w2)
	}
	p.Closed = fl&1 != 0
	p.LineWidth = w1
	r2004 := f.ver >= R2004
	var firstV, lastV uint64
	var owned []uint64
	if r2004 {
		n := int(m.bl())
		if m.err != nil {
			return p, nil
		}
		owned = o.owned(n)
	} else {
		firstV, lastV = o.ref(4).h, o.ref(4).h
	}
	seq := o.ref(3).h
	if o.hs.err != nil {
		return p, nil
	}
	if r2004 {
		if len(owned) == 0 {
			return nil, unsupported("POLYLINE without vertices")
		}
		firstV, lastV = owned[0], owned[len(owned)-1]
	}
	var prev uint64
	var loop loopCheck
	var widths widthRange
	for i, h := 0, firstV; ; i++ {
		if !r2004 && loop.seen(h) {
			return nil, formatErr("vertex list loops")
		}
		if r2004 {
			if err := f.claim(h); err != nil {
				return nil, err
			}
		}
		if err := f.take(1); err != nil {
			return nil, err
		}
		v, err := f.obj(h, typeVertex2D)
		if err != nil {
			return nil, err
		}
		if v.mode != 0 || v.owner != o.handle || f.strict && (!r2004 && v.prev != prev || v.layer != o.layer || v.color != o.color) {
			return nil, formatErr("vertex %X links", h)
		}
		vm := v.main
		vfl := vm.rc()
		pt := vm.bd3r()
		sw := vm.bd()
		ew := sw
		if sw < 0 {
			sw = -sw // start = end = |w| (p. 114)
			ew = sw
		} else {
			ew = vm.bd()
		}
		bulge := vm.bd()
		if f.ver >= r2010 {
			vm.bl() // vertex identifier
		}
		vm.bd() // tangent direction
		if err := v.done(); err != nil {
			return nil, err
		}
		if vfl != 0 || pt[2] != 0 && !loose { // the height is that of the POLYLINE (p. 114)
			return nil, unsupported("VERTEX flags %#x or Z", vfl)
		}
		widths.add(sw)
		widths.add(ew)
		if (sw != w1 || ew != w1) && !loose {
			return nil, unsupported("VERTEX widths %v %v in a polyline of width %v", sw, ew, w1)
		}
		p.Vertices = append(p.Vertices, drawing.Vertex{P: drawing.Point{X: pt[0], Y: pt[1]}, Bulge: bulge})
		if r2004 {
			if i+1 == len(owned) {
				break
			}
			h = owned[i+1]
			continue
		}
		if h == lastV {
			if f.strict && v.next != 0 {
				return nil, formatErr("last vertex next %X", v.next)
			}
			break
		}
		prev, h = h, v.next
	}
	so, err := f.obj(seq, typeSeqend)
	if err != nil {
		return nil, err
	}
	if so.mode != 0 || so.owner != o.handle {
		return nil, formatErr("seqend owner")
	}
	if err := so.done(); err != nil {
		return nil, err
	}
	if loose {
		p.LineWidth = widths.constant()
	}
	return p, nil
}

// widthRange is the range of the widths at the vertices of a polyline.
type widthRange struct {
	min, max float64
	any      bool
}

func (r *widthRange) add(w float64) {
	if !r.any {
		r.min, r.max, r.any = w, w, true
	}
	r.min, r.max = math.Min(r.min, w), math.Max(r.max, w)
}

// constant returns the one width of a polyline, or 0 if it changes along it or
// is negative, as cad/dxf's Read has it. It is NaN if a width is no finite number.
func (r *widthRange) constant() float64 {
	if !finite(r.min, r.max) {
		return math.NaN()
	}
	if r.min < r.max {
		return 0
	}
	return math.Max(r.max, 0)
}

// Flags of an LWPOLYLINE (§20.4.85 pp. 204-205): the fields it has, and two
// that the spec does not list and AutoCAD writes (PROVENANCE.md, "Observed").
const (
	lwNormal    = 1
	lwThickness = 2
	lwWidth     = 4 // one for all
	lwElevation = 8
	lwBulges    = 16
	lwWidths    = 32  // two for each vertex
	lwPlinegen  = 256 // the linetype runs on through the vertices
	lwClosed    = 512
	lwIDs       = 1024 // R2010 and later
)

// ltypeText is the flag of a dash of an LTYPE that has a text (§20.4.58
// p. 166).
const ltypeText = 2

// lwpolyline decodes an LWPOLYLINE (§20.4.85 pp. 204-205, R2000+ form),
// which Write makes for R2004, and sets where it lies.
func (f *rdFile) lwpolyline(o *rdObj, st drawing.Style, at *plane) (*drawing.Polyline, error) {
	m := o.main
	p := &drawing.Polyline{Style: st}
	fl := int(m.bs())
	width, thickness, loose := 0.0, 0.0, f.lim.SkipUnsupported
	if fl&lwWidth != 0 {
		width = m.bd()
	}
	if fl&lwElevation != 0 {
		at.z = m.bd()
	}
	if fl&lwThickness != 0 {
		thickness = m.bd()
	}
	if fl&lwNormal != 0 {
		at.ext = upright(m.bd3r())
	}
	n, bulges, ids, widths := int(m.bl()), 0, 0, 0
	if fl&lwBulges != 0 {
		bulges = int(m.bl())
	}
	if fl&lwIDs != 0 && f.ver >= r2010 {
		ids = int(m.bl())
	}
	if fl&lwWidths != 0 {
		widths = int(m.bl())
	}
	switch {
	case m.err != nil:
		return p, nil // done reports it
	case fl&lwIDs != 0 && f.ver < r2010:
		return nil, unsupported("LWPOLYLINE with vertex identifiers")
	case (planar(thickness, at.ext) != nil || at.z != 0) && !loose:
		return nil, unsupported("LWPOLYLINE out of the XY plane")
	case n == 0 && !f.lim.Expand:
		return nil, unsupported("LWPOLYLINE without vertices")
	// The first point takes 128 bits, each other one 4 or more.
	case n < 0 || n > 0 && n-1 > (o.end-m.p-128)/4:
		return nil, formatErr("LWPOLYLINE of %d vertices", n)
	case bulges != 0 && bulges != n || widths != 0 && widths != n || ids != 0 && ids != n:
		return nil, formatErr("LWPOLYLINE of %d vertices, %d bulges, %d identifiers and %d widths", n, bulges, ids, widths)
	}
	if err := f.take(n); err != nil {
		return nil, err
	}
	p.Closed = fl&lwClosed != 0
	p.Vertices = make([]drawing.Vertex, n)
	var pt drawing.Point
	for i := range p.Vertices {
		if i == 0 {
			pt = drawing.Point{X: m.rd(), Y: m.rd()}
		} else {
			pt = drawing.Point{X: m.dd(pt.X), Y: m.dd(pt.Y)}
		}
		p.Vertices[i].P = pt
	}
	for i := 0; i < bulges; i++ {
		p.Vertices[i].Bulge = m.bd()
	}
	for i := 0; i < ids; i++ {
		m.bl()
	}
	var all widthRange
	for i := 0; i < widths && m.err == nil; i++ {
		w1, w2 := m.bd(), m.bd()
		if i == 0 && fl&lwWidth == 0 {
			width = w1
		}
		all.add(w1)
		all.add(w2)
		if (w1 != width || w2 != width) && !loose && m.err == nil {
			return nil, unsupported("LWPOLYLINE with widths %v and %v", w1, w2)
		}
	}
	if loose { // the widths at the vertices count instead of the one for all
		if widths == 0 {
			all.add(width)
		}
		width = all.constant()
	}
	p.LineWidth = width
	if m.err == nil && m.p != o.end {
		// A flag that the spec does not list may add a field.
		return nil, formatErr("LWPOLYLINE with flags %#x: data ends at bit %d, not %d", fl, m.p, o.end)
	}
	return p, nil
}

// hatch decodes a solid HATCH with polyline boundary paths (§20.4.75
// pp. 188-191) and sets where it lies. With SkipUnsupported it takes those with
// a pattern or gradient too, whose fill it drops as cad/dxf's Read does.
func (f *rdFile) hatch(o *rdObj, st drawing.Style, at *plane) (*drawing.Hatch, error) {
	m := o.main
	h := &drawing.Hatch{Style: st}
	loose := f.lim.SkipUnsupported
	if f.ver >= R2004 { // §20.4.75 p. 188
		gradient := m.bl()
		m.bl() // reserved
		m.bd() // angle
		m.bd() // shift
		m.bl() // single colour
		m.bd() // tint
		n := m.bl()
		if (gradient != 0 || n != 0) && !loose && m.err == nil {
			return nil, unsupported("HATCH with a gradient")
		}
		if n < 0 {
			return nil, formatErr("%d gradient colours", n)
		}
		for ; n > 0 && m.err == nil; n-- {
			m.bd() // where it is
			m.bs()
			m.bl() // RGB
			names := m.rc()
			if names&1 != 0 { // that of the colour
				m.skipText()
			}
			if names&2 != 0 { // and of its book
				m.skipText()
			}
		}
		m.skipText() // name
	}
	at.z = m.bd()
	at.ext = upright(m.bd3r())
	name := m.text()
	solid := m.bit()
	assoc := m.bit()
	np := int(m.bl())
	if m.err != nil {
		return h, nil
	}
	if at.ext != worldZ && !loose {
		return nil, unsupported("HATCH out of the XY plane")
	}
	if !solid && f.lim.Expand {
		return nil, unsupported("pattern-filled HATCH")
	}
	if (!solid || assoc) && !loose {
		return nil, unsupported("pattern-filled or associative HATCH")
	}
	if f.strict && name != "SOLID" {
		return nil, formatErr("hatch name %q", name)
	}
	// A path takes at least 16 bits: flags, two bits, the segment count
	// and the boundary object count.
	if np < 0 || np > m.left()/16 || f.strict && np < 1 {
		return nil, formatErr("hatch paths %d", np)
	}
	pixel, bounds := false, 0
	for i := 0; i < np && m.err == nil; i++ {
		fl := m.bl()
		if fl&2 == 0 && m.err == nil { // what follows has another form
			if !f.lim.Expand {
				return nil, unsupported("HATCH path with edges")
			}
			loop, err := f.hatchEdges(m)
			if err != nil {
				return nil, err
			}
			nb, err := f.hatchSources(o, bounds)
			if err != nil {
				return nil, err
			}
			bounds += nb
			pixel = pixel || fl&4 != 0
			h.Loops = append(h.Loops, loop)
			continue
		}
		bulges := m.bit()
		closed := m.bit()
		ns := int(m.bl())
		if m.err != nil {
			break
		}
		if f.strict && !closed {
			return nil, formatErr("open hatch path")
		}
		// Each vertex is two RDs, 128 bits.
		if ns < 0 || ns > m.left()/128 {
			return nil, formatErr("hatch path segments %d", ns)
		}
		if ns < 2 && !f.lim.Expand {
			// Write never stores one; refusing it also keeps the
			// path count from costing memory the data does not.
			return nil, unsupported("HATCH path with %d vertices", ns)
		}
		// The path counts as one more, so the count of paths is
		// limited too.
		if err := f.take(ns + 1); err != nil {
			return nil, err
		}
		loop := make([]drawing.Vertex, 0, ns)
		for k := 0; k < ns; k++ {
			v := drawing.Vertex{P: drawing.Point{X: m.rd(), Y: m.rd()}}
			if bulges {
				v.Bulge = m.bd()
			}
			loop = append(loop, v)
		}
		nb, err := f.hatchSources(o, bounds)
		if err != nil {
			return nil, err
		}
		bounds += nb
		pixel = pixel || fl&4 != 0
		h.Loops = append(h.Loops, loop)
	}
	style, pattern := m.bs(), m.bs()
	if !solid {
		m.skipPattern()
	}
	if pixel && loose {
		m.bd() // pixel size
	}
	seeds := int(m.bl())
	if f.strict && m.err == nil && (style != 0 || pattern != 1 || seeds != 0) {
		return nil, formatErr("hatch style/pattern/seeds")
	}
	if seeds != 0 && !loose && m.err == nil {
		return nil, unsupported("HATCH with seed points")
	}
	if seeds < 0 || seeds > m.left()/128 { // two RDs each
		return nil, formatErr("hatch with %d seed points", seeds)
	}
	m.skip(seeds * 16)
	for ; bounds > 0; bounds-- {
		o.ref(4)
	}
	return h, nil
}

// hatchSources reads the count of the objects that a path of a HATCH comes
// from; before is how many the paths before it have.
func (f *rdFile) hatchSources(o *rdObj, before int) (int, error) {
	n := int(o.main.bl())
	if n != 0 && !f.lim.SkipUnsupported && o.main.err == nil {
		return 0, unsupported("HATCH with boundary objects")
	}
	// Each is a handle, 8 bits or more.
	if n < 0 || n > o.hs.left()/8-before {
		return 0, formatErr("hatch path with %d boundary objects", n)
	}
	return n, nil
}

// skipPattern skips the pattern of a HATCH that is not solid (§20.4.75
// p. 190).
func (r *bitReader) skipPattern() {
	r.bd()  // angle
	r.bd()  // scale
	r.bit() // double
	for n := r.bs(); n > 0 && r.err == nil; n-- {
		for i := 0; i < 5; i++ {
			r.bd() // angle, a point and the offset to the next line
		}
		for k := r.bs(); k > 0 && r.err == nil; k-- {
			r.bd()
		}
	}
}

// cp1252 decodes the bytes outside ASCII; Write never stores any.
var cp1252 = textenc.Lookup("windows-1252")

// codePages has the numbers of the code pages in a file header (§3.2.5 p. 20)
// that are known from drawings, see PROVENANCE.md.
var codePages = map[int]*textenc.Encoding{
	28: textenc.Lookup("windows-1250"),
	29: textenc.Lookup("windows-1251"),
	30: cp1252,
}

// decodeString decodes a string as Write stores it: bytes outside ASCII as
// Windows-1252, then \U+XXXX escapes (four hex digits, with surrogate
// pairs joined), as cad/dxf reads R2000 strings.
func decodeString(v string) string { return expandEscapes(pageText(v, nil)) }

// pageText decodes the bytes of a stored string by the code page, nil for
// Windows-1252.
func pageText(v string, page *textenc.Encoding) string {
	for i := 0; i < len(v); i++ {
		if v[i] >= utf8.RuneSelf {
			if page = cmp.Or(page, cp1252); page != nil {
				return page.DecodeString([]byte(v))
			}
			return strings.ToValidUTF8(v, "\uFFFD")
		}
	}
	return v
}

// expandEscapes replaces the \U+XXXX escapes in v.
func expandEscapes(v string) string {
	if !strings.Contains(v, `\U+`) {
		return v
	}
	var b strings.Builder
	for i := 0; i < len(v); {
		if strings.HasPrefix(v[i:], `\U+`) && i+7 <= len(v) {
			if n, err := strconv.ParseUint(v[i+3:i+7], 16, 32); err == nil {
				i += 7
				if n >= 0xD800 && n < 0xDC00 && strings.HasPrefix(v[i:], `\U+`) && i+7 <= len(v) {
					if lo, err := strconv.ParseUint(v[i+3:i+7], 16, 32); err == nil && lo >= 0xDC00 && lo < 0xE000 {
						n = 0x10000 + (n-0xD800)<<10 + (lo - 0xDC00)
						i += 7
					}
				}
				b.WriteRune(rune(n))
				continue
			}
		}
		b.WriteByte(v[i])
		i++
	}
	return b.String()
}

// controlCodes expands the TEXT %% codes, as cad/dxf's Read does.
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

// loopCheck finds a loop in a list of handles without allocating, by
// Brent's cycle detection (R. P. Brent, "An improved Monte Carlo
// factorization algorithm", BIT 20, 1980): it keeps one handle and
// replaces it after 1, 2, 4, ... more steps. A list that loops is
// found within about three times the count of its distinct handles,
// so a list linked back to itself costs little more than the objects
// in it, whatever the size of the object map.
type loopCheck struct {
	mark       uint64
	power, lam int
}

// seen takes the next handle of the list and reports whether the list
// has looped.
func (c *loopCheck) seen(h uint64) bool {
	if c.power == 0 {
		c.mark, c.power = h, 1
		return false
	}
	if h == c.mark {
		return true
	}
	if c.lam++; c.lam == c.power {
		c.mark, c.power, c.lam = h, 2*c.power, 0
	}
	return false
}
