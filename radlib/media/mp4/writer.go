package mp4

import (
	"errors"
	"io"
	"sort"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// Writer multiplexes tracks into an MP4 file.
//
// Packet timestamps are in each track's Timescale (Track.Timescale; 0
// means the sample rate for audio and 90000 for video). An audio track is
// written with its sample rate as the timescale, whatever its Timescale,
// and its timestamps are rounded to it. Packets of one
// track must arrive in decode order. If a video track's packets carry
// only presentation times (DTS equal to PTS, as Matroska gives them)
// with reordering, decode times are rebuilt from the sorted presentation
// times. For audio, CodecDelay becomes an edit list that hides the
// encoder's priming samples.
type Writer struct {
	w  io.Writer
	ws io.WriteSeeker
	// Fragmented selects fragmented output (moov, then moof/mdat pairs).
	// It is forced when the destination is not an io.WriteSeeker. Set it
	// before the first packet.
	Fragmented bool
	// FragmentDuration is the length a fragment reaches before it is
	// cut at the next video key frame (any packet for audio-only files).
	// 0 or negative means one second.
	FragmentDuration time.Duration

	tracks  []*wtrack
	started bool
	closed  bool
	off     int64 // bytes written
	base    int64 // ws offset of the file start
	mdatAt  int64 // offset of the mdat header (progressive)
	seq     uint32
	fragT0  time.Duration
	fragHas bool
}

type wtrack struct {
	t       media.Track
	id      uint32
	in      int64 // the timescale of the packets (Track.Timescale)
	scale   int64 // the timescale in the file
	samples []wsample
	// fragmented: samples of the current fragment
	frag     []wsample
	fragDTS  int64 // decode time of the next fragment
	data     [][]byte
	firstPTS int64
	seenPTS  bool
	ctsShift int64
	lastDTS  int64
	totalDur int64
}

type wsample struct {
	off      int64
	size     uint32
	pts, dts int64
	dur      int64
	key      bool
}

// NewWriter returns a Writer for w.
func NewWriter(w io.Writer) *Writer {
	mw := &Writer{w: w}
	if ws, ok := w.(io.WriteSeeker); ok {
		if b, err := ws.Seek(0, io.SeekCurrent); err == nil {
			mw.ws, mw.base = ws, b
		}
	}
	return mw
}

// AddTrack adds a track and returns the ID packets must use. Codec
// setup data goes in CodecPrivate as media.Track describes (avcC, hvcC,
// av1C, AudioSpecificConfig, OpusHead, "fLaC" header). Opus tracks
// without one get an OpusHead built from Channels and CodecDelay.
func (w *Writer) AddTrack(t media.Track) (int, error) {
	if w.started {
		return 0, errors.New("mp4: AddTrack after the first packet")
	}
	if t.Kind == media.KindUnknown {
		switch t.Codec {
		case media.CodecAV1, media.CodecVP8, media.CodecVP9, media.CodecH264, media.CodecH265:
			t.Kind = media.KindVideo
		default:
			t.Kind = media.KindAudio
		}
	}
	if t.Codec == media.CodecOpus && len(t.CodecPrivate) < 19 {
		if t.Channels < 1 || t.Channels > 2 {
			return 0, errors.New("mp4: Opus with more than 2 channels needs an OpusHead")
		}
		if t.CodecDelay == 0 {
			t.CodecDelay = 312
		}
		h := []byte("OpusHead")
		h = append(h, 1, byte(t.Channels), byte(t.CodecDelay), byte(t.CodecDelay>>8), 0x80, 0xbb, 0, 0, 0, 0, 0)
		t.CodecPrivate = h
	}
	if t.Codec == media.CodecOpus {
		t.SampleRate = 48000
	}
	scale := t.Timescale
	if scale <= 0 {
		scale = 90000
		if t.Kind == media.KindAudio && t.SampleRate > 0 {
			scale = int64(t.SampleRate)
		}
	}
	in := scale
	if t.Kind == media.KindAudio && t.SampleRate > 0 {
		// Players count the priming samples that an edit list hides in
		// ticks of the timescale: ffmpeg skips all of a short file with
		// nanosecond ticks, as Matroska can have (#441).
		scale = int64(t.SampleRate)
	}
	var probe buf
	if err := writeStsd(&probe, t); err != nil {
		return 0, err
	}
	w.tracks = append(w.tracks, &wtrack{t: t, id: uint32(len(w.tracks) + 1), in: in, scale: scale})
	return len(w.tracks), nil
}

func (w *Writer) write(b []byte) error {
	n, err := w.w.Write(b)
	w.off += int64(n)
	return err
}

func (w *Writer) ftyp() []byte {
	var b buf
	b.box("ftyp", func(b *buf) {
		if w.Fragmented {
			b.str("iso6")
			b.u32(0)
			b.str("iso6")
			b.str("mp41")
		} else {
			b.str("isom")
			b.u32(0x200)
			b.str("isom")
			b.str("iso2")
			b.str("mp41")
		}
		for _, t := range w.tracks {
			switch t.t.Codec {
			case media.CodecH264:
				b.str("avc1")
			case media.CodecAV1:
				b.str("av01")
			case media.CodecOpus:
				b.str("Opus")
			}
		}
	})
	return b.b
}

func (w *Writer) start() error {
	w.started = true
	if w.ws == nil {
		w.Fragmented = true
	}
	if w.FragmentDuration <= 0 {
		w.FragmentDuration = time.Second
	}
	if err := w.write(w.ftyp()); err != nil {
		return err
	}
	if w.Fragmented {
		var b buf
		if err := w.moov(&b); err != nil {
			return err
		}
		return w.write(b.b)
	}
	w.mdatAt = w.off
	return w.write([]byte{0, 0, 0, 1, 'm', 'd', 'a', 't', 0, 0, 0, 0, 0, 0, 0, 16})
}

// ticks converts v from the packets' timescale to the file's, rounded to
// the nearest tick.
func (t *wtrack) ticks(v int64) int64 {
	if t.in == t.scale {
		return v
	}
	// In two parts, so that days in nanoseconds do not overflow.
	q, r := v/t.in, v%t.in
	if r < 0 {
		q, r = q-1, r+t.in
	}
	return q*t.scale + (r*t.scale+t.in/2)/t.in
}

// WritePacket adds a sample.
func (w *Writer) WritePacket(p media.Packet) error {
	if w.closed {
		return errors.New("mp4: write after Close")
	}
	if p.Track < 1 || p.Track > len(w.tracks) {
		return errors.New("mp4: unknown track")
	}
	if !w.started {
		if err := w.start(); err != nil {
			return err
		}
	}
	t := w.tracks[p.Track-1]
	if len(p.Data) > 1<<30 {
		return errors.New("mp4: sample too large")
	}
	s := wsample{size: uint32(len(p.Data)), pts: t.ticks(p.PTS), dts: t.ticks(p.DTS), key: p.Key || t.t.Kind != media.KindVideo}
	s.dur = t.ticks(p.DTS+p.Duration) - s.dts
	if w.Fragmented {
		now := media.ToDuration(p.PTS, t.in)
		if !w.fragHas {
			w.fragT0, w.fragHas = now, true
		}
		hasVideo := false
		for _, x := range w.tracks {
			hasVideo = hasVideo || x.t.Kind == media.KindVideo
		}
		cut := now-w.fragT0 >= w.FragmentDuration && (!hasVideo || t.t.Kind == media.KindVideo && p.Key)
		if cut && w.pendingSamples() > 0 {
			if err := w.flushFragment(); err != nil {
				return err
			}
			w.fragT0 = now
		}
		t.frag = append(t.frag, s)
		t.data = append(t.data, append([]byte(nil), p.Data...))
		return nil
	}
	s.off = w.off
	t.samples = append(t.samples, s)
	return w.write(p.Data)
}

func (w *Writer) pendingSamples() int {
	n := 0
	for _, t := range w.tracks {
		n += len(t.frag)
	}
	return n
}

// Flush ends the current fragment and writes it (fragmented output).
func (w *Writer) Flush() error {
	if !w.started {
		if err := w.start(); err != nil {
			return err
		}
	}
	if !w.Fragmented || w.pendingSamples() == 0 {
		return nil
	}
	w.fragHas = false
	return w.flushFragment()
}

// fixTimes rebuilds decode times and durations for a run of samples.
// next is the decode time following the previous run (or a minimum),
// and decode times are kept strictly increasing from it.
func fixTimes(s []wsample, video bool, next int64, haveNext bool) {
	if len(s) == 0 {
		return
	}
	reorder := false
	same := true
	for i := range s {
		if s[i].dts != s[i].pts {
			same = false
		}
		if i > 0 && s[i].pts < s[i-1].pts {
			reorder = true
		}
	}
	if video && same && reorder {
		pts := make([]int64, len(s))
		for i := range s {
			pts[i] = s[i].pts
		}
		sort.Slice(pts, func(i, j int) bool { return pts[i] < pts[j] })
		delay := int64(0)
		for i := range s {
			if d := pts[i] - s[i].pts; d > delay {
				delay = d
			}
		}
		for i := range s {
			s[i].dts = pts[i] - delay
		}
	}
	// Strictly increasing decode times: a sample that does not advance
	// is moved after its predecessor by the predecessor's duration.
	for i := range s {
		prev, ok := next, haveNext
		step := int64(1)
		if i > 0 {
			prev, ok = s[i-1].dts, true
			step = max(s[i-1].dur, 1)
		}
		if ok && s[i].dts <= prev && !(i == 0 && s[i].dts == prev) {
			s[i].dts = prev + step
		}
	}
	for i := range s {
		if i+1 < len(s) {
			s[i].dur = s[i+1].dts - s[i].dts
		} else if s[i].dur <= 0 && i > 0 {
			s[i].dur = s[i-1].dur
		}
	}
}

func (w *Writer) flushFragment() error {
	w.seq++
	var moof buf
	type fix struct {
		at int
		t  *wtrack
	}
	var fixes []fix
	moof.box("moof", func(b *buf) {
		b.full("mfhd", 0, 0, func(b *buf) { b.u32(w.seq) })
		for _, t := range w.tracks {
			if len(t.frag) == 0 {
				continue
			}
			fixTimes(t.frag, t.t.Kind == media.KindVideo, t.fragDTS, t.seenPTS)
			if !t.seenPTS {
				// Origin: the first decode time. Composition offsets are
				// shifted (signed, trun version 1) so the first shown
				// sample lands at time 0 without an edit list.
				t.seenPTS = true
				t.firstPTS = t.frag[0].dts
				minPTS := t.frag[0].pts
				for _, s := range t.frag {
					minPTS = min(minPTS, s.pts)
				}
				if t.t.Kind == media.KindVideo {
					t.ctsShift = minPTS - t.firstPTS
				}
			}
			b.box("traf", func(b *buf) {
				b.full("tfhd", 0, 0x20000, func(b *buf) { b.u32(t.id) })
				b.full("tfdt", 1, 0, func(b *buf) { b.u64(uint64(max(t.frag[0].dts-t.firstPTS, 0))) })
				b.full("trun", 1, 0x1|0x100|0x200|0x400|0x800, func(b *buf) {
					b.u32(uint32(len(t.frag)))
					fixes = append(fixes, fix{len(b.b), t})
					b.u32(0) // data offset, patched below
					for _, s := range t.frag {
						b.u32(uint32(s.dur))
						b.u32(s.size)
						if s.key {
							b.u32(0x02000000)
						} else {
							b.u32(0x01010000)
						}
						b.u32(uint32(int32(s.pts - s.dts - t.ctsShift)))
					}
				})
			})
		}
	})
	// Data offsets relative to the moof start: after moof and mdat header.
	off := int64(len(moof.b)) + 8
	var total int64
	for _, f := range fixes {
		putU32(moof.b[f.at:], uint32(off+total))
		for _, s := range f.t.frag {
			total += int64(s.size)
		}
	}
	if err := w.write(moof.b); err != nil {
		return err
	}
	var hdr buf
	hdr.u32(uint32(8 + total))
	hdr.str("mdat")
	if err := w.write(hdr.b); err != nil {
		return err
	}
	for _, f := range fixes {
		t := f.t
		for _, d := range t.data {
			if err := w.write(d); err != nil {
				return err
			}
		}
		if n := len(t.frag); n > 0 {
			last := t.frag[n-1]
			t.totalDur = last.dts + last.dur - t.firstPTS
			t.fragDTS = last.dts + last.dur
		}
		t.frag = t.frag[:0]
		t.data = t.data[:0]
	}
	return nil
}

func putU32(b []byte, v uint32) {
	b[0], b[1], b[2], b[3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
}

// Close finishes the file: for progressive output it writes the moov;
// for fragmented output it writes the last fragment.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	if !w.started {
		if err := w.start(); err != nil {
			return err
		}
	}
	w.closed = true
	if w.Fragmented {
		if w.pendingSamples() > 0 {
			return w.flushFragment()
		}
		return nil
	}
	// Patch the mdat size.
	size := w.off - w.mdatAt
	if _, err := w.ws.Seek(w.base+w.mdatAt+8, io.SeekStart); err != nil {
		return err
	}
	var b buf
	b.u64(uint64(size))
	if _, err := w.ws.Write(b.b); err != nil {
		return err
	}
	if _, err := w.ws.Seek(w.base+w.off, io.SeekStart); err != nil {
		return err
	}
	for _, t := range w.tracks {
		fixTimes(t.samples, t.t.Kind == media.KindVideo, 0, false)
	}
	var m buf
	if err := w.moov(&m); err != nil {
		return err
	}
	return w.write(m.b)
}

