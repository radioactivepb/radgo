package dwg

import "git.radon.win/radon/radgo/radlib/cad/drawing"

// Handle reference codes (ODA spec §2.13 p. 14).
const (
	softOwner   = 2
	hardOwner   = 3
	softPointer = 4
	hardPointer = 5
)

// Object type codes with fixed values (ODA spec §20.3 pp. 104-105).
const (
	typeText         = 0x01
	typeProxyEntity  = 0x1F2
	typeBlock        = 0x04
	typeEndblk       = 0x05
	typeSeqend       = 0x06
	typeVertex2D     = 0x0A
	typePolyline2D   = 0x0F
	typeArc          = 0x11
	typeCircle       = 0x12
	typeLine         = 0x13
	typeViewport     = 0x22
	typeEllipse      = 0x23
	typeSpline       = 0x24
	typeDictionary   = 0x2A
	typeBlockControl = 0x30
	typeBlockHeader  = 0x31
	typeLayerControl = 0x32
	typeLayer        = 0x33
	typeStyleControl = 0x34
	typeStyle        = 0x35
	typeLtypeControl = 0x38
	typeLtype        = 0x39
	typeViewControl  = 0x3C
	typeUCSControl   = 0x3E
	typeVportControl = 0x40
	typeVport        = 0x41
	typeAppidControl = 0x42
	typeAppid        = 0x43
	typeDimstyleCtl  = 0x44
	typeDimstyle     = 0x45
	typeVpEntCtl     = 0x46
	typeVpEntHdr     = 0x47
	typeMlinestyle   = 0x49
	typeLwpolyline   = 0x4D
	typeHatch        = 0x4E
	typePlaceholder  = 0x50
	typeLayout       = 0x52
)

// object assembles one object in the R2000 and R2004 layout (ODA spec §20.1
// pp. 100-101 for objects, §20.2 pp. 101-103 and §20.4.1-2 pp. 106-108
// for entities): a main bit stream holding the type, the size in bits
// of that stream, the handle, extended data and the object's fields,
// then a separate handle stream.
type object struct {
	handle uint64
	main   bitWriter
	hs     bitWriter // handle stream
	rlPos  int       // bit position of the RL "size in bits" field
}

// start begins an object of the given type: BS type, RL size in bits
// (patched by finish), H handle (code 0), then the extended data,
// which this package writes only for text styles (eed may be nil).
func (b *builder) newObject(typ int, handle uint64, eed []eedApp) *object {
	o := &object{handle: handle, main: bitWriter{ver: b.ver}}
	if b.ver >= r2010 {
		o.main.ot(typ)
	} else {
		o.main.bs(int16(typ))
		o.rlPos = o.main.pos()
		o.main.rl(0)
	}
	o.main.handle(0, handle)
	writeEED(&o.main, eed)
	return o
}

// newPlainObject starts a non-entity object (§20.1): after the common
// header comes BL numreactors, 0 here. Objects in a dictionary start with
// newDictObject instead.
func (b *builder) newPlainObject(typ int, handle uint64, eed []eedApp) *object {
	o := b.newObject(typ, handle, eed)
	o.main.bl(0) // numreactors
	o.noXdict()
	o.noData()
	return o
}

// newDictObject starts a non-entity object that is an entry of the
// dictionary dict, or the root dictionary when dict is 0. The dictionary
// is a reactor of its entries: AUDIT in AutoCAD 2004 reports "Dictionary
// Reactor Missing" otherwise (PROVENANCE.md, "Observed").
// Write the handles with dictHandles.
func (b *builder) newDictObject(typ int, handle, dict uint64) *object {
	o := b.newObject(typ, handle, nil)
	if dict != 0 {
		o.main.bl(1) // numreactors
	} else {
		o.main.bl(0)
	}
	o.noXdict()
	o.noData()
	return o
}

// noXdict writes, for R2004 and later, the flag that the object has no
// extension dictionary handle (§20.1 p. 101, §20.4.1 p. 106).
func (o *object) noXdict() {
	if o.main.ver >= R2004 {
		o.main.bit(true)
	}
}

