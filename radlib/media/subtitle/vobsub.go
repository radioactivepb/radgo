package subtitle

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// vobsub is the setup of a track of DVD subtitle pictures.
type vobsub struct {
	width, height int
	palette       [16][3]byte
}

// newVobSub takes the setup from the track: the lines of an .idx file, as
// Matroska stores them, or the 16 YCbCr colors that MP4 has.
func newVobSub(t media.Track) *vobsub {
	v := &vobsub{width: t.Width, height: t.Height}
	for i := range v.palette {
		g := byte(i * 17)
		v.palette[i] = [3]byte{g, g, g}
	}
	if p := t.CodecPrivate; len(p) == 64 && p[0] == 0 {
		for i := range v.palette {
			r, g, b := yuv(p[4*i+1], p[4*i+3], p[4*i+2], false)
			v.palette[i] = [3]byte{r, g, b}
		}
	} else {
		for line := range strings.Lines(string(p)) {
			v.setting(line)
		}
	}
	if v.width <= 0 || v.height <= 0 || v.width > maxSide || v.height > maxSide {
		v.width, v.height = 720, 576
	}
	return v
}

// setting reads a "size:" or "palette:" line of an .idx file.
func (v *vobsub) setting(line string) {
	name, value, _ := strings.Cut(strings.TrimSpace(line), ":")
	value = strings.TrimSpace(value)
	switch name {
	case "size":
		w, h, ok := strings.Cut(value, "x")
		a, err1 := strconv.Atoi(strings.TrimSpace(w))
		b, err2 := strconv.Atoi(strings.TrimSpace(h))
		if ok && err1 == nil && err2 == nil && a > 0 && b > 0 && a <= maxSide && b <= maxSide {
			v.width, v.height = a, b
		}
	case "palette":
		for i, c := range strings.SplitN(value, ",", 17) {
			n, err := strconv.ParseUint(strings.TrimSpace(c), 16, 32)
			if i < 16 && err == nil {
				v.palette[i] = [3]byte{byte(n >> 16), byte(n >> 8), byte(n)}
			}
		}
	}
}

// spuDelay is the unit of the times in a subpicture's commands.
const spuDelay = 1024 * time.Second / 90000

