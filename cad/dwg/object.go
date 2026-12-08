package dwg

// Object type numbers (fixed in R2000).
const (
	tText            = 1
	tBlock           = 4
	tEndblk          = 5
	tArc             = 17
	tCircle          = 18
	tLine            = 19
	tEllipse         = 35
	tSpline          = 36
	tDictionary      = 42
	tBlockControl    = 48
	tBlockHeader     = 49
	tLayerControl    = 50
	tLayer           = 51
	tStyleControl    = 52
	tStyle           = 53
	tLtypeControl    = 56
	tLtype           = 57
	tViewControl     = 60
	tUcsControl      = 62
	tVportControl    = 64
	tVport           = 65
	tAppidControl    = 66
	tAppid           = 67
	tDimstyleControl = 68
	tDimstyle        = 69
	tVxControl       = 70
	tMlinestyle      = 73
	tLwpolyline      = 77
	tHatch           = 78

	// class-based types (order of the CLASSES section)
	tDictionaryWDflt = 500
	tPlaceholder     = 501
	tLayout          = 502
)

// Handle reference codes.
const (
	hSoftOwner   = 2
	hHardOwner   = 3
	hSoftPointer = 4
	hHardPointer = 5
)

// objBuilder assembles one object: a data stream and a separate handle
// stream, joined on finish.
type objBuilder struct {
	handle  uint64
	d, h    bitWriter
	sizePos uint64
}

func newObj(typ int, handle uint64) *objBuilder {
	o := &objBuilder{handle: handle}
	o.d.BS(typ)
	o.sizePos = o.d.bits()
	o.d.RL(0) // bitsize, patched in finish
	o.d.H(0, handle)
	o.d.BS(0) // no EED
	return o
}

// newNonEntity starts a non-entity object with its common handles.
func newNonEntity(typ int, handle, owner uint64, reactors ...uint64) *objBuilder {
	o := newObj(typ, handle)
	o.d.BL(len(reactors))
	o.h.H(hSoftPointer, owner)
	for _, r := range reactors {
		o.h.H(hSoftPointer, r)
	}
	o.h.H(hHardOwner, 0) // xdictionary
	return o
}

// tableRecord writes COMMON_TABLE_FLAGS and the xref handle.
func (o *objBuilder) tableRecord(name string) {
	o.d.TV(name)
	o.d.B(true) // 64-flag
	o.d.BS(0)   // xref index
	o.d.B(false)
	o.h.H(hHardPointer, 0) // xref block
}

type entityCommon struct {
	entmode    uint // 0 owner present, 1 paper space, 2 model space
	owner      uint64
	color      int
	ltype      uint64 // 0 = ByLayer
	lineweight byte   // lineweight index, 29 ByLayer, 31 default
	prev, next uint64
	layer      uint64
}

func newEntity(typ int, handle uint64, c entityCommon) *objBuilder {
	o := newObj(typ, handle)
	o.d.B(false) // no preview
	o.d.BB(c.entmode)
	o.d.BL(0)    // reactors
	o.d.B(false) // nolinks = 0: explicit prev/next
	o.d.CMC(c.color)
	o.d.BD(1.0) // ltype scale
	if c.ltype != 0 {
		o.d.BB(3)
	} else {
		o.d.BB(0)
	}
	o.d.BB(0) // plotstyle ByLayer
	o.d.BS(0) // visible
	o.d.RC(c.lineweight)

	if c.entmode == 0 {
		o.h.H(hSoftPointer, c.owner)
	}
	o.h.H(hHardOwner, 0) // xdictionary
	o.h.H(hSoftPointer, c.prev)
	o.h.H(hSoftPointer, c.next)
	o.h.H(hHardPointer, c.layer)
	if c.ltype != 0 {
		o.h.H(hHardPointer, c.ltype)
	}
	return o
}

// finish joins the streams and frames the object: MS size, data, CRC.
func (o *objBuilder) finish() []byte {
	bitsize := uint32(o.d.bits())
	for i := 0; i < 4; i++ {
		o.d.setBits(o.sizePos+uint64(8*i), uint64(byte(bitsize>>(8*uint(i)))), 8)
	}
	o.d.append(&o.h)
	data := o.d.bytes()
	out := appendMS(nil, len(data))
	out = append(out, data...)
	crc := crc16(0xC0C1, out)
	return append(out, byte(crc), byte(crc>>8))
}
