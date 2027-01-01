package decode

// What the Media Foundation decoder of Windows does with bytes and numbers.
// It calls nothing of Windows, so that it is tested and fuzzed everywhere.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
	"git.radon.win/radon/radgo/radlib/video/internal/h265"
)

// mfMaxSize is the largest width and height that a decoder is asked for.
const mfMaxSize = 1 << 14

// mfStream is what has to be known of a track before its first packet.
type mfStream struct {
	// nal is the bytes of the length before each NAL unit of a sample, or 0
	// if the samples go to the decoder as they are.
	nal int
	// params are the parameter sets as Annex B, to go before key frames.
	params []byte
	hevc   bool
	// bits of a sample: 8 or 10.
	bits int
	// color and chroma are what the stream's own headers say, where the
	// decoder doesn't pass it on; zeros are unknown.
	color  media.ColorInfo
	chroma video.ChromaSite
}

// mfParse reads the CodecPrivate of a track. The error says why the decoders
// of Windows can't take the track.
func mfParse(t media.Track) (s mfStream, err error) {
	s.bits = 8
	if t.Color.BitDepth == 10 {
		s.bits = 10
	}
	p := t.CodecPrivate
	// chroma is the chroma_format_idc: 1 is 4:2:0, the only one that these
	// decoders give out.
	depth, chroma := s.bits, 1
	switch t.Codec {
	case media.CodecH264:
		s.bits, depth = 8, 8
		if len(p) == 0 || mfStartCode(p) {
			s.params = p // the samples are Annex B already
			break
		}
		var sps []byte
		if s.nal, s.params, sps, err = mfAVC(p); err != nil {
			return s, err
		}
		if c, d, ok := mfSPS(sps); ok {
			chroma, depth = c, d
		}
		if depth != 8 {
			return s, fmt.Errorf("H.264 of %d bits", depth)
		}
	case media.CodecH265:
		s.hevc = true
		if len(p) == 0 || mfStartCode(p) {
			s.params = p
			break
		}
		if s.nal, s.params, err = mfHEVC(p); err != nil {
			return s, err
		}
		chroma, depth = int(p[16]&3), int(p[17]&7)+8
		s.sequence(s.params)
	case media.CodecVP9:
		// MP4 has the box with its version and flags, Matroska a list of
		// pairs or nothing: the first key frame says it then.
		if len(p) >= 8 && p[0] == 1 && p[1] == 0 && p[2] == 0 && p[3] == 0 {
			depth = int(p[6] >> 4)
			if p[4] == 1 || p[4] == 3 {
				chroma = 3
			}
		}
	case media.CodecAV1:
		if len(p) >= 4 && p[0] == 0x81 {
			depth = 8
			if p[2]&0x40 != 0 {
				depth = 10
				if p[2]&0x20 != 0 {
					depth = 12
				}
			}
			switch {
			case p[2]&0x10 != 0:
				chroma = 0
			case p[2]&0x0c != 0x0c:
				chroma = 3
			}
			switch p[2] & 3 {
			case 1:
				s.chroma = video.ChromaLeft
			case 2:
				s.chroma = video.ChromaTopLeft
			}
		}
	default:
		return s, fmt.Errorf("codec %q", t.Codec)
	}
	if depth != 8 && depth != 10 {
		return s, fmt.Errorf("samples of %d bits", depth)
	}
	if chroma != 1 {
		return s, fmt.Errorf("video that is not 4:2:0")
	}
	s.bits = depth
	return s, nil
}

// sequence reads the colours from the last H.265 sequence parameter set in
// Annex B data, if there is one. HEVC Video Extensions don't pass on the
// matrix.
func (s *mfStream) sequence(data []byte) {
	const spsType = 33
	var sps []byte
	for len(data) > 0 {
		i := bytes.Index(data, mfStart[1:])
		if i < 0 {
			break
		}
		data = data[i+3:]
		if len(data) == 0 || data[0]>>1&63 != spsType {
			continue
		}
		n := bytes.Index(data, mfStart[1:])
		if n < 0 {
			n = len(data)
		}
		// The zero before the next start code belongs to it.
		sps = bytes.TrimRight(data[:n], "\x00")
	}
	if sps == nil || len(sps) > 1<<16 {
		return
	}
	p, err := h265.ParseSPS(sps)
	if err != nil || p.VUI == nil {
		return
	}
	v := p.VUI
	s.color = media.ColorInfo{}
	if v.ColourDescriptionPresentFlag {
		known := func(n uint8) int {
			if n == 2 { // unspecified
				return 0
			}
			return int(n)
		}
		s.color.Primaries, s.color.Transfer, s.color.Matrix = known(v.ColourPrimaries), known(v.TransferCharacteristics), known(v.MatrixCoeffs)
	}
	s.color.FullRange = v.VideoSignalTypePresentFlag && v.VideoFullRangeFlag
	if v.ChromaLocInfoPresentFlag {
		switch v.ChromaSampleLocTypeTopField {
		case 0:
			s.chroma = video.ChromaLeft
		case 1:
			s.chroma = video.ChromaCenter
		case 2:
			s.chroma = video.ChromaTopLeft
		}
	}
}