const movieScale = 1000

func (w *Writer) moov(b *buf) error {
	var err error
	var maxDur int64
	for _, t := range w.tracks {
		if d := t.presentation() * movieScale / t.scale; d > maxDur {
			maxDur = d
		}
	}
	b.box("moov", func(b *buf) {
		b.full("mvhd", 1, 0, func(b *buf) {
			b.u64(0)
			b.u64(0)
			b.u32(movieScale)
			b.u64(uint64(maxDur))
			b.u32(0x00010000)
			b.u16(0x0100)
			b.zeros(10)
			matrix(b, 0)
			b.zeros(24)
			b.u32(uint32(len(w.tracks) + 1))
		})
		for _, t := range w.tracks {
			if e := w.trak(b, t); e != nil {
				err = e
			}
		}
		if w.Fragmented {
			b.box("mvex", func(b *buf) {
				for _, t := range w.tracks {
					b.full("trex", 0, 0, func(b *buf) {
						b.u32(t.id)
						b.u32(1)
						b.u32(0)
						b.u32(0)
						b.u32(0)
					})
				}
			})
		}
	})
	return err
}

func matrix(b *buf, rot int) {
	m := [9]int32{0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000}
	switch rot {
	case 90:
		m[0], m[1], m[3], m[4] = 0, 0x10000, -0x10000, 0
	case 180:
		m[0], m[4] = -0x10000, -0x10000
	case 270:
		m[0], m[1], m[3], m[4] = 0, -0x10000, 0x10000, 0
	}
	for _, v := range m {
		b.u32(uint32(v))
	}
}