// decode reads one subpicture unit: two sizes, a picture of 2 bit pixels
// and the commands that show it. ok is false for a unit that shows nothing.
func (v *vobsub) decode(b []byte, at time.Duration) (s Screen, ok bool, err error) {
	bad := func(what string) (Screen, bool, error) {
		return Screen{}, false, fmt.Errorf("%w: VobSub %s", ErrFormat, what)
	}
	if len(b) < 4 {
		return bad("unit")
	}
	if n := int(binary.BigEndian.Uint16(b)); n >= 4 && n < len(b) {
		b = b[:n]
	}
	var (
		colors, alphas [4]byte
		area           image.Rectangle
		fields         [2]int
		haveStart      bool
		forced         bool
		start, end     time.Duration
	)
	next := int(binary.BigEndian.Uint16(b[2:]))
	for seen := 0; seen < 64; seen++ {
		if next < 4 || next+4 > len(b) {
			return bad("command table")
		}
		here := next
		delay := time.Duration(binary.BigEndian.Uint16(b[here:])) * spuDelay
		next = int(binary.BigEndian.Uint16(b[here+2:]))
		c := b[here+4:]
	commands:
		for len(c) > 0 {
			cmd := c[0]
			c = c[1:]
			size := [...]int{0, 0, 0, 2, 2, 6, 4}
			if int(cmd) < len(size) && len(c) < size[cmd] {
				return bad("command")
			}
			switch cmd {
			case 0x00, 0x01:
				if !haveStart {
					haveStart, start, forced = true, delay, cmd == 0
				}
			case 0x02:
				end = delay
			case 0x03:
				colors = [4]byte{c[1] & 15, c[1] >> 4, c[0] & 15, c[0] >> 4}
			case 0x04:
				alphas = [4]byte{c[1] & 15, c[1] >> 4, c[0] & 15, c[0] >> 4}
			case 0x05:
				x1, x2 := int(c[0])<<4|int(c[1]>>4), int(c[1]&15)<<8|int(c[2])
				y1, y2 := int(c[3])<<4|int(c[4]>>4), int(c[4]&15)<<8|int(c[5])
				area = image.Rect(x1, y1, x2+1, y2+1)
				if x2 < x1 || y2 < y1 {
					area = image.Rectangle{}
				}
			case 0x06:
				fields = [2]int{int(binary.BigEndian.Uint16(c)), int(binary.BigEndian.Uint16(c[2:]))}
			case 0x07: // changes of color partway, which are left out
				if len(c) < 2 {
					return bad("command")
				}
				c = c[min(len(c), max(2, int(binary.BigEndian.Uint16(c)))):]
				continue
			default:
				break commands
			}
			c = c[size[cmd]:]
		}
		if next <= here {
			break
		}
	}
	if !haveStart {
		return Screen{}, false, nil
	}
	if area.Empty() || area.Dx() > maxSide || area.Dy() > maxSide || area.Dx()*area.Dy() > maxPixels ||
		fields[0] < 4 || fields[0] >= len(b) || fields[1] < 4 || fields[1] >= len(b) {
		return bad("picture")
	}
	var shades [4][4]byte
	for i := range shades {
		if alphas[i] != 0 {
			c := v.palette[colors[i]]
			shades[i] = [4]byte{c[0], c[1], c[2], alphas[i] * 17}
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
	// The lines of the two fields are stored apart.
	for field, off := range fields {
		spuField(img, field, b[off:], &shades)
	}
	s = Screen{Start: at + start, Width: v.width, Height: v.height, Pictures: []Picture{{X: area.Min.X, Y: area.Min.Y, Image: img, Forced: forced}}}
	if end > start {
		s.End = at + end
	}
	return s, true, nil
}

// spuField draws every other line, from line first: runs of one of 4 shades,
// in codes of 1 to 4 nibbles, each line beginning at a whole byte.
func spuField(img *image.NRGBA, first int, b []byte, shades *[4][4]byte) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	pos := 0 // in nibbles
	nibble := func() int {
		if pos/2 >= len(b) {
			pos++
			return 0
		}
		v := b[pos/2]
		if pos%2 == 0 {
			v >>= 4
		}
		pos++
		return int(v & 15)
	}
	for y := first; y < h && pos/2 < len(b); y += 2 {
		for x := 0; x < w; {
			code := nibble()
			for limit := 4; code < limit && limit <= 64; limit <<= 2 {
				code = code<<4 | nibble()
			}
			n := code >> 2
			if n == 0 || n > w-x {
				n = w - x
			}
			if c := shades[code&3]; c[3] != 0 {
				row := img.Pix[y*img.Stride+x*4:][:n*4]
				for i := 0; i < len(row); i += 4 {
					copy(row[i:], c[:])
				}
			}
			x += n
		}
		pos += pos % 2
	}
}

// Limits of VobSub files.
const (
	maxIndex   = 8 << 20
	maxEntries = 100000
)

// VobSub is a pair of .idx and .sub files.
//
// Experimental: new in 1.3.
type VobSub struct {
	// Streams are the languages in the files.
	Streams []VobSubStream

	setup   vobsub
	sub     io.ReaderAt
	entries [][]vobEntry
}

// VobSubStream is one language of a VobSub.
//
// Experimental: new in 1.3.
type VobSubStream struct {
	Language string // as the .idx names it, such as "en"
	// Times are when each of its Screens begins.
	Times []time.Duration

	index int // the substream in the .sub file
}

type vobEntry struct{ pos int64 }

// OpenVobSub reads the .idx file and returns what it lists of the .sub file,
// which is read as Screens are asked for.
//
// Experimental: new in 1.3.
func OpenVobSub(idx io.Reader, sub io.ReaderAt) (*VobSub, error) {
	v := &VobSub{sub: sub}
	v.setup = *newVobSub(media.Track{})
	lim := &io.LimitedReader{R: idx, N: maxIndex + 1}
	sc := bufio.NewScanner(lim)
	var delay time.Duration
	total := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		name, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch name {
		case "size", "palette":
			v.setup.setting(line)
		case "id":
			lang, rest, _ := strings.Cut(value, ",")
			_, n, _ := strings.Cut(rest, ":")
			index, err := strconv.Atoi(strings.TrimSpace(n))
			if err != nil || index < 0 || index > 31 || len(v.Streams) >= 32 {
				return nil, fmt.Errorf("%w: VobSub id line", ErrFormat)
			}
			v.Streams = append(v.Streams, VobSubStream{Language: strings.TrimSpace(lang), index: index})
			v.entries = append(v.entries, nil)
			delay = 0
		case "delay":
			d, ok := idxTime(value)
			if !ok {
				return nil, fmt.Errorf("%w: VobSub delay", ErrFormat)
			}
			delay += d
		case "timestamp":
			stamp, rest, _ := strings.Cut(value, ",")
			_, hexPos, _ := strings.Cut(rest, ":")
			at, ok := idxTime(stamp)
			pos, err := strconv.ParseInt(strings.TrimSpace(hexPos), 16, 64)
			if !ok || err != nil || pos < 0 || len(v.Streams) == 0 {
				return nil, fmt.Errorf("%w: VobSub timestamp line", ErrFormat)
			}
			if total++; total > maxEntries {
				return nil, fmt.Errorf("%w: VobSub entries", ErrTooLarge)
			}
			i := len(v.Streams) - 1
			v.Streams[i].Times = append(v.Streams[i].Times, at+delay)
			v.entries[i] = append(v.entries[i], vobEntry{pos})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("subtitle: %w", err)
	}
	if lim.N <= 0 {
		return nil, fmt.Errorf("%w: an .idx file over %d bytes", ErrTooLarge, maxIndex)
	}
	if len(v.Streams) == 0 {
		return nil, fmt.Errorf("%w: no subtitles in the .idx file", ErrFormat)
	}
	return v, nil
}

// idxTime reads [-]hh:mm:ss:mmm.
func idxTime(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	neg := strings.HasPrefix(s, "-")
	parts := strings.Split(strings.TrimPrefix(s, "-"), ":")
	if len(parts) != 4 {
		return 0, false
	}
	var n [4]uint64
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 10, 20)
		if err != nil {
			return 0, false
		}
		n[i] = v
	}
	d := time.Duration(n[0])*time.Hour + time.Duration(n[1])*time.Minute + time.Duration(n[2])*time.Second + time.Duration(n[3])*time.Millisecond
	if n[0] > math.MaxInt32 {
		return 0, false
	}
	if neg {
		d = -d
	}
	return d, true
}