// mfStartCode reports whether p begins as an Annex B stream does.
func mfStartCode(p []byte) bool {
	return len(p) >= 3 && p[0] == 0 && p[1] == 0 && (p[2] == 1 || p[2] == 0 && len(p) >= 4 && p[3] == 1)
}

var mfStart = []byte{0, 0, 0, 1}

// mfSets appends n NAL units with a length of two bytes each to dst, as
// Annex B, and returns what follows them.
func mfSets(dst, p []byte, n int) (out, rest []byte, err error) {
	for range n {
		if len(p) < 2 || int(binary.BigEndian.Uint16(p)) > len(p)-2 {
			return nil, nil, fmt.Errorf("%w: a parameter set ends early", ErrData)
		}
		size := int(binary.BigEndian.Uint16(p))
		if size > 0 {
			dst = append(append(dst, mfStart...), p[2:2+size]...)
		}
		p = p[2+size:]
		if len(dst) > 1<<20 {
			return nil, nil, fmt.Errorf("%w: parameter sets of over 1 MiB", ErrData)
		}
	}
	return dst, p, nil
}

// mfAVC reads an AVCDecoderConfigurationRecord (ISO 14496-15, 5.3.3). sps is
// the first sequence parameter set, or nil.
func mfAVC(p []byte) (nal int, params, sps []byte, err error) {
	if len(p) < 7 || p[0] != 1 {
		return 0, nil, nil, fmt.Errorf("%w: bad avcC", ErrData)
	}
	nal = int(p[4]&3) + 1
	n := int(p[5] & 31)
	if n > 0 && len(p) >= 8 {
		if size := int(binary.BigEndian.Uint16(p[6:])); size <= len(p)-8 {
			sps = p[8 : 8+size]
		}
	}
	params, rest, err := mfSets(nil, p[6:], n)
	if err == nil && len(rest) < 1 {
		err = fmt.Errorf("%w: bad avcC", ErrData)
	}
	if err == nil {
		params, _, err = mfSets(params, rest[1:], int(rest[0]))
	}
	return nal, params, sps, err
}

// mfHEVC reads an HEVCDecoderConfigurationRecord (ISO 14496-15, 8.3.3).
func mfHEVC(p []byte) (nal int, params []byte, err error) {
	if len(p) < 23 {
		return 0, nil, fmt.Errorf("%w: bad hvcC", ErrData)
	}
	nal = int(p[21]&3) + 1
	arrays := int(p[22])
	rest := p[23:]
	for range arrays {
		if len(rest) < 3 {
			return 0, nil, fmt.Errorf("%w: bad hvcC", ErrData)
		}
		if params, rest, err = mfSets(params, rest[3:], int(binary.BigEndian.Uint16(rest[1:]))); err != nil {
			return 0, nil, err
		}
	}
	return nal, params, nil
}

// mfBits reads the bits of a NAL unit, without the bytes that keep start
// codes out of it.
type mfBits struct {
	p     []byte
	i     int // the next byte
	zeros int
	cache uint32
	n     int // bits left in cache
	bad   bool
}

func (b *mfBits) bit() uint32 {
	if b.n == 0 {
		if b.i < len(b.p) && b.zeros >= 2 && b.p[b.i] == 3 {
			b.i, b.zeros = b.i+1, 0
		}
		if b.i >= len(b.p) {
			b.bad = true
			return 0
		}
		c := b.p[b.i]
		b.i++
		if c == 0 {
			b.zeros++
		} else {
			b.zeros = 0
		}
		b.cache, b.n = uint32(c), 8
	}
	b.n--
	return b.cache >> b.n & 1
}

