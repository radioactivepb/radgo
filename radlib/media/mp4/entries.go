package mp4

import (
	"encoding/binary"
	"errors"
	"math"
	mbits "math/bits"

	"git.radon.win/radon/radgo/radlib/media"
)

// parseStsd fills codec fields of t from the first sample entry.
func parseStsd(t *media.Track, p []byte) error {
	r := bits{b: p}
	r.fullBox()
	if r.u32() == 0 || r.err {
		return ErrFormat
	}
	es, err := children(p[8:])
	if err != nil && len(es) == 0 {
		return err
	}
	if len(es) == 0 {
		return ErrFormat
	}
	e := es[0]
	format := e.typ
	body := e.data
	switch t.Kind {
	case media.KindVideo:
		if len(body) < 78 {
			return ErrFormat
		}
		t.Width = int(binary.BigEndian.Uint16(body[24:]))
		t.Height = int(binary.BigEndian.Uint16(body[26:]))
		body = body[78:]
	case media.KindAudio:
		if len(body) < 28 {
			return ErrFormat
		}
		ver := binary.BigEndian.Uint16(body[8:])
		t.Channels = int(binary.BigEndian.Uint16(body[16:]))
		t.PCM.BitsPerSample = int(binary.BigEndian.Uint16(body[18:]))
		t.SampleRate = int(binary.BigEndian.Uint32(body[24:]) >> 16)
		switch ver {
		case 1:
			if len(body) < 44 {
				return ErrFormat
			}
			body = body[44:]
		case 2:
			if len(body) < 64 {
				return ErrFormat
			}
			t.SampleRate = int(float64frombits(binary.BigEndian.Uint64(body[32:])) + 0.5)
			t.Channels = int(binary.BigEndian.Uint32(body[40:]))
			body = body[64:]
		default:
			body = body[28:]
		}
	case media.KindSubtitle:
		if len(body) < 8 {
			return ErrFormat
		}
		body = body[8:]
	default:
		t.Codec = format
		return nil
	}
	cs, _ := children(body)
	if format == "encv" || format == "enca" {
		t.Codec = "encrypted"
		return nil
	}
	switch format {
	case "c608":
		t.Codec = media.CodecCEA608
	case "c708":
		t.Codec = media.CodecCEA708
	case "avc1", "avc3":
		t.Codec = media.CodecH264
		t.CodecPrivate = find(cs, "avcC")
	case "hvc1", "hev1":
		t.Codec = media.CodecH265
		t.CodecPrivate = find(cs, "hvcC")
	case "av01":
		t.Codec = media.CodecAV1
		t.CodecPrivate = find(cs, "av1C")
	case "vp08", "vp09":
		t.Codec = media.CodecVP8
		if format == "vp09" {
			t.Codec = media.CodecVP9
		}
		t.CodecPrivate = find(cs, "vpcC")
		if v := t.CodecPrivate; len(v) >= 7 {
			t.Color.BitDepth = int(v[6] >> 4)
			t.Color.FullRange = v[6]&1 != 0
			if len(v) >= 10 {
				t.Color.Primaries, t.Color.Transfer, t.Color.Matrix = int(v[7]), int(v[8]), int(v[9])
			}
		}
	case "mp4a":
		esds := find(cs, "esds")
		if esds == nil {
			// QuickTime puts it inside a wave box.
			ws, _ := children(find(cs, "wave"))
			esds = find(ws, "esds")
		}
		oti, dsi := parseEsds(esds)
		switch oti {
		case 0x40, 0x66, 0x67, 0x68:
			t.Codec = media.CodecAAC
			t.CodecPrivate = dsi
			if rate, ch, _, ok := aacInfo(dsi); ok {
				t.SampleRate = rate
				if ch > 0 {
					t.Channels = ch
				}
			}
		case 0x69, 0x6b:
			t.Codec = media.CodecMP3
		case 0xa9:
			t.Codec = media.CodecDTS
		case 0xad:
			t.Codec = media.CodecOpus
		default:
			t.Codec = "mp4a"
		}
	case "mp4v":
		t.Codec = format
		switch oti, dsi := parseEsds(find(cs, "esds")); {
		case oti == 0x20:
			t.Codec, t.CodecPrivate = media.CodecMPEG4, dsi
		case oti >= 0x60 && oti <= 0x65:
			t.Codec, t.CodecPrivate = media.CodecMPEG2, dsi
		case oti == 0x6a:
			t.Codec, t.CodecPrivate = media.CodecMPEG1, dsi
		case oti == 0x6c:
			t.Codec = media.CodecMJPEG
		}
	case "jpeg", "mjpa", "mjpb", "dmb1", "AVDJ", "AVRn":
		t.Codec = media.CodecMJPEG
		if f := find(cs, "fiel"); len(f) == 2 {
			t.CodecPrivate = f
		}
	case ".mp3":
		t.Codec = media.CodecMP3
	case "Opus":
		t.Codec = media.CodecOpus
		head, pre := opusHead(find(cs, "dOps"))
		t.CodecPrivate = head
		t.CodecDelay = pre
		t.SeekPreroll = 80000000
		t.SampleRate = 48000
	case "fLaC":
		t.Codec = media.CodecFLAC
		if d := find(cs, "dfLa"); len(d) > 4 {
			t.CodecPrivate = append([]byte("fLaC"), d[4:]...)
		}
	case "alac":
		t.Codec = media.CodecALAC
		c := find(cs, "alac")
		if c == nil {
			// QuickTime puts it inside a wave box.
			ws, _ := children(find(cs, "wave"))
			c = find(ws, "alac")
		}
		if len(c) >= 4+24 {
			t.CodecPrivate = append([]byte(nil), c[4:4+24]...)
			// The sample entry has no room for high rates and some depths.
			if n := int(c[4+9]); n > 0 {
				t.Channels = n
			}
			if n := binary.BigEndian.Uint32(c[4+20:]); n > 0 && n <= math.MaxInt32 {
				t.SampleRate = int(n)
			}
			t.PCM.BitsPerSample = int(c[4+5])
		}
	case "raw ", "NONE", "twos", "sowt", "in24", "in32", "fl32", "fl64", "lpcm", "ipcm", "fpcm":
		if t.Kind != media.KindAudio || !pcmEntry(t, format, e.data, cs) {
			t.Codec = format
		}
	case "mp4s":
		// Subpictures of DVDs, as Nero and ffmpeg store them.
		t.Codec = format
		if oti, dsi := parseEsds(find(cs, "esds")); oti == 0xe0 {
			t.Codec, t.CodecPrivate = media.CodecVobSub, dsi
		}
	case "wvtt":
		t.Codec = media.CodecWebVTT
		t.CodecPrivate = find(cs, "vttC")
	case "tx3g", "text":
		// Timed text and QuickTime text: every sample starts with the
		// length of its text. CodecPrivate is the whole sample entry.
		t.Codec = media.CodecText
		entry := binary.BigEndian.AppendUint32(make([]byte, 0, 8+len(e.data)), uint32(8+len(e.data)))
		t.CodecPrivate = append(append(entry, format...), e.data...)
		// The display flags: every sample is a forced subtitle.
		if format == "tx3g" && len(e.data) >= 12 && e.data[8]&0x80 != 0 {
			t.Forced = true
		}
	case "ac-3":
		t.Codec = media.CodecAC3
		t.CodecPrivate = find(cs, "dac3")
	case "ec-3":
		t.Codec = media.CodecEAC3
		t.CodecPrivate = find(cs, "dec3")
	case "dtsc", "dtsh", "dtsl", "dtse", "dtsx":
		t.Codec = media.CodecDTS
	case "ms\x00\x02", "ms\x00\x11":
		// ADPCM as WAVE files have it, with their fmt chunk in the wave box.
		t.Codec = format
		ws, _ := children(find(cs, "wave"))
		if f := find(ws, format); len(f) >= 18 && len(f) <= 2048 {
			t.CodecPrivate = append([]byte(nil), f...)
		}
	default:
		t.Codec = format
	}
	if c := find(cs, "colr"); len(c) >= 11 && string(c[:4]) == "nclx" {
		t.Color.Primaries = int(binary.BigEndian.Uint16(c[4:]))
		t.Color.Transfer = int(binary.BigEndian.Uint16(c[6:]))
		t.Color.Matrix = int(binary.BigEndian.Uint16(c[8:]))
		t.Color.FullRange = c[10]&0x80 != 0
	}
	if pa := find(cs, "pasp"); len(pa) >= 8 && t.Width > 0 {
		h := int64(binary.BigEndian.Uint32(pa))
		v := int64(binary.BigEndian.Uint32(pa[4:]))
		if h > 0 && v > 0 && h != v {
			// Width is at most 65535 and h below 2^32, so the product
			// fits an int64; the result is clamped to what an int holds
			// on 32-bit platforms, and kept at least 1 since 0 means
			// "same as Width".
			t.DisplayWidth = int(min(max(int64(t.Width)*h/v, 1), math.MaxInt32))
			t.DisplayHeight = t.Height
		}
	}
	return nil
}