// nullXdict writes the null extension dictionary handle (hard owner) that
// R2000 objects have.
func (o *object) nullXdict() {
	if o.main.ver < R2004 {
		o.hs.handle(hardOwner, 0)
	}
}

// dictHandles writes the common handles of an object started with
// newDictObject: the parent, the reactor, and a null xdictionary.
func (o *object) dictHandles(dict uint64) {
	o.hs.handle(softPointer, dict)
	if dict != 0 {
		o.hs.handle(softPointer, dict)
	}
	o.nullXdict()
}

// ownerAndXdict writes the common handles of a non-entity object: the
// parent (soft pointer), no reactors, and a null xdictionary (hard
// owner).
func (o *object) ownerAndXdict(owner uint64) {
	o.hs.handle(softPointer, owner)
	o.nullXdict()
}

// finish patches the RL size, appends the handle stream, pads to a byte
// boundary and returns MS size, data and CRC (§20.1 p. 101: "The CRC
// includes the size bytes").
func (o *object) finish() []byte {
	o.main.endData()
	endbit := o.main.pos()
	// The RL counts bits from the start of the object data (after the
	// MS size) to the start of the handle stream; checked against the
	// R14 examples of §20.4, whose RL is at a different position but
	// has the same meaning.
	if o.main.ver < r2010 {
		o.main.patch32(o.rlPos, uint32(endbit))
	}
	for i := 0; i < o.hs.pos(); i++ {
		o.main.bit(o.hs.buf[i>>3]>>(7-uint(i&7))&1 == 1)
	}
	data := o.main.bytes()
	out := appendMS(make([]byte, 0, len(data)+8), uint32(len(data)))
	if o.main.ver >= r2010 {
		out = appendUMC(out, uint64(len(data)*8-endbit)) // not counted in the size
	}
	out = append(out, data...)
	crc := crc8(crcSeedSection, out)
	return append(out, byte(crc), byte(crc>>8))
}

// patch32 overwrites the 32 bits at bit position pos with v as a raw
// little-endian long.
func (w *bitWriter) patch32(pos int, v uint32) {
	for k := 0; k < 32; k++ {
		bitIdx := pos + k
		byteNo, bitNo := k/8, 7-k%8
		set := (v>>(8*uint(byteNo)))>>uint(bitNo)&1 == 1
		mask := byte(0x80) >> uint(bitIdx&7)
		if set {
			w.buf[bitIdx>>3] |= mask
		} else {
			w.buf[bitIdx>>3] &^= mask
		}
	}
}

// Entity modes (§20.2 p. 103, the FE bits).
const (
	entOwned  = 0 // owner handle present
	entPspace = 1 // paper space, no owner handle
	entMspace = 2 // model space, no owner handle
)

// entityCommon holds what §20.4.1 calls Common Entity Data.
type entityCommon struct {
	mode      int
	owner     uint64         // when mode is entOwned
	prev      uint64         // previous entity in the owner's list, or 0
	next      uint64         // next entity, or 0
	color     int16          // ACI, 0 = BYBLOCK, 256 = BYLAYER
	rgb       *drawing.Color // the true colour, or nil; R2000 has none
	layer     uint64
	ltype     uint64 // 0 = BYLAYER
	ltypeCode int    // linetype flags: 0 bylayer, 1 byblock, 2 continuous, 3 handle
	lweight   byte   // entity lineweight code (see lineweight.go)
}