func (b *mfBits) bits(n int) (v uint32) {
	for range n {
		v = v<<1 | b.bit()
	}
	return v
}

// golomb reads an unsigned Exp-Golomb number.
func (b *mfBits) golomb() uint32 {
	n := 0
	for b.bit() == 0 {
		if n++; n > 31 || b.bad {
			b.bad = true
			return 0
		}
	}
	return 1<<n - 1 + b.bits(n)
}

// mfSPS returns the chroma format and the bits of a sample that an H.264
// sequence parameter set names (H.264, 7.3.2.1.1).
func mfSPS(p []byte) (chroma, depth int, ok bool) {
	if len(p) < 4 || p[0]&31 != 7 {
		return 0, 0, false
	}
	b := mfBits{p: p[1:]}
	profile := b.bits(8)
	b.bits(16) // constraints and level
	b.golomb() // seq_parameter_set_id
	chroma, depth = 1, 8
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		chroma = int(min(b.golomb(), 4))
		if chroma == 3 {
			b.bit()
		}
		luma := int(min(b.golomb(), 8))
		depth = 8 + max(luma, int(min(b.golomb(), 8)))
	}
	return chroma, depth, !b.bad
}

// mfVP9Header reads the bits of a sample and the colours from the header of a
// VP9 key frame (VP9 bitstream specification, 6.2).
func mfVP9Header(p []byte) (depth int, c media.ColorInfo, ok bool) {
	b := mfBits{p: p[:min(len(p), 16)], zeros: -1 << 30} // VP9 has no escapes
	if b.bits(2) != 2 {
		return 0, c, false
	}
	profile := b.bit()
	profile |= b.bit() << 1
	if profile == 3 {
		b.bit()
	}
	if b.bit() != 0 { // show_existing_frame
		return 0, c, false
	}
	key := b.bit() == 0
	b.bits(2) // show_frame, error_resilient_mode
	if !key || b.bits(24) != 0x498342 {
		return 0, c, false
	}
	depth = 8
	if profile >= 2 {
		depth = 10
		if b.bit() != 0 {
			depth = 12
		}
	}
	// The colour space names the matrix only: BT.601, BT.709, SMPTE 170,
	// SMPTE 240, BT.2020.
	space := b.bits(3)
	c.Matrix = [8]int{1: 6, 2: 1, 3: 6, 4: 7, 5: 9}[space]
	if space != 7 {
		c.FullRange = b.bit() != 0
	}
	return depth, c, !b.bad
}

// mfAnnexB appends a sample to dst with start codes where it has lengths. With
// params set they go first, but behind an access unit delimiter.
func mfAnnexB(dst, sample []byte, nal int, params []byte, hevc bool) ([]byte, error) {
	if nal == 0 {
		return append(append(dst, params...), sample...), nil
	}
	for len(sample) > 0 {
		if len(sample) < nal {
			return dst, fmt.Errorf("%w: a sample ends in the length of a NAL unit", ErrData)
		}
		var size uint64
		for _, c := range sample[:nal] {
			size = size<<8 | uint64(c)
		}
		sample = sample[nal:]
		if size > uint64(len(sample)) {
			return dst, fmt.Errorf("%w: a NAL unit of %d bytes, %d are there", ErrData, size, len(sample))
		}
		u := sample[:size]
		sample = sample[size:]
		if len(u) == 0 {
			continue
		}
		delimiter := u[0]&31 == 9
		if hevc {
			delimiter = u[0]>>1&63 == 35
		}
		if len(params) > 0 && !delimiter {
			dst, params = append(dst, params...), nil
		}
		dst = append(append(dst, mfStart...), u...)
	}
	return append(dst, params...), nil
}

// mfPacket is what the frame of a packet is given, since the decoder only
// carries a time through.
type mfPacket struct {
	time, duration time.Duration
	key, discard   bool
	scan           h264.Scan
}

// mfTimes is a table from the times that samples go in with to their packets.
type mfTimes struct {
	m map[int64]mfPacket
	// order has the times in the order they were added, the oldest at next
	// once it is full.
	order []int64
	next  int
}

// mfKept is how many packets are remembered: far more than a decoder holds.
const mfKept = 1024

// mfTicks is a time in the units of Media Foundation, 100 ns. It is shifted
// so that the times before a track's start aren't negative.
func mfTicks(t time.Duration) int64 {
	const shift = int64(time.Hour / 100)
	return min(max(int64(t/100)+shift, 0), 1<<61)
}