func float64frombits(u uint64) float64 {
	return math.Float64frombits(u)
}

// descriptor reads an MPEG-4 descriptor tag and length.
func descriptor(r *bits) (tag uint8, n int) {
	tag = r.u8()
	for i := 0; i < 4; i++ {
		b := r.u8()
		n = n<<7 | int(b&0x7f)
		if b&0x80 == 0 {
			break
		}
	}
	return tag, n
}

// parseEsds returns the objectTypeIndication and DecoderSpecificInfo.
func parseEsds(p []byte) (oti uint8, dsi []byte) {
	if len(p) < 4 {
		return 0, nil
	}
	r := bits{b: p[4:]}
	tag, _ := descriptor(&r)
	if tag != 3 {
		return 0, nil
	}
	r.u16()
	fl := r.u8()
	if fl&0x80 != 0 {
		r.u16()
	}
	if fl&0x40 != 0 {
		r.skip(int(r.u8()))
	}
	if fl&0x20 != 0 {
		r.u16()
	}
	tag, _ = descriptor(&r)
	if tag != 4 || r.err {
		return 0, nil
	}
	oti = r.u8()
	r.skip(12)
	tag, n := descriptor(&r)
	if tag == 5 && !r.err {
		dsi = append([]byte(nil), r.bytes(min(n, r.left()))...)
	}
	return oti, dsi
}