// startOffset is the edit list media time in the track's timescale.
func (t *wtrack) startOffset() int64 {
	if t.t.Kind == media.KindAudio {
		if t.t.CodecDelay > 0 && t.t.SampleRate > 0 {
			return t.t.CodecDelay * t.scale / int64(t.t.SampleRate)
		}
		return 0
	}
	s := t.samples
	if len(s) == 0 {
		return 0
	}
	minPTS := s[0].pts
	for _, x := range s {
		minPTS = min(minPTS, x.pts)
	}
	return minPTS - s[0].dts
}

// presentation returns the presented duration in the track timescale.
func (t *wtrack) presentation() int64 {
	if len(t.samples) == 0 {
		return t.totalDur
	}
	var maxEnd int64
	for _, s := range t.samples {
		maxEnd = max(maxEnd, s.pts+s.dur-t.samples[0].dts)
	}
	return max(maxEnd-t.startOffset(), 0)
}

func (w *Writer) trak(b *buf, t *wtrack) error {
	var err error
	pres := t.presentation()
	b.box("trak", func(b *buf) {
		b.full("tkhd", 1, 3, func(b *buf) {
			b.u64(0)
			b.u64(0)
			b.u32(t.id)
			b.u32(0)
			b.u64(uint64(pres * movieScale / t.scale))
			b.zeros(8)
			b.u16(0)
			b.u16(0)
			if t.t.Kind == media.KindAudio {
				b.u16(0x0100)
			} else {
				b.u16(0)
			}
			b.u16(0)
			matrix(b, t.t.Rotation)
			if t.t.Kind == media.KindVideo {
				dw, dh := t.t.Width, t.t.Height
				if t.t.DisplayWidth > 0 {
					dw, dh = t.t.DisplayWidth, t.t.DisplayHeight
				}
				b.u32(uint32(dw) << 16)
				b.u32(uint32(dh) << 16)
			} else {
				b.u64(0)
			}
		})
		if off := t.startOffset(); off > 0 && (!w.Fragmented || t.t.Kind == media.KindAudio) {
			segDur := pres * movieScale / t.scale
			if w.Fragmented {
				segDur = 0 // unknown yet: the edit covers the whole track
			}
			b.box("edts", func(b *buf) {
				b.full("elst", 1, 0, func(b *buf) {
					b.u32(1)
					b.u64(uint64(segDur))
					b.u64(uint64(off))
					b.u32(0x00010000)
				})
			})
		}
		b.box("mdia", func(b *buf) {
			b.full("mdhd", 1, 0, func(b *buf) {
				b.u64(0)
				b.u64(0)
				b.u32(uint32(t.scale))
				var dur int64
				if n := len(t.samples); n > 0 {
					dur = t.samples[n-1].dts + t.samples[n-1].dur - t.samples[0].dts
				}
				b.u64(uint64(dur))
				lang := t.t.Language
				if len(lang) != 3 {
					lang = "und"
				}
				b.u16(uint16(lang[0]-0x60)<<10 | uint16(lang[1]-0x60)<<5 | uint16(lang[2]-0x60))
				b.u16(0)
			})
			handler, name := "soun", "SoundHandler"
			if t.t.Kind == media.KindVideo {
				handler, name = "vide", "VideoHandler"
			}
			if t.t.Name != "" {
				name = t.t.Name
			}
			b.full("hdlr", 0, 0, func(b *buf) {
				b.u32(0)
				b.str(handler)
				b.zeros(12)
				b.str(name)
				b.u8(0)
			})
			b.box("minf", func(b *buf) {
				if t.t.Kind == media.KindVideo {
					b.full("vmhd", 0, 1, func(b *buf) { b.zeros(8) })
				} else {
					b.full("smhd", 0, 0, func(b *buf) { b.u32(0) })
				}
				b.box("dinf", func(b *buf) {
					b.full("dref", 0, 0, func(b *buf) {
						b.u32(1)
						b.full("url ", 0, 1, func(*buf) {})
					})
				})
				b.box("stbl", func(b *buf) {
					if e := writeStsd(b, t.t); e != nil {
						err = e
					}
					w.sampleTables(b, t)
				})
			})
		})
	})
	return err
}

