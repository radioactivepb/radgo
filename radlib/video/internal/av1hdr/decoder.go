// Package av1hdr reads AV1 bitstreams as far as a hardware decoder needs:
// the OBUs of a temporal unit, the sequence and frame headers, where the tiles
// are and which buffers each frame reads and writes. It decodes no pixels;
// package radlib/video/av1 does that in software.
//
// Packets are temporal units in the low-overhead format, as MP4 and Matroska
// store them.
//
// # Pictures and slots
//
// The decoder numbers its own picture buffers, the slots: 0 to Slots()-1.
// A reference index of the stream (0 to 7) is mapped to a slot, and indices
// that hold the same picture share one.
//
// The Pictures of a packet must be handled in order, each one completely
// before the next: decode into Slot when it is not -1, then, when Show is
// set, take or copy the picture in ShownSlot, applying Header.FilmGrain. A
// later picture may decode into that slot again. A caller that wants to keep
// a slot longer calls Hold and sets Extra to the number of slots it may hold
// at once.
//
// A hardware decoder that adds film grain does so while decoding, into
// another picture than the reference. For show_existing_frame there is then
// nothing to decode: the caller shows the grained picture it made of
// ShownSlot, and so keeps one for each slot.
//
// A packet of a stream with several spatial layers holds several shown
// pictures; libaom and dav1d by default output only the last.
package av1hdr

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