// add remembers p and returns the time its sample gets, which no other that
// is remembered has.
func (t *mfTimes) add(p mfPacket) int64 {
	if t.m == nil {
		t.m = make(map[int64]mfPacket, mfKept)
	}
	at := mfTicks(p.time)
	for {
		if _, ok := t.m[at]; !ok {
			break
		}
		at++
	}
	if len(t.order) < mfKept {
		t.order = append(t.order, at)
	} else {
		delete(t.m, t.order[t.next])
		t.order[t.next] = at
		t.next = (t.next + 1) % mfKept
	}
	t.m[at] = p
	return at
}

// get returns the packet of the sample with the time at. A time that no
// packet has is turned back into one.
func (t *mfTimes) get(at int64) mfPacket {
	if p, ok := t.m[at]; ok {
		return p
	}
	return mfPacket{time: time.Duration(min(max(at-mfTicks(0), -1<<55), 1<<55)) * 100}
}

func (t *mfTimes) clear() {
	clear(t.m)
	t.order, t.next = t.order[:0], 0
}

// mfSystemColor turns the colour attributes of a media type into the numbers
// of H.273.
func mfSystemColor(primaries, transfer, matrix, nominal uint32) media.ColorInfo {
	// MFVideoPrimaries, MFVideoTransferFunction, MFVideoTransferMatrix.
	toPrimaries := [...]int{2: 1, 3: 4, 4: 5, 5: 6, 6: 7, 7: 22, 8: 6, 9: 9, 10: 10, 11: 11}
	toTransfer := [...]int{1: 8, 4: 4, 5: 1, 6: 7, 7: 13, 8: 5, 9: 9, 10: 10, 11: 11, 12: 14, 13: 14, 15: 16, 16: 18, 18: 12, 19: 17}
	toMatrix := [...]int{1: 1, 2: 6, 3: 7, 4: 9, 5: 9}
	look := func(v uint32, table []int) int {
		if uint64(v) < uint64(len(table)) {
			return table[v]
		}
		return 0
	}
	// MFNominalRange: 1 is 0 to 255.
	return media.ColorInfo{
		Primaries: look(primaries, toPrimaries[:]),
		Transfer:  look(transfer, toTransfer[:]),
		Matrix:    look(matrix, toMatrix[:]),
		FullRange: nominal == 1,
	}
}

// mfColor puts together what the track, the stream and the system say about
// colours. What the track says wins, and the system comes last.
func mfColor(track, stream, system media.ColorInfo) media.ColorInfo {
	pick := func(a, b, c int) int {
		for _, v := range [...]int{a, b, c} {
			if v != 0 && v != 2 {
				return v
			}
		}
		return 0
	}
	c := media.ColorInfo{
		Primaries: pick(track.Primaries, stream.Primaries, system.Primaries),
		Transfer:  pick(track.Transfer, stream.Transfer, system.Transfer),
		Matrix:    pick(track.Matrix, stream.Matrix, system.Matrix),
	}
	// A container that describes colours says the range too.
	described := track.Primaries != 0 || track.Transfer != 0 || track.Matrix != 0
	c.FullRange = track.FullRange || !described && (stream.FullRange || system.FullRange)
	return c
}

// mfSiting turns the flags of MFVideoChromaSubsampling into a chroma site.
func mfSiting(v uint32) video.ChromaSite {
	const horizontally, vertically = 0x4, 0x2
	switch {
	case v&0x7 == 0:
		return video.ChromaUnknown
	case v&horizontally == 0:
		return video.ChromaCenter
	case v&vertically != 0:
		return video.ChromaTopLeft
	}
	return video.ChromaLeft
}

// mfLayout is how a decoder lays out its output.
type mfLayout struct {
	format video.Format // NV12 or P010
	// codedW x codedH is what is decoded, w x h at (x, y) what is shown.
	codedW, codedH int
	x, y, w, h     int
	stride         int             // of a plain buffer; negative if the rows go upwards
	parN, parD     int             // the shape of a pixel
	color          media.ColorInfo // what the system says
	chroma         video.ChromaSite
}

// crop sets what is shown, within what is decoded. Half chroma samples can't
// be expressed, so an odd corner is moved to an even one.
func (l *mfLayout) crop(x, y, w, h int) {
	if x < 0 || y < 0 || w <= 0 || h <= 0 || x > l.codedW || y > l.codedH || w > l.codedW-x || h > l.codedH-y {
		x, y, w, h = 0, 0, l.codedW, l.codedH
	}
	x, y = x&^1, y&^1
	l.x, l.y, l.w, l.h = x, y, w, h
}