// newEntity starts an entity (§20.4.1): the common header, no graphic,
// then entmode, numreactors, nolinks (R2000 only), colour, linetype scale, linetype
// and plot style flags, invisibility and lineweight; and the common
// handles (§20.4.2) in the handle stream.
func (b *builder) newEntity(typ int, handle uint64, c *entityCommon) *object {
	o := b.newObject(typ, handle, nil)
	m := &o.main
	r2004 := m.ver >= R2004
	m.bit(false) // no graphic image
	m.bb(c.mode)
	m.bl(0) // numreactors
	o.noXdict()
	o.noData()
	if r2004 {
		// The spec has the bit nolinks here (§20.4.1 p. 107), "always 1";
		// AutoCAD writes none (PROVENANCE.md, "Observed").
		m.enc(c.color, c.rgb)
	} else {
		// Nolinks 0: previous and next handles are always written, as
		// handle references, so they need not be handle-1 and handle+1.
		m.bit(false)
		m.cmc(c.color)
	}
	m.bd(1) // linetype scale
	m.bb(c.ltypeCode)
	m.bb(0) // plot style BYLAYER
	if m.ver >= r2007 {
		m.bb(0) // material BYLAYER
		m.rc(0) // casts and receives shadows
	}
	if m.ver >= r2010 {
		m.bits(0, 3) // no full, face or edge visual style
	}
	m.bs(0) // visible
	m.rc(c.lweight)

	h := &o.hs
	if c.mode == entOwned {
		h.handle(softPointer, c.owner)
	}
	o.nullXdict()
	if !r2004 {
		h.handle(softPointer, c.prev)
		h.handle(softPointer, c.next)
	}
	h.handle(hardPointer, c.layer)
	if c.ltypeCode == 3 {
		h.handle(hardPointer, c.ltype)
	}
	return o
}

// eedApp is one application's extended data (ODA spec §28 p. 261).
type eedApp struct {
	app   uint64
	items []byte // encoded data items
}

// writeEED writes the extended data list: for each application a BS
// length of its items, the application handle (code 5) and the items;
// a zero length ends the list.
func writeEED(w *bitWriter, apps []eedApp) {
	for _, a := range apps {
		w.bs(int16(len(a.items)))
		w.handle(hardPointer, a.app)
		w.rawBytes(a.items)
	}
	w.bs(0)
}

// eedString appends a 1000-group string item: code 0, a length byte, a
// code page short and the bytes (§28 p. 261, R13-R2004 form). The code
// page is big-endian here, unlike every other short in the file:
// AutoCAD 2004 writes 00 1E for page 30 (PROVENANCE.md, "Observed"). The
// length is one byte, so s (already escaped, see escape) is cut to at
// most 255 bytes, never inside a \U+XXXX escape or a surrogate pair.
func eedString(dst []byte, s []byte, codepage uint16) []byte {
	s = s[:eedCut(s, 255)]
	dst = append(dst, 0, byte(len(s)), byte(codepage>>8), byte(codepage))
	return append(dst, s...)
}

// eedCut returns the length of the longest prefix of s, at most max
// bytes, that does not end inside an escape. escape writes only ASCII
// bytes and \U+XXXX escapes with four hex digits, two of them (a high
// then a low surrogate) for a character beyond U+FFFF; a pair is kept
// whole. A literal \U+XXXX in the text reads the same either way, so
// treating it as an escape does no harm.
func eedCut(s []byte, max int) int {
	n := 0
	for n < len(s) {
		t := 1
		if u, ok := escapeAt(s[n:]); ok {
			t = 7
			if u >= 0xD800 && u < 0xDC00 {
				if lo, ok := escapeAt(s[n+7:]); ok && lo >= 0xDC00 && lo < 0xE000 {
					t = 14
				}
			}
		}
		if n+t > max {
			break
		}
		n += t
	}
	return n
}

// escapeAt returns the code unit of the \U+XXXX escape that starts s.
func escapeAt(s []byte) (uint16, bool) {
	if len(s) < 7 || s[0] != '\\' || s[1] != 'U' || s[2] != '+' {
		return 0, false
	}
	var u uint16
	for _, c := range s[3:7] {
		switch {
		case '0' <= c && c <= '9':
			u = u<<4 | uint16(c-'0')
		case 'A' <= c && c <= 'F':
			u = u<<4 | uint16(c-'A'+10)
		case 'a' <= c && c <= 'f':
			u = u<<4 | uint16(c-'a'+10)
		default:
			return 0, false
		}
	}
	return u, true
}

// eedLong appends a 1071-group long item: code 71 and 4 bytes,
// little-endian (§28 p. 261; byte order per §2 p. 6).
func eedLong(dst []byte, v int32) []byte {
	return append(dst, 71, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}
