// Package vp9 reads VP9 bitstreams as far as a hardware decoder needs: the
// frames of a packet, their headers, where their tiles are and which buffers
// they read and write. It decodes no pixels.
//
// # Pictures and slots
//
// The decoder numbers its own picture buffers, the slots: 0 to Slots()-1.
// A reference index of the stream (0 to 7) is mapped to a slot, and two
// indices that hold the same picture share one.
//
// The Pictures of a packet must be handled in order, each one completely
// before the next: decode into Slot when it is not -1, then, when Show is
// set, take or copy the picture in ShownSlot. A later picture may decode into
// that slot again. A caller that wants to keep a slot longer calls Hold and
// sets Extra to the number of slots it may hold at once.
package vp9

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

var (
	// ErrInvalid is wrapped by the errors for a malformed or truncated
	// stream, and for one that refers to pictures the decoder has not seen.
	ErrInvalid = errors.New("vp9: invalid bitstream")
	// ErrUnsupported is wrapped by the errors for a stream that uses a
	// feature this package lacks.
	ErrUnsupported = errs.Unsupported("vp9: unsupported feature")
	// ErrNoSlot is returned when every slot is referenced or held.
	ErrNoSlot = errors.New("vp9: no free slot")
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

// Tile is one tile of a frame. Offset is from the start of the packet and
// does not include the size that precedes all but the last tile.
type Tile struct {
	Offset, Size int
	Row, Col     int
}

// Ref is what a reference index held before a picture was decoded.
type Ref struct {
	Slot          int // -1 when the index holds nothing
	Width, Height int
}

// Picture is one frame of a packet: what to decode and what to show.
type Picture struct {
	Header Header
	// Offset and Size are the bytes of the frame in the packet.
	// CompressedHeaderOffset and TilesOffset are from the start of the
	// packet as well, and zero for show_existing_frame.
	Offset, Size           int
	CompressedHeaderOffset int
	TilesOffset            int
	Tiles                  []Tile

	// Slot is the slot to decode into, or -1 for show_existing_frame.
	Slot int
	// RefSlots are the slots of LAST, GOLDEN and ALTREF, -1 in an intra
	// frame.
	RefSlots [3]int
	// Refs is the state of the eight reference indices before this picture.
	Refs [8]Ref
	// Free lists the slots that hold no reference and are not held once
	// this picture is done.
	Free []int

	// Show is set when the picture in ShownSlot is to be shown now: the one
	// just decoded, or an older one for show_existing_frame.
	Show      bool
	ShownSlot int

	// The size and format of the picture decoded or shown.
	Width, Height             int
	RenderWidth, RenderHeight int
	Color                     ColorConfig
}

type slotState struct {
	width, height             int
	renderWidth, renderHeight int
	color                     ColorConfig
	held                      int
	used                      uint64 // when last written or shown, for reuse
}

// Decoder follows the state of one VP9 stream. The zero value is ready.
type Decoder struct {
	// Extra is the number of slots beyond NumSlots, for a caller that holds
	// slots. It is read at the first Decode and after Reset; slots are never
	// taken away.
	Extra int

	started bool
	slots   []slotState
	refs    [numRefFrames]int // slot of each reference index, or -1
	clock   uint64

	color      ColorConfig
	refDeltas  [4]int8
	modeDeltas [2]int8
	seg        segmentationState
	last       struct {
		valid, shown, intraOnly bool
		width, height           int
	}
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
	for i := range d.refs {
		d.refs[i] = -1
	}
	d.color = ColorConfig{BitDepth: 8, SubsamplingX: 1, SubsamplingY: 1}
	d.refDeltas = defaultRefDeltas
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

// Reset forgets the stream, as after a seek: decoding then starts again at a
// key frame or an intra-only frame. Held slots stay held.
func (d *Decoder) Reset() {
	slots, extra := d.slots, d.Extra
	for i := range slots {
		slots[i] = slotState{held: slots[i].held}
	}
	*d = Decoder{Extra: extra, slots: slots}
}

// Decode reads one packet and returns its pictures in decoding order. On an
// error the pictures before the bad frame are returned with it; they are
// good, and the decoder's state is as after the last of them.
func (d *Decoder) Decode(packet []byte) ([]Picture, error) {
	d.start()
	frames, err := Split(packet)
	if err != nil {
		return nil, err
	}
	var out []Picture
	for _, f := range frames {
		p, err := d.frame(packet, f)
		if err != nil {
			return out, err
		}
		out = append(out, p)
	}
	return out, nil
}

// frame reads one frame and commits its effect on the state.
func (d *Decoder) frame(packet []byte, f Range) (Picture, error) {
	data := packet[f.Offset : f.Offset+f.Size]
	h, err := d.parseHeader(data)
	if err != nil {
		return Picture{}, err
	}
	p := Picture{Header: h, Offset: f.Offset, Size: f.Size, Slot: -1, RefSlots: [3]int{-1, -1, -1}}
	for i, s := range d.refs {
		p.Refs[i] = Ref{Slot: s}
		if s >= 0 {
			p.Refs[i].Width, p.Refs[i].Height = d.slots[s].width, d.slots[s].height
		}
	}

	if h.ShowExistingFrame {
		s := d.refs[h.FrameToShowMapIdx]
		if s < 0 {
			return p, invalid("show_existing_frame of an empty reference")
		}
		st := &d.slots[s]
		d.clock++
		st.used = d.clock
		p.Show, p.ShownSlot = true, s
		p.Width, p.Height, p.RenderWidth, p.RenderHeight, p.Color = st.width, st.height, st.renderWidth, st.renderHeight, st.color
		p.Free = d.free()
		return p, nil
	}

	head := h.UncompressedSize + h.CompressedSize
	if head > len(data) {
		return p, invalid("compressed header of %d bytes does not fit", h.CompressedSize)
	}
	p.CompressedHeaderOffset = f.Offset + h.UncompressedSize
	p.TilesOffset = f.Offset + head
	p.Tiles, err = tiles(data[head:], p.TilesOffset, &h)
	if err != nil {
		return p, err
	}

	slot := d.freeSlot()
	if slot < 0 {
		return p, ErrNoSlot
	}
	if h.FrameType != KeyFrame && !h.IntraOnly {
		for i, idx := range h.RefFrameIdx {
			p.RefSlots[i] = d.refs[idx]
		}
	}

	// The frame is good: commit its state.
	d.clock++
	st := &d.slots[slot]
	*st = slotState{
		width: h.Width, height: h.Height,
		renderWidth: h.RenderWidth, renderHeight: h.RenderHeight,
		color: h.Color, held: st.held, used: d.clock,
	}
	for i := range d.refs {
		if h.RefreshFrameFlags>>i&1 != 0 {
			d.refs[i] = slot
		}
	}
	d.color = h.Color
	d.refDeltas, d.modeDeltas = h.LoopFilter.RefDeltas, h.LoopFilter.ModeDeltas
	d.seg = segmentationState{h.Segmentation.AbsOrDeltaUpdate, h.Segmentation.FeatureEnabled, h.Segmentation.FeatureData}
	d.last.valid, d.last.shown, d.last.intraOnly = true, h.ShowFrame, h.IntraOnly
	d.last.width, d.last.height = h.Width, h.Height

	p.Slot = slot
	p.Show = h.ShowFrame
	if p.Show {
		p.ShownSlot = slot
	} else {
		p.ShownSlot = -1
	}
	p.Width, p.Height, p.RenderWidth, p.RenderHeight, p.Color = h.Width, h.Height, h.RenderWidth, h.RenderHeight, h.Color
	p.Free = d.free()
	return p, nil
}

func (d *Decoder) referenced(slot int) bool {
	for _, s := range d.refs {
		if s == slot {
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

// tiles splits the tile data of a frame; base is its offset in the packet.
func tiles(data []byte, base int, h *Header) ([]Tile, error) {
	cols, rows := 1<<h.TileColsLog2, 1<<h.TileRowsLog2
	n := cols * rows
	// Every tile but the last has a 4-byte size, so a header cannot make
	// this allocate more than the data pays for.
	if (n-1)*4 > len(data) {
		return nil, invalid("%d tiles do not fit in %d bytes", n, len(data))
	}
	out := make([]Tile, 0, n)
	pos := 0
	for row := range rows {
		for col := range cols {
			size := len(data) - pos
			if len(out) < n-1 {
				if size < 4 {
					return nil, invalid("tile %d is truncated", len(out))
				}
				v := uint64(data[pos])<<24 | uint64(data[pos+1])<<16 | uint64(data[pos+2])<<8 | uint64(data[pos+3])
				pos += 4
				if v > uint64(len(data)-pos) {
					return nil, invalid("tile %d of %d bytes does not fit", len(out), v)
				}
				size = int(v)
			}
			out = append(out, Tile{Offset: base + pos, Size: size, Row: row, Col: col})
			pos += size
		}
	}
	return out, nil
}