// aacInfo reads the sample rate and channel count from an
// AudioSpecificConfig, using the SBR extension rate when signalled. The
// channel count is 0 when the channelConfiguration does not give one.
func aacInfo(asc []byte) (rate, ch int, sbr, ok bool) {
	if len(asc) < 2 {
		return 0, 0, false, false
	}
	br := bitReader{b: asc}
	rates := []int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}
	readRate := func() int {
		i := br.read(4)
		if i == 15 {
			return br.read(24)
		}
		if i < len(rates) {
			return rates[i]
		}
		return 0
	}
	ot := br.read(5)
	if ot == 31 {
		ot = 32 + br.read(6)
	}
	rate = readRate()
	ch = aacChannels(br.read(4))
	if ot == 5 || ot == 29 {
		rate, sbr = readRate(), true // explicit SBR: extension sampling frequency
	}
	ok = rate > 0 && !br.err
	// Or SBR stated after the rest, where older decoders overlook it.
	if ok && ot == 2 && ch > 0 {
		br.read(1)
		if br.read(1) == 1 {
			br.read(14)
		}
		br.read(1)
		if br.read(11) == 0x2b7 && br.read(5) == 5 && br.read(1) == 1 {
			if r := readRate(); r > 0 && !br.err {
				rate, sbr = r, true
			}
		}
	}
	return rate, ch, sbr, ok
}

// aacChannels returns the channel count of an AAC channelConfiguration
// (ISO/IEC 14496-3 table 1.19), or 0 for 0 (layout in a program config
// element) and reserved values. It is not the configuration number: 7
// is 7.1, eight channels.
func aacChannels(config int) int {
	switch config {
	case 1, 2, 3, 4, 5, 6:
		return config
	case 7, 12, 14:
		return 8
	case 11:
		return 7
	case 13:
		return 24
	}
	return 0
}

type bitReader struct {
	b   []byte
	pos int
	err bool
}

func (r *bitReader) read(n int) int {
	v := 0
	for i := 0; i < n; i++ {
		if r.pos>>3 >= len(r.b) {
			r.err = true
			return v << (n - i)
		}
		v = v<<1 | int(r.b[r.pos>>3]>>(7-r.pos&7))&1
		r.pos++
	}
	return v
}

// opusHead converts a dOps box to an OpusHead packet.
func opusHead(d []byte) ([]byte, int64) {
	if len(d) < 11 {
		return nil, 0
	}
	ch := d[1]
	pre := binary.BigEndian.Uint16(d[2:])
	h := []byte("OpusHead")
	h = append(h, 1, ch)
	h = binary.LittleEndian.AppendUint16(h, pre)
	h = binary.LittleEndian.AppendUint32(h, binary.BigEndian.Uint32(d[4:]))
	h = binary.LittleEndian.AppendUint16(h, binary.BigEndian.Uint16(d[8:]))
	h = append(h, d[10])
	if d[10] != 0 {
		if len(d) < 13+int(ch) {
			return nil, 0
		}
		h = append(h, d[11:13+int(ch)]...)
	}
	return h, int64(pre)
}