// Screen reads the i-th subtitle of Streams[stream]. Where its commands say
// no end, it lasts until the next one.
func (v *VobSub) Screen(stream, i int) (Screen, error) {
	if stream < 0 || stream >= len(v.Streams) || i < 0 || i >= len(v.entries[stream]) {
		return Screen{}, fmt.Errorf("subtitle: no VobSub entry %d of stream %d", i, stream)
	}
	unit, err := v.unit(v.entries[stream][i].pos, v.Streams[stream].index)
	if err != nil {
		return Screen{}, err
	}
	at := v.Streams[stream].Times[i]
	s, ok, err := v.setup.decode(unit, at)
	if err != nil {
		return Screen{}, err
	}
	if !ok {
		s = Screen{Start: at, Width: v.setup.width, Height: v.setup.height}
	}
	if s.End == 0 && i+1 < len(v.entries[stream]) {
		s.End = v.Streams[stream].Times[i+1]
	}
	return s, nil
}

// unit gathers one subpicture unit from the .sub file, an MPEG program
// stream, beginning at pos: it is cut into packets of the private stream,
// whose first byte names the substream.
func (v *VobSub) unit(pos int64, index int) ([]byte, error) {
	r := bufio.NewReaderSize(io.NewSectionReader(v.sub, pos, math.MaxInt64-pos), 4<<10)
	bad := fmt.Errorf("%w: the .sub file", ErrFormat)
	var unit []byte
	for range 1 << 10 {
		var h [6]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, bad
		}
		if h[0] != 0 || h[1] != 0 || h[2] != 1 {
			return nil, bad
		}
		if h[3] == 0xba { // a pack header: 14 bytes and stuffing, or MPEG-1's 12
			n := 12 - 6
			if h[4]&0xc0 == 0x40 {
				rest, err := r.Peek(8)
				if err != nil {
					return nil, bad
				}
				n = 8 + int(rest[7]&7)
			}
			if _, err := r.Discard(n); err != nil {
				return nil, bad
			}
			continue
		}
		body := make([]byte, binary.BigEndian.Uint16(h[4:]))
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, bad
		}
		if h[3] != 0xbd || len(body) < 3 {
			continue
		}
		at := 3 + int(body[2])
		if at >= len(body) || int(body[at]) != 0x20+index {
			continue
		}
		unit = append(unit, body[at+1:]...)
		if len(unit) >= 2 && len(unit) >= int(binary.BigEndian.Uint16(unit)) {
			return unit, nil
		}
	}
	return nil, bad
}
