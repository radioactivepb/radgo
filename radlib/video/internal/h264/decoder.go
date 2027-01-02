package h264

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
)

// Fields of a frame, as bits.
const (
	Top    = 1
	Bottom = 2
	Both   = Top | Bottom
)

// Params are the parameter sets of a stream at one point of it. They don't
// change; new ones make another Params.
type Params struct {
	SPS []*SPS
	PPS []*PPS // those whose SPS is there too
	// Units are the NAL units that they are from, for decoders that take a
	// byte stream.
	Units [][]byte
}

// Picture is a frame or a field to decode.
type Picture struct {
	Params *Params // SPS and PPS are among them
	SPS    *SPS
	PPS    *PPS
	Header *SliceHeader // of the first slice
	// Slices are the NAL units of the picture, without a start code. They
	// are parts of the packet.
	Slices [][]byte
	// Headers are those of the slices.
	Headers []*SliceHeader
	Intra   bool // all slices are
	// Scan is how the rows of the frame were filmed. The second field of a
	// frame has that of the first.
	Scan Scan

	// Frame is a number for the frame that the picture is or belongs to. The
	// two fields of a frame have the same one.
	Frame uint64
	// Fields says what is decoded: Both for a frame.
	Fields uint8
	// Complete is false for a first field whose second one follows in the
	// same packet. If the second comes in another packet it is true for both,
	// since nobody can know that it will.
	Complete bool
	Second   bool // the second field of a frame

	// Slot is where to decode to. The slot is in use as long as a picture has
	// it among its Refs, and otherwise until the frame is complete.
	Slot int
	POC  [2]int32 // of the top and the bottom field; what isn't decoded has the other's
	// Refs are all pictures that are marked as references, in the order of
	// their slots.
	Refs []Ref
}

// Ref is a frame, or one or both fields of one, that later pictures can refer
// to.
type Ref struct {
	Slot int
	// Fields says which fields can be referred to, and Coded how the frame was
	// decoded: as one picture or in fields.
	Fields      uint8
	CodedFields bool
	LongTerm    bool
	NonExisting bool   // a frame that is missing in the stream; the slot was never decoded to
	FrameNum    uint16 // or LongTermFrameIdx
	POC         [2]int32

	// Long says which of Fields are long-term references, with the number
	// LongTermFrameIdx; the others are short-term ones of frame_num ShortNum.
	Long     uint8
	ShortNum uint16
}

// Output is a frame that is to be shown now, or never. Each frame comes once.
type Output struct {
	Frame uint64
	// Hidden is set after a start in the middle of a stream for frames that
	// refer to ones before it, and so can't be right.
	Hidden bool
}

// Decoder keeps the state of a stream. The zero value is not ready, see New.
type Decoder struct {
	lengthSize int // of a NAL unit's length; 0 for start codes
	sps        [32]*SPS
	spsNAL     [32][]byte
	pps        map[uint8][]byte
	params     *Params        // nil if something has changed
	parsed     map[uint8]*PPS // of pps; nil for a broken one
	scratch    []byte

	pictures []*picture // of the packet
	scan     scanState
	buf      dpb
}

// picture is a picture while its slices are gathered.
type picture struct {
	Picture
	recovery int // recovery_frame_cnt, or -1
	params   *Params
	timing   []byte // the SEI message pic_timing, or nil
}