func (w *Writer) sampleTables(b *buf, t *wtrack) {
	s := t.samples
	// stts
	b.full("stts", 0, 0, func(b *buf) {
		type run struct{ n, d uint32 }
		var runs []run
		for _, x := range s {
			d := uint32(x.dur)
			if len(runs) > 0 && runs[len(runs)-1].d == d {
				runs[len(runs)-1].n++
			} else {
				runs = append(runs, run{1, d})
			}
		}
		b.u32(uint32(len(runs)))
		for _, r := range runs {
			b.u32(r.n)
			b.u32(r.d)
		}
	})
	// ctts
	needCtts := false
	for _, x := range s {
		if x.pts != x.dts {
			needCtts = true
			break
		}
	}
	if needCtts {
		b.full("ctts", 1, 0, func(b *buf) {
			type run struct {
				n uint32
				o int32
			}
			var runs []run
			for _, x := range s {
				o := int32(x.pts - x.dts)
				if len(runs) > 0 && runs[len(runs)-1].o == o {
					runs[len(runs)-1].n++
				} else {
					runs = append(runs, run{1, o})
				}
			}
			b.u32(uint32(len(runs)))
			for _, r := range runs {
				b.u32(r.n)
				b.u32(uint32(r.o))
			}
		})
	}
	// stss
	allKey := true
	for _, x := range s {
		allKey = allKey && x.key
	}
	if !allKey {
		b.full("stss", 0, 0, func(b *buf) {
			n := 0
			for _, x := range s {
				if x.key {
					n++
				}
			}
			b.u32(uint32(n))
			for i, x := range s {
				if x.key {
					b.u32(uint32(i + 1))
				}
			}
		})
	}
	// Chunks: runs of samples that are contiguous in the file.
	var chunkOff []int64
	var perChunk []uint32
	for i, x := range s {
		if i > 0 && s[i-1].off+int64(s[i-1].size) == x.off {
			perChunk[len(perChunk)-1]++
			continue
		}
		chunkOff = append(chunkOff, x.off)
		perChunk = append(perChunk, 1)
	}
	b.full("stsc", 0, 0, func(b *buf) {
		type run struct{ first, n uint32 }
		var runs []run
		for i, n := range perChunk {
			if len(runs) > 0 && runs[len(runs)-1].n == n {
				continue
			}
			runs = append(runs, run{uint32(i + 1), n})
		}
		b.u32(uint32(len(runs)))
		for _, r := range runs {
			b.u32(r.first)
			b.u32(r.n)
			b.u32(1)
		}
	})
	b.full("stsz", 0, 0, func(b *buf) {
		b.u32(0)
		b.u32(uint32(len(s)))
		for _, x := range s {
			b.u32(x.size)
		}
	})
	big := len(chunkOff) > 0 && chunkOff[len(chunkOff)-1] > 0xffffffff
	if big {
		b.full("co64", 0, 0, func(b *buf) {
			b.u32(uint32(len(chunkOff)))
			for _, o := range chunkOff {
				b.u64(uint64(o))
			}
		})
	} else {
		b.full("stco", 0, 0, func(b *buf) {
			b.u32(uint32(len(chunkOff)))
			for _, o := range chunkOff {
				b.u32(uint32(o))
			}
		})
	}
}