var (
	// ErrInvalid is wrapped by the errors for a malformed or truncated
	// stream, and for one that refers to pictures the decoder has not seen.
	ErrInvalid = errors.New("av1hdr: invalid bitstream")
	// ErrUnsupported is wrapped by the errors for a stream that uses a
	// feature this package lacks.
	ErrUnsupported = errs.Unsupported("av1hdr: unsupported feature")
	// ErrNoSlot is returned when every slot is referenced or held.
	ErrNoSlot = errors.New("av1hdr: no free slot")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

func unsupported(what string) error { return fmt.Errorf("%w: %s", ErrUnsupported, what) }

// NumSlots is the number of slots the stream itself needs: one for each
// reference index and one for the picture being decoded.
const NumSlots = numRefFrames + 1

// maxExtra bounds Decoder.Extra.
const maxExtra = 64

// maxPictures bounds the pictures of one packet, far above what a temporal
// unit holds, so that hostile data of tiny frames cannot use much memory.
const maxPictures = 128

// Tile is one tile of a frame. Offset is from the start of the packet and
// does not include the size that precedes all but the last tile of a group.
type Tile struct {
	Offset, Size int
	Row, Col     int
}

// ReferenceInfo is what the specification saves of a frame for the frames
// that predict from it, as far as a hardware decoder asks for it.
type ReferenceInfo struct {
	FrameType uint8
	OrderHint uint8
	// SavedOrderHints and the bits of RefFrameSignBias are by reference
	// name.
	SavedOrderHints          [totalRefsPerFrame]uint8
	RefFrameSignBias         uint8
	DisableFrameEndUpdateCdf bool
	SegmentationEnabled      bool
}

// Ref is what a reference index held before a picture was decoded.
type Ref struct {
	Slot          int // -1 when the index holds nothing
	Width, Height int // the upscaled size
	Info          ReferenceInfo
}

// Picture is one frame of a packet: what to decode and what to show.
type Picture struct {
	// Sequence is the sequence header in force. It does not change.
	Sequence *SequenceHeader
	Header   FrameHeader

	// Offset and Size are the bytes of the frame in the packet, from the
	// OBU of its frame header to the end of its last tile group.
	// HeaderOffset is where the frame header itself starts and HeaderSize
	// its length.
	Offset, Size             int
	HeaderOffset, HeaderSize int
	Tiles                    []Tile // by tile number

	// Slot is the slot to decode into, or -1 for show_existing_frame.
	Slot int
	// RefSlots are the slots of the references LAST to ALTREF, all -1 in an
	// intra frame.
	RefSlots [refsPerFrame]int
	// Refs is the state of the eight reference indices before this picture.
	Refs [numRefFrames]Ref
	// Info is what this picture is saved with as a reference.
	Info ReferenceInfo
	// Free lists the slots that hold no reference and are not held once
	// this picture is done.
	Free []int

	// Show is set when the picture in ShownSlot is to be shown now: the one
	// just decoded, or an older one for show_existing_frame.
	Show      bool
	ShownSlot int

	// The size of the picture decoded or shown, after superres.
	Width, Height             int
	RenderWidth, RenderHeight int
}

// refState is one entry of the reference store (section 7.20).
type refState struct {
	valid bool
	slot  int
	// orderHint is RefOrderHint, which an error resilient frame may set
	// without giving the reference a picture.
	orderHint uint8
	frameID   uint32

	upscaledWidth, frameHeight int
	renderWidth, renderHeight  int
	bitDepth, subX, subY       uint8

	info           ReferenceInfo
	gm             [totalRefsPerFrame][6]int32
	grain          FilmGrain
	refDeltas      [totalRefsPerFrame]int8
	modeDeltas     [2]int8
	featureEnabled [maxSegments]uint8
	featureData    [maxSegments][segLvlMax]int16
}

type slotState struct {
	held int
	used uint64 // when last written or shown, for reuse
}

// pending is a frame whose tile groups are still coming.
type pending struct {
	parser *frameParser
	pic    Picture
}

// Decoder follows the state of one AV1 stream. The zero value is ready.
type Decoder struct {
	// Extra is the number of slots beyond NumSlots, for a caller that holds
	// slots. It is read at the first Decode and after Reset; slots are never
	// taken away.
	Extra int
	// OperatingPoint selects the operating point of a scalable stream; 0,
	// the default, is all layers or the best.
	OperatingPoint int

	seq        *SequenceHeader
	started    bool
	slots      []slotState
	refs       [numRefFrames]refState
	orderHints [totalRefsPerFrame]uint8
	clock      uint64
}

func (d *Decoder) start() {
	if d.started {
		return
	}
	d.started = true
	n := NumSlots + min(max(d.Extra, 0), maxExtra)
	for len(d.slots) < n {
		d.slots = append(d.slots, slotState{})
	}
}

// Slots returns the number of slots in use: NumSlots plus Extra.
func (d *Decoder) Slots() int {
	d.start()
	return len(d.slots)
}

// Hold keeps a slot from being decoded into until as many calls of Release.
func (d *Decoder) Hold(slot int) {
	d.start()
	if slot >= 0 && slot < len(d.slots) {
		d.slots[slot].held++
	}
}

// Release undoes one Hold.
func (d *Decoder) Release(slot int) {
	if slot >= 0 && slot < len(d.slots) && d.slots[slot].held > 0 {
		d.slots[slot].held--
	}
}

// Reset forgets the pictures, as after a seek: decoding then starts again at
// a key frame or an intra-only frame. The sequence header is kept, as a
// container may give it only once, and held slots stay held.
func (d *Decoder) Reset() {
	slots := d.slots
	for i := range slots {
		slots[i] = slotState{held: slots[i].held}
	}
	*d = Decoder{Extra: d.Extra, OperatingPoint: d.OperatingPoint, seq: d.seq, slots: slots}
}

// Sequence returns the sequence header in force, or nil before one was seen.
func (d *Decoder) Sequence() *SequenceHeader { return d.seq }

// Configure reads the sequence header of an av1C box, which MP4 and Matroska
// keep as the track's codec private data.
func (d *Decoder) Configure(av1C []byte) error {
	// marker and version, then three bytes that repeat the sequence header.
	if len(av1C) < 4 || av1C[0] != 0x81 {
		return invalid("not an av1C box")
	}
	data := av1C[4:]
	for pos := 0; pos < len(data); {
		o, err := readOBU(data, pos)
		if err != nil {
			return err
		}
		pos = o.end
		if o.typ == obuSequenceHeader {
			if err := d.sequence(data[o.payload:o.end]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Decoder) sequence(payload []byte) error {
	s, err := ParseSequenceHeader(payload)
	if err != nil {
		return err
	}
	if d.seq != nil && !sameVideo(d.seq, s) {
		// A new coded video sequence: nothing before it can be used.
		d.refs = [numRefFrames]refState{}
		d.orderHints = [totalRefsPerFrame]uint8{}
	}
	d.seq = s
	return nil
}

// dropped reports whether an OBU is of a layer outside the operating point.
func (d *Decoder) dropped(o *obu) bool {
	if d.seq == nil || !o.extension || o.typ == obuSequenceHeader || o.typ == obuTemporalDelimiter {
		return false
	}
	op := d.OperatingPoint
	if op < 0 || op >= len(d.seq.OperatingPoints) {
		op = 0
	}
	idc := d.seq.OperatingPoints[op].Idc
	return idc != 0 && (idc>>o.temporalID&1 == 0 || idc>>(o.spatialID+8)&1 == 0)
}

// Decode reads one temporal unit and returns its pictures in decoding order.
// On an error the pictures before the bad frame are returned with it; they
// are good, and the decoder's state is as after the last of them.
func (d *Decoder) Decode(packet []byte) ([]Picture, error) {
	d.start()
	var out []Picture
	var cur *pending
	for pos := 0; pos < len(packet); {
		o, err := readOBU(packet, pos)
		if err != nil {
			return out, err
		}
		pos = o.end
		if d.dropped(&o) {
			continue
		}
		switch o.typ {
		case obuSequenceHeader:
			if cur != nil {
				return out, invalid("sequence header inside a frame")
			}
			if err := d.sequence(packet[o.payload:o.end]); err != nil {
				return out, err
			}
		case obuTemporalDelimiter:
			if cur != nil {
				return out, invalid("temporal delimiter inside a frame")
			}
		case obuFrameHeader, obuFrame:
			if cur != nil {
				if o.typ == obuFrame {
					return out, invalid("a frame starts before the last one has its tiles")
				}
				continue // a copy of the frame header
			}
			if len(out) >= maxPictures {
				return out, invalid("more than %d frames in a packet", maxPictures)
			}
			cur, err = d.frameHeader(packet, &o)
			if err != nil {
				return out, err
			}
			if cur.pic.Header.ShowExistingFrame {
				out = append(out, d.commit(cur))
				cur = nil
				continue
			}
			if o.typ == obuFrame {
				// byte_alignment, then tile_group_obu.
				start := o.payload + cur.pic.HeaderSize
				if err := cur.tileGroup(packet, start, o.end); err != nil {
					return out, err
				}
			}
		case obuTileGroup:
			if cur == nil {
				return out, invalid("tile group without a frame header")
			}
			if err := cur.tileGroup(packet, o.payload, o.end); err != nil {
				return out, err
			}
		case obuTileList:
			return out, unsupported("large scale tiles")
		default:
			// Redundant frame headers, metadata, padding and reserved
			// OBUs are ignored.
		}
		if cur != nil {
			t := &cur.pic.Header.TileInfo
			if len(cur.pic.Tiles) == t.TileCols*t.TileRows {
				cur.pic.Size = o.end - cur.pic.Offset
				out = append(out, d.commit(cur))
				cur = nil
			}
		}
	}
	if cur != nil {
		return out, invalid("the packet ends before the tiles of its frame")
	}
	return out, nil
}

// frameHeader reads a frame header and picks its slot. The decoder's state is
// not changed until commit.
func (d *Decoder) frameHeader(packet []byte, o *obu) (*pending, error) {
	if d.seq == nil {
		return nil, invalid("frame header before the sequence header")
	}
	p := &frameParser{seq: d.seq, refs: d.refs, orderHints: d.orderHints, r: bitReader{b: packet[o.payload:o.end]}}
	p.h.TemporalID, p.h.SpatialID = o.temporalID, o.spatialID
	if err := p.uncompressedHeader(); err != nil {
		return nil, err
	}
	if p.r.err != nil {
		return nil, p.r.err
	}
	h := &p.h
	cur := &pending{parser: p}
	pic := &cur.pic
	*pic = Picture{Sequence: d.seq, Header: *h, Offset: o.start, Size: o.end - o.start,
		HeaderOffset: o.payload, HeaderSize: p.r.bytes(), Slot: -1, ShownSlot: -1}
	for i := range pic.RefSlots {
		pic.RefSlots[i] = -1
	}
	for i := range d.refs {
		r := &d.refs[i]
		pic.Refs[i] = Ref{Slot: -1}
		if r.valid {
			pic.Refs[i] = Ref{Slot: r.slot, Width: r.upscaledWidth, Height: r.frameHeight, Info: r.info}
		}
	}
	if h.ShowExistingFrame {
		return cur, nil
	}
	pic.Slot = d.freeSlot()
	if pic.Slot < 0 {
		return nil, ErrNoSlot
	}
	if !h.Intra() {
		for i, idx := range h.RefFrameIdx {
			pic.RefSlots[i] = d.refs[idx].slot
		}
	}
	pic.Info = ReferenceInfo{
		FrameType:                h.FrameType,
		OrderHint:                h.OrderHint,
		SavedOrderHints:          p.orderHints,
		RefFrameSignBias:         h.RefFrameSignBias,
		DisableFrameEndUpdateCdf: h.DisableFrameEndUpdateCdf,
		SegmentationEnabled:      h.Segmentation.Enabled,
	}
	pic.Width, pic.Height, pic.RenderWidth, pic.RenderHeight = h.UpscaledWidth, h.FrameHeight, h.RenderWidth, h.RenderHeight
	return cur, nil
}

// tileGroup is tile_group_obu, in packet[start:end].
func (cur *pending) tileGroup(packet []byte, start, end int) error {
	if start > end {
		return errTruncated
	}
	t := &cur.pic.Header.TileInfo
	data := packet[start:end]
	r := &bitReader{b: data}
	n := t.TileCols * t.TileRows
	first, last := 0, n-1
	if n > 1 && r.flag() { // tile_start_and_end_present_flag
		bits := int(t.TileColsLog2 + t.TileRowsLog2)
		first = int(r.f(bits))
		last = int(r.f(bits))
	}
	if r.err != nil {
		return r.err
	}
	if first != len(cur.pic.Tiles) || last < first || last >= n {
		return invalid("tile group %d to %d out of order", first, last)
	}
	pos := r.bytes()
	for num := first; num <= last; num++ {
		size := len(data) - pos
		if num != last {
			bytes := int(t.TileSizeBytes)
			if bytes > size {
				return errTruncated
			}
			var v uint64 // four bytes can pass a 32-bit int
			for i := range bytes {
				v |= uint64(data[pos+i]) << (8 * i)
			}
			v++ // tile_size_minus_1
			pos += bytes
			if v > uint64(len(data)-pos) {
				return invalid("tile %d of %d bytes does not fit", num, v)
			}
			size = int(v)
		}
		if size <= 0 {
			return invalid("tile %d is empty", num)
		}
		cur.pic.Tiles = append(cur.pic.Tiles, Tile{Offset: start + pos, Size: size, Row: num / t.TileCols, Col: num % t.TileCols})
		pos += size
	}
	return nil
}

// commit does the reference frame update process (7.20), and for
// show_existing_frame the loading process (7.21) before it.
func (d *Decoder) commit(cur *pending) Picture {
	p, pic := cur.parser, cur.pic
	h := &p.h
	d.refs, d.orderHints = p.refs, p.orderHints
	d.clock++
	if h.ShowExistingFrame {
		shown := d.refs[h.FrameToShowMapIdx]
		d.slots[shown.slot].used = d.clock
		pic.Info = shown.info
		pic.Show, pic.ShownSlot = true, shown.slot
		pic.Width, pic.Height, pic.RenderWidth, pic.RenderHeight = shown.upscaledWidth, shown.frameHeight, shown.renderWidth, shown.renderHeight
		if h.FrameType == KeyFrame {
			// A shown key frame refreshes every reference with itself.
			for i := range d.refs {
				d.refs[i] = shown
			}
			d.orderHints = shown.info.SavedOrderHints
		}
		pic.Free = d.free()
		return pic
	}
	d.slots[pic.Slot].used = d.clock
	s := d.seq
	for i := range d.refs {
		if h.RefreshFrameFlags>>i&1 == 0 {
			continue
		}
		d.refs[i] = refState{
			valid: true, slot: pic.Slot, orderHint: h.OrderHint, frameID: h.CurrentFrameID,
			upscaledWidth: h.UpscaledWidth, frameHeight: h.FrameHeight,
			renderWidth: h.RenderWidth, renderHeight: h.RenderHeight,
			bitDepth: s.Color.BitDepth, subX: s.Color.SubsamplingX, subY: s.Color.SubsamplingY,
			info: pic.Info, gm: h.GlobalMotion.Params, grain: h.FilmGrain,
			refDeltas: h.LoopFilter.RefDeltas, modeDeltas: h.LoopFilter.ModeDeltas,
			featureEnabled: h.Segmentation.FeatureEnabled, featureData: h.Segmentation.FeatureData,
		}
	}
	if h.ShowFrame {
		pic.Show, pic.ShownSlot = true, pic.Slot
	}
	pic.Free = d.free()
	return pic
}

func (d *Decoder) referenced(slot int) bool {
	for i := range d.refs {
		if d.refs[i].valid && d.refs[i].slot == slot {
			return true
		}
	}
	return false
}

// freeSlot picks the slot to decode into: of those neither referenced nor
// held, the one left alone longest.
func (d *Decoder) freeSlot() int {
	best := -1
	for i := range d.slots {
		if d.slots[i].held == 0 && !d.referenced(i) && (best < 0 || d.slots[i].used < d.slots[best].used) {
			best = i
		}
	}
	return best
}

func (d *Decoder) free() []int {
	var out []int
	for i := range d.slots {
		if d.slots[i].held == 0 && !d.referenced(i) {
			out = append(out, i)
		}
	}
	return out
}