// New returns a decoder. config is the AVCDecoderConfigurationRecord of the
// track (ISO/IEC 14496-15), as in media.Track's CodecPrivate; without one, or
// if it has start codes, the packets are taken as a byte stream (Annex B).
func New(config []byte) (*Decoder, error) {
	d := &Decoder{pps: map[uint8][]byte{}, parsed: map[uint8]*PPS{}}
	d.Reset()
	if len(config) == 0 {
		return d, nil
	}
	if bytes.HasPrefix(config, []byte{0, 0, 1}) || bytes.HasPrefix(config, []byte{0, 0, 0, 1}) {
		for nal := range startCodes(config) {
			if err := d.parameters(nal); err != nil {
				return nil, err
			}
		}
		return d, nil
	}
	bad := fmt.Errorf("%w: the track's configuration record", ErrData)
	if len(config) < 7 || config[0] != 1 {
		return nil, bad
	}
	d.lengthSize = int(config[4]&3) + 1
	if d.lengthSize == 3 {
		return nil, bad
	}
	n, b := int(config[5]&31), config[6:]
	for i := range 2 {
		if i == 1 {
			if len(b) == 0 {
				return nil, bad
			}
			n, b = int(b[0]), b[1:]
		}
		for range n {
			if len(b) < 2 || int(binary.BigEndian.Uint16(b)) > len(b)-2 {
				return nil, bad
			}
			size := int(binary.BigEndian.Uint16(b))
			nal := b[2 : 2+size]
			b = b[2+size:]
			if size == 0 {
				continue
			}
			if err := d.parameters(nal); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

// What a hostile file may cost. A packet has one frame or two fields; more is
// taken from files that put several into one.
const (
	maxPictures = 64
	maxSlices   = 8192    // of one picture; levels allow a few hundred
	maxSPSSize  = 1 << 14 // real ones have less than 4 KB, with all lists and 255 offsets
	maxPPSSize  = 1 << 12
)

// parameters keeps a parameter set. NAL units of other types are ignored.
func (d *Decoder) parameters(nal []byte) error {
	if len(nal) == 0 {
		return nil
	}
	switch nal[0] & 31 {
	case nalSPS:
		if len(nal) > maxSPSSize {
			return fmt.Errorf("%w: a sequence parameter set of %d bytes", ErrData, len(nal))
		}
		s, err := ParseSPS(nal)
		if err != nil {
			return err
		}
		if !bytes.Equal(d.spsNAL[s.ID], nal) {
			d.sps[s.ID], d.spsNAL[s.ID], d.params = s, bytes.Clone(nal), nil
			clear(d.parsed) // they are read with their SPS
		}
	case nalPPS:
		if len(nal) > maxPPSSize {
			return fmt.Errorf("%w: a picture parameter set of %d bytes", ErrData, len(nal))
		}
		r := bitReader{b: unescape(nil, nal[1:], 8)}
		id := uint8(r.ueMax(255))
		if r.bad {
			return fmt.Errorf("%w: picture parameter set", ErrData)
		}
		if !bytes.Equal(d.pps[id], nal) {
			d.pps[id], d.params = bytes.Clone(nal), nil
			delete(d.parsed, id)
		}
	}
	return nil
}

// Params returns the parameter sets as they are now.
func (d *Decoder) Params() *Params {
	if d.params != nil {
		return d.params
	}
	p := new(Params)
	for i, s := range d.sps {
		if s != nil {
			p.SPS, p.Units = append(p.SPS, s), append(p.Units, d.spsNAL[i])
		}
	}
	for id := range 256 {
		if nal := d.pps[uint8(id)]; nal != nil {
			// A broken one matters only to the slices that name it.
			x, ok := d.parsed[uint8(id)]
			if !ok {
				x, _ = ParsePPS(nal, func(id uint8) *SPS { return d.sps[id] })
				d.parsed[uint8(id)] = x
			}
			if x != nil {
				p.PPS, p.Units = append(p.PPS, x), append(p.Units, nal)
			}
		}
	}
	d.params = p
	return p
}

// find returns the parameter sets for a slice.
func (d *Decoder) find(id uint8) (*SPS, *PPS, error) {
	i := slices.IndexFunc(d.Params().PPS, func(p *PPS) bool { return p.ID == id })
	if i < 0 {
		return nil, nil, fmt.Errorf("%w: a slice without its picture parameter set %d", ErrData, id)
	}
	p := d.params.PPS[i]
	if p.SliceGroups > 1 {
		return nil, nil, fmt.Errorf("%w: flexible macroblock ordering", ErrUnsupported)
	}
	return d.sps[p.SPSID], p, nil
}

// startCodes goes through the NAL units of a byte stream.
func startCodes(b []byte) func(yield func([]byte) bool) {
	return func(yield func([]byte) bool) {
		start := bytes.Index(b, []byte{0, 0, 1})
		for start >= 0 {
			b = b[start+3:]
			nal := b
			if start = bytes.Index(b, []byte{0, 0, 1}); start >= 0 {
				nal = b[:start]
			}
			if nal = bytes.TrimRight(nal, "\x00"); len(nal) > 0 && !yield(nal) {
				return
			}
		}
	}
}

// units calls f for the NAL units of a packet.
func (d *Decoder) units(b []byte, f func(nal []byte)) error {
	if d.lengthSize == 0 {
		for nal := range startCodes(b) {
			f(nal)
		}
		return nil
	}
	for len(b) >= d.lengthSize {
		n := uint64(0)
		for _, c := range b[:d.lengthSize] {
			n = n<<8 | uint64(c)
		}
		b = b[d.lengthSize:]
		if n > uint64(len(b)) {
			return fmt.Errorf("%w: a NAL unit of %d bytes, there are %d", ErrData, n, len(b))
		}
		if nal := bytes.TrimRight(b[:n], "\x00"); len(nal) > 0 {
			f(nal)
		}
		b = b[n:]
	}
	if len(b) > 0 {
		return fmt.Errorf("%w: %d bytes after the last NAL unit", ErrData, len(b))
	}
	return nil
}

// Decode takes a packet: one frame, or two fields. It returns the pictures to
// decode, in that order, and what to show after them.
// An error is about a part of the packet; what is returned with it is good.
//
// The pictures refer to the packet's bytes.
func (d *Decoder) Decode(packet []byte) (pics []Picture, show []Output, err error) {
	err = d.gather(packet)
	fail := func(e error) {
		if err == nil {
			err = e
		}
	}
	for i, p := range d.pictures {
		next := (*picture)(nil)
		if i+1 < len(d.pictures) {
			next = d.pictures[i+1]
		}
		ok, e := d.buf.add(p, next)
		if e != nil {
			fail(e)
		}
		if p.Second {
			p.Scan = d.scan.last
		} else {
			p.Scan = d.scan.next(p, next)
		}
		if ok {
			pics = append(pics, p.Picture)
		}
	}
	show, d.buf.show = d.buf.show, nil
	return pics, show, err
}

// gather finds the pictures of a packet, for d.pictures.
func (d *Decoder) gather(packet []byte) (err error) {
	fail := func(e error) {
		if err == nil {
			err = e
		}
	}
	clear(d.pictures)
	d.pictures = d.pictures[:0]
	recovery := -1
	var timing []byte
	open := true // the next slice may belong to the last picture
	var prev *SliceHeader
	fail(d.units(packet, func(nal []byte) {
		switch typ := nal[0] & 31; typ {
		case nalSlice, nalIDR:
			if len(d.pictures) == maxPictures && !open {
				fail(fmt.Errorf("%w: more than %d pictures in a packet", ErrData, maxPictures))
				return
			}
			h, sps, pps, buf, e := parseSlice(nal, d.scratch, d.find)
			d.scratch = buf
			if e != nil {
				fail(e)
				return
			}
			if h.RedundantPicCnt > 0 {
				return
			}
			if n := len(d.pictures); n == 0 || !open || newPicture(prev, h) {
				if n == maxPictures {
					fail(fmt.Errorf("%w: more than %d pictures in a packet", ErrData, maxPictures))
					open = false
					return
				}
				d.pictures = append(d.pictures, &picture{
					Picture:  Picture{Params: d.params, SPS: sps, PPS: pps, Header: h, Intra: true},
					recovery: recovery, timing: timing,
				})
				recovery, timing = -1, nil
			}
			p := d.pictures[len(d.pictures)-1]
			if len(p.Slices) == min(maxSlices, sps.pictureMbs(h)) {
				fail(fmt.Errorf("%w: a picture of more than %d slices", ErrData, len(p.Slices)))
				return
			}
			p.Slices, p.Headers = append(p.Slices, nal), append(p.Headers, h)
			p.Intra = p.Intra && (h.SliceType == SliceI || h.SliceType == SliceSI)
			prev, open = h, true
		case nalPartitionA, nalPartitionA + 1, nalPartitionC:
			fail(fmt.Errorf("%w: data partitioning", ErrUnsupported))
		case nalSPS, nalPPS:
			fail(d.parameters(nal))
			open = false
		case nalSEI:
			if len(d.pictures) == 0 || !open {
				r, t := messages(nal)
				recovery = max(recovery, r)
				if t != nil {
					timing = t
				}
			}
		case nalEndOfSeq, nalEndStream:
			open = false
		}
	}))
	return err
}

// Drain returns the frames that are left, in the order to show them. After it
// the stream begins anew.
func (d *Decoder) Drain() []Output {
	d.buf.endFrame()
	d.buf.showAll()
	show := d.buf.show
	d.Reset()
	return show
}

// Reset forgets all pictures. The next packet should be one that can be
// decoded without others.
func (d *Decoder) Reset() {
	d.buf = dpb{fresh: true, next: d.buf.next}
	d.scan = scanState{}
}