// render returns the size the picture is meant to be shown at, or zeros for
// square pixels. The pixel shape of the track wins over the stream's.
func (l *mfLayout) render(t media.Track) (w, h int) {
	n, d := int64(l.parN), int64(l.parD)
	if t.DisplayWidth > 0 && t.DisplayHeight > 0 && t.Width > 0 && t.Height > 0 &&
		max(t.DisplayWidth, t.DisplayHeight, t.Width, t.Height) <= 1<<20 {
		n, d = int64(t.DisplayWidth)*int64(t.Height), int64(t.DisplayHeight)*int64(t.Width)
	}
	if n <= 0 || d <= 0 || n == d {
		return 0, 0
	}
	v := float64(l.w) * float64(n) / float64(d)
	if !(v >= 1 && v <= 1<<20) {
		return 0, 0
	}
	return int(v + 0.5), l.h
}

// mfPlanes is where the rows of a picture are in a buffer.
type mfPlanes struct {
	mem []byte
	// Row r of the shown luma is at y + r*pitch, of the chroma at
	// c + r*pitch, and each has rowY or rowC bytes.
	y, c, pitch int
	rowY, rowC  int
	rows, rowsC int
}

// planes finds the picture in mem, whose rows are pitch bytes apart and whose
// planes have height rows of luma. A negative pitch means that the rows of
// each plane go upwards.
func (l *mfLayout) planes(mem []byte, pitch, height int) (p mfPlanes, err error) {
	bps := l.format.SampleBytes()
	p = mfPlanes{mem: mem, pitch: pitch, rows: l.h, rowsC: (l.h + 1) / 2, rowY: l.w * bps, rowC: (l.w + 1) / 2 * 2 * bps}
	step := pitch
	if step < 0 {
		step = -step
	}
	bad := func() (mfPlanes, error) {
		return mfPlanes{}, fmt.Errorf("%w: a picture of %d x %d with rows %d bytes apart does not fit in %d bytes",
			ErrData, l.w, l.h, pitch, len(mem))
	}
	if l.w <= 0 || l.h <= 0 || height < l.y+l.h || height > 2*mfMaxSize || step > 16*mfMaxSize ||
		step < l.x*bps+p.rowY || step < (l.x/2)*2*bps+p.rowC {
		return bad()
	}
	luma, chroma := 0, step*height
	if pitch < 0 {
		luma, chroma = step*(height-1), chroma+step*((height+1)/2-1)
	}
	p.y = luma + l.y*pitch + l.x*bps
	p.c = chroma + l.y/2*pitch + l.x/2*2*bps
	for _, v := range [...]struct{ at, rows, row int }{{p.y, p.rows, p.rowY}, {p.c, p.rowsC, p.rowC}} {
		first, last := v.at, v.at+(v.rows-1)*pitch
		if min(first, last) < 0 || max(first, last) > len(mem)-v.row {
			return bad()
		}
	}
	return p, nil
}

// direct gives f the buffer's own memory, if its rows go downwards.
func (p *mfPlanes) direct(f *video.Frame) bool {
	if p.pitch <= 0 {
		return false
	}
	n := (p.rows-1)*p.pitch + p.rowY
	f.Planes[0], f.Stride[0] = p.mem[p.y:p.y+n:p.y+n], p.pitch
	n = (p.rowsC-1)*p.pitch + p.rowC
	f.Planes[1], f.Stride[1] = p.mem[p.c:p.c+n:p.c+n], p.pitch
	return true
}

// size is the bytes that a copy of the picture takes.
func (p *mfPlanes) size() int { return p.rows*p.rowY + p.rowsC*p.rowC }

// copyTo copies the picture into out, of size bytes, and gives it to f.
func (p *mfPlanes) copyTo(f *video.Frame, out []byte) {
	n := p.rows * p.rowY
	f.Planes[0], f.Stride[0] = out[:n:n], p.rowY
	f.Planes[1], f.Stride[1] = out[n:p.size():p.size()], p.rowC
	for r := range p.rows {
		copy(out[r*p.rowY:][:p.rowY], p.mem[p.y+r*p.pitch:])
	}
	for r := range p.rowsC {
		copy(out[n+r*p.rowC:][:p.rowC], p.mem[p.c+r*p.pitch:])
	}
}