// dOps converts an OpusHead packet to a dOps payload.
func dOps(h []byte) ([]byte, error) {
	if len(h) < 19 || string(h[:8]) != "OpusHead" {
		return nil, errors.New("mp4: Opus CodecPrivate must be an OpusHead")
	}
	d := []byte{0, h[9]}
	d = binary.BigEndian.AppendUint16(d, binary.LittleEndian.Uint16(h[10:]))
	d = binary.BigEndian.AppendUint32(d, binary.LittleEndian.Uint32(h[12:]))
	d = binary.BigEndian.AppendUint16(d, binary.LittleEndian.Uint16(h[16:]))
	d = append(d, h[18])
	if h[18] != 0 {
		if len(h) < 21+int(h[9]) {
			return nil, errors.New("mp4: truncated OpusHead")
		}
		d = append(d, h[19:21+int(h[9])]...)
	}
	return d, nil
}

// writeStsd writes the sample description for a track.
func writeStsd(w *buf, t media.Track) error {
	var err error
	w.full("stsd", 0, 0, func(w *buf) {
		w.u32(1)
		switch t.Kind {
		case media.KindVideo:
			typ := map[string]string{media.CodecH264: "avc1", media.CodecH265: "hvc1", media.CodecAV1: "av01", media.CodecVP8: "vp08", media.CodecVP9: "vp09"}[t.Codec]
			if typ == "" {
				err = errors.New("mp4: no sample entry for video codec " + t.Codec)
				return
			}
			w.box(typ, func(w *buf) {
				w.zeros(6)
				w.u16(1)
				w.zeros(16)
				w.u16(uint16(t.Width))
				w.u16(uint16(t.Height))
				w.u32(0x00480000)
				w.u32(0x00480000)
				w.u32(0)
				w.u16(1)
				w.zeros(32)
				w.u16(0x18)
				w.u16(0xffff)
				switch t.Codec {
				case media.CodecH264:
					w.box("avcC", func(w *buf) { w.raw(t.CodecPrivate) })
				case media.CodecH265:
					w.box("hvcC", func(w *buf) { w.raw(t.CodecPrivate) })
				case media.CodecAV1:
					w.box("av1C", func(w *buf) { w.raw(t.CodecPrivate) })
				case media.CodecVP8, media.CodecVP9:
					w.box("vpcC", func(w *buf) { w.raw(vpcC(t)) })
				}
				c := t.Color
				if c.Primaries != 0 || c.Transfer != 0 || c.Matrix != 0 {
					w.box("colr", func(w *buf) {
						w.str("nclx")
						w.u16(uint16(c.Primaries))
						w.u16(uint16(c.Transfer))
						w.u16(uint16(c.Matrix))
						if c.FullRange {
							w.u8(0x80)
						} else {
							w.u8(0)
						}
					})
				}
				if t.DisplayWidth > 0 && t.DisplayHeight > 0 && t.Width > 0 && t.Height > 0 {
					h, v := paspRatio(t.DisplayWidth, t.DisplayHeight, t.Width, t.Height)
					w.box("pasp", func(w *buf) {
						w.u32(h)
						w.u32(v)
					})
				}
			})
		case media.KindAudio:
			typ := map[string]string{media.CodecAAC: "mp4a", media.CodecMP3: "mp4a", media.CodecOpus: "Opus", media.CodecFLAC: "fLaC", media.CodecALAC: "alac"}[t.Codec]
			if typ == "" {
				err = errors.New("mp4: no sample entry for audio codec " + t.Codec)
				return
			}
			var extra []byte
			depth := uint16(16)
			switch t.Codec {
			case media.CodecALAC:
				if len(t.CodecPrivate) != 24 {
					err = errors.New("mp4: Apple Lossless CodecPrivate must have 24 bytes")
					return
				}
				depth = uint16(t.CodecPrivate[5])
			case media.CodecOpus:
				extra, err = dOps(t.CodecPrivate)
			case media.CodecFLAC:
				if len(t.CodecPrivate) < 8 || string(t.CodecPrivate[:4]) != "fLaC" {
					err = errors.New("mp4: FLAC CodecPrivate must start with fLaC")
				}
			}
			if err != nil {
				return
			}
			rate := t.SampleRate
			if t.Codec == media.CodecOpus {
				rate = 48000
			}
			w.box(typ, func(w *buf) {
				w.zeros(6)
				w.u16(1)
				w.zeros(8)
				w.u16(uint16(max(t.Channels, 1)))
				w.u16(depth)
				w.u32(0)
				if rate >= 1<<16 {
					w.u32(0)
				} else {
					w.u32(uint32(rate) << 16)
				}
				switch t.Codec {
				case media.CodecAAC, media.CodecMP3:
					oti := uint8(0x40)
					if t.Codec == media.CodecMP3 {
						oti = 0x6b
					}
					w.full("esds", 0, 0, func(w *buf) { w.raw(esds(oti, t.CodecPrivate)) })
				case media.CodecOpus:
					w.box("dOps", func(w *buf) { w.raw(extra) })
				case media.CodecALAC:
					w.full("alac", 0, 0, func(w *buf) { w.raw(t.CodecPrivate) })
				case media.CodecFLAC:
					w.full("dfLa", 0, 0, func(w *buf) { w.raw(t.CodecPrivate[4:]) })
				}
			})
		default:
			err = errors.New("mp4: unsupported track kind for codec " + t.Codec)
		}
	})
	return err
}

// vpcC returns the vpcC payload (with FullBox header) for a VP8/VP9
// track: CodecPrivate when it already is one, else a default record.
func vpcC(t media.Track) []byte {
	if p := t.CodecPrivate; len(p) >= 12 && p[0] == 1 {
		return p
	}
	bd := t.Color.BitDepth
	if bd == 0 {
		bd = 8
	}
	fr := byte(0)
	if t.Color.FullRange {
		fr = 1
	}
	pri, tr, mx := t.Color.Primaries, t.Color.Transfer, t.Color.Matrix
	if pri == 0 {
		pri, tr, mx = 2, 2, 2
	}
	// version 1, flags 0, profile 0, level 0 (unknown), bit depth,
	// 4:2:0 colocated, range, colour, no codec init data.
	return []byte{1, 0, 0, 0, 0, 0, byte(bd<<4 | 1<<1 | int(fr)), byte(pri), byte(tr), byte(mx), 0, 0}
}

func esds(oti uint8, dsi []byte) []byte {
	desc := func(tag uint8, body []byte) []byte {
		n := len(body)
		b := []byte{tag, 0x80 | byte(n>>21&0x7f), 0x80 | byte(n>>14&0x7f), 0x80 | byte(n>>7&0x7f), byte(n & 0x7f)}
		return append(b, body...)
	}
	var dc []byte
	dc = append(dc, oti, 0x15, 0, 0, 0)
	dc = binary.BigEndian.AppendUint32(dc, 0)
	dc = binary.BigEndian.AppendUint32(dc, 0)
	if len(dsi) > 0 {
		dc = append(dc, desc(5, dsi)...)
	}
	es := []byte{0, 1, 0}
	es = append(es, desc(4, dc)...)
	es = append(es, desc(6, []byte{2})...)
	return desc(3, es)
}

// paspRatio returns the pasp hSpacing:vSpacing for a picture of w x h
// pixels shown at dw x dh, all positive: (dw*h):(w*dh), reduced by their
// common factors and, if either term still does not fit 32 bits, shifted
// right until both do, keeping each at least 1. The products are formed
// in 128 bits, so no input truncates silently.
func paspRatio(dw, dh, w, h int) (hs, vs uint32) {
	a1, b1 := uint64(dw), uint64(w)
	a2, b2 := uint64(h), uint64(dh)
	reduce := func(a, b *uint64) {
		g := gcd(*a, *b)
		*a /= g
		*b /= g
	}
	reduce(&a1, &b1)
	reduce(&a2, &b2)
	reduce(&a1, &b2)
	reduce(&a2, &b1)
	nh, nl := mbits.Mul64(a1, a2)
	dh128, dl := mbits.Mul64(b1, b2)
	n := max(len128(nh, nl), len128(dh128, dl))
	if n > 32 {
		s := uint(n - 32)
		nl = shr128(nh, nl, s)
		dl = shr128(dh128, dl, s)
	}
	return uint32(max(nl, 1)), uint32(max(dl, 1))
}

func gcd(a, b uint64) uint64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// len128 is the bit length of the 128-bit value hi:lo.
func len128(hi, lo uint64) int {
	if hi != 0 {
		return 64 + mbits.Len64(hi)
	}
	return mbits.Len64(lo)
}

// shr128 returns the low 64 bits of hi:lo shifted right by s (s < 128).
func shr128(hi, lo uint64, s uint) uint64 {
	if s >= 64 {
		return hi >> (s - 64)
	}
	if s == 0 {
		return lo
	}
	return lo>>s | hi<<(64-s)
}
