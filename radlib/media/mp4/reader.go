package mp4

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/chapters"
	"git.radon.win/radon/radgo/radlib/media/internal/seekat"
)

// Default limits on what a Reader loads into memory, used when the
// matching ReaderOptions field is zero.
const (
	DefaultMaxHeader   = 256 << 20 // bytes of the moov box
	DefaultMaxFragment = 64 << 20  // bytes of one moof box
	DefaultMaxPacket   = 256 << 20 // bytes of one sample
	DefaultMaxSamples  = 1 << 26   // samples in one track
)

// ReaderOptions bounds what a Reader loads into memory. A nil
// *ReaderOptions or a zero field means the default; a negative field means
// no limit (as far as an int can count on the platform), for trusted input
// only. Going over a limit gives an error wrapping ErrTooLarge, which also
// matches media.ErrTooLarge. Samples that no table lists one by one (a
// fixed sample size, or a trun with no per-sample fields) are also capped,
// over all tracks together, at one per byte of the file (2^22 for input of
// unknown size, per fragment), whatever the options. A Reader keeps what
// the tables say rather than each sample, so a few bytes that claim
// millions of samples, as PCM audio does, take next to no memory. The
// samples that a table does list are also capped over all tracks together,
// at MaxSamples or DefaultMaxSamples, whichever is more. Samples can share
// bytes of the file, but all of them together may not be larger than 256
// MiB plus 16 times the file, as a small file could otherwise be read for
// hours; a negative MaxPacket lifts that too, for a file that is known to
// repeat its media.
//
// Uncompressed sound, of which a file counts every frame as a sample, is read
// up to 1,024 frames to a packet, and the limits on samples count the
// packets.
type ReaderOptions struct {
	MaxHeader   int64 // bytes of the moov box; zero means DefaultMaxHeader
	MaxFragment int64 // bytes of one moof box; zero means DefaultMaxFragment
	MaxPacket   int64 // bytes of one sample; zero means DefaultMaxPacket
	MaxSamples  int   // samples in one track; zero means DefaultMaxSamples
}

// maxTableSamples is the least cap on the samples of all tracks together
// (see Reader.samplesLeft); a variable so tests can lower it.
var maxTableSamples = DefaultMaxSamples

// limit resolves an option: zero is def, negative is no limit.
func limit[T int | int64](v, def T) T {
	switch {
	case v == 0:
		return def
	case v < 0:
		return T(math.MaxInt)
	}
	return v
}

// overlapFree and overlapTimes bound what the samples of a seekable file may
// be together: overlapFree bytes plus overlapTimes as many as the file has.
// Without samples that share bytes they are no larger than the file.
const (
	overlapFree  = 256 << 20
	overlapTimes = 16
)

// Reader demultiplexes an MP4 file.
type Reader struct {
	r      io.Reader
	rs     io.ReadSeeker
	pos    int64    // stream position (for non-seekable input)
	size   int64    // file size, -1 if unknown
	Brand  string   // major brand from ftyp
	Brands []string // compatible brands
	// Title is the movie's title, or "".
	//
	// Experimental: new in 1.3.
	Title        string
	chpl         []media.Chapter // chapters of the "chpl" box
	chapterList  []media.Chapter // chapters of the chapter track
	chapterTrack *trackState
	meta         []trackMeta // of tracks
	tracks       []media.Track
	ti           []*trackState
	byID         map[uint32]*trackState
	movieTS      uint32

	tableSamples int // samples held that a table lists one by one, of every track
	bareSamples  int // samples no table backs: fixed-size stsz of every track, and truns with no per-sample fields
	fragmented   bool
	order        queue // the samples in file order (progressive files and loaded fragments)
	scanPos      int64 // next top-level box to scan (fragmented)
	scanDone     bool
	moofStart    int64
	pending      queue // streaming: samples of the current fragment

	maxMoov, maxMoof, maxSample int64 // resolved ReaderOptions
	maxSamples                  int
}

type trackState struct {
	id        uint32
	idx       int
	timescale uint32
	shift     int64 // subtracted from the sample times for the edit list
	skip      int64 // media time at which the presentation begins (not of sound)
	delay     int64 // how much later than the movie the track begins
	dtsShift  int64 // subtracted from decode times so they never pass presentation times (negative composition offsets)
	dtsFixed  bool
	runs      []run    // the samples
	count     int      // of them
	other     []uint64 // a bit for each sample that is not a sync sample
	// trex defaults
	defDesc, defDur, defSize, defFlags uint32
	fragDTS                            int64 // decode time at the end of the last fragment
	codec                              string
	maxSamples                         int // per track; zero means DefaultMaxSamples
	bare                               int // samples of a fixed-size stsz, which no table backs
	frame                              int // bytes of a sample of uncompressed sound, or 0
	blockFrames, blockSize             int // of ADPCM, or 0
	fileSize, maxPacket                int64
}

// sample is one sample, as a run has it.
type sample struct {
	off, dts  int64
	size, dur uint32
	cts       int32
	key       bool
}

// NewReader parses the file's moov (and, if the file is fragmented, its
// first fragment). With an io.ReadSeeker the moov may follow the mdat
// and Seek works; with a plain io.Reader the file must be fragmented or
// have its moov first.
func NewReader(r io.Reader) (*Reader, error) {
	return NewReaderOptions(r, nil)
}

// NewReaderOptions is NewReader with limits on what the Reader loads
// into memory; nil means the defaults, as for NewReader. The limits
// apply from the first box.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	var o ReaderOptions
	if opt != nil {
		o = *opt
	}
	rd := &Reader{r: r, size: -1, byID: map[uint32]*trackState{},
		maxMoov:    limit(o.MaxHeader, DefaultMaxHeader),
		maxMoof:    limit(o.MaxFragment, DefaultMaxFragment),
		maxSample:  limit(o.MaxPacket, DefaultMaxPacket),
		maxSamples: limit(o.MaxSamples, DefaultMaxSamples),
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		if cur, err := rs.Seek(0, io.SeekCurrent); err == nil && cur == 0 {
			rd.rs = rs
			if end, err := rs.Seek(0, io.SeekEnd); err == nil {
				rd.size = end
			}
			rs.Seek(0, io.SeekStart)
		}
	}
	haveMdat := false
	moovLeft := rd.maxMoov // every moov box counts
	off := int64(0)
	haveMoov := false
	for !haveMoov || (rd.rs != nil && !rd.fragmented && !haveMdat) {
		b, err := rd.header(off)
		if err != nil {
			if err == io.EOF && haveMoov {
				break
			}
			if err == io.EOF {
				return nil, fmt.Errorf("%w: no moov box", ErrFormat)
			}
			return nil, fmt.Errorf("mp4: %w", err)
		}
		switch b.typ {
		case "ftyp":
			p, err := rd.payload(b, 4096)
			if err != nil {
				return nil, err
			}
			if len(p) >= 8 {
				rd.Brand = string(p[:4])
				for i := 8; i+4 <= len(p) && len(rd.Brands) < 1024; i += 4 {
					rd.Brands = append(rd.Brands, string(p[i:i+4]))
				}
			}
		case "moov":
			p, err := rd.payload(b, moovLeft)
			if err != nil {
				return nil, err
			}
			moovLeft -= int64(len(p))
			if err := rd.parseMoov(p); err != nil {
				return nil, err
			}
			haveMoov = true
		case "moof":
			if !haveMoov {
				return nil, fmt.Errorf("%w: moof before moov", ErrFormat)
			}
			rd.fragmented = true
			if rd.rs == nil {
				// Streaming: keep the moof for ReadPacket.
				rd.scanPos = b.start
				rd.moofStart = b.start
				if err := rd.streamMoof(b); err != nil {
					return nil, err
				}
				rd.linkTracks()
				return rd, nil
			}
		case "mdat":
			haveMdat = true
			if rd.rs == nil && !haveMoov {
				return nil, fmt.Errorf("mp4: moov after mdat needs an io.ReadSeeker: %w", media.ErrUnsupported)
			}
		}
		if b.size < 0 {
			break
		}
		if b.typ != "moov" && b.typ != "ftyp" || rd.rs == nil {
			if err := rd.skipTo(b.data + b.size); err != nil && !(haveMoov && err == io.ErrUnexpectedEOF) {
				return nil, err
			}
		}
		off = b.data + b.size
		if haveMoov && rd.rs == nil {
			rd.scanPos = off
			break
		}
	}
	if !haveMoov {
		return nil, fmt.Errorf("%w: no moov box", ErrFormat)
	}
	if rd.rs != nil {
		// Look for fragments after the moov.
		rd.scanPos = 0
		if err := rd.loadAllFragments(); err != nil {
			return nil, err
		}
		if err := rd.checkOverlap(); err != nil {
			return nil, err
		}
		rd.fragmentDurations()
	}
	rd.linkTracks()
	rd.readChapterTrack()
	rd.buildOrder()
	if rd.rs == nil {
		// A stream whose moov lists samples: they come first.
		rd.pending, rd.order = rd.order, queue{}
		_, _, rd.scanDone = rd.pending.peek()
		rd.scanDone = rd.scanDone && !rd.fragmented
	}
	return rd, nil
}

// header reads the box header at off.
func (rd *Reader) header(off int64) (box, error) {
	if rd.rs != nil {
		if rd.size >= 0 && off >= rd.size {
			return box{}, io.EOF
		}
		if _, err := rd.rs.Seek(off, io.SeekStart); err != nil {
			return box{}, err
		}
		b, err := readBoxHeader(rd.rs, off)
		if err == nil && b.size < 0 && rd.size >= 0 {
			b.size = rd.size - b.data
		}
		return b, err
	}
	if off != rd.pos {
		if err := rd.skipTo(off); err != nil {
			return box{}, err
		}
	}
	cr := &countReader{r: rd.r}
	b, err := readBoxHeader(cr, off)
	rd.pos += cr.n
	return b, err
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (rd *Reader) skipTo(off int64) error {
	if rd.rs != nil {
		_, err := rd.rs.Seek(off, io.SeekStart)
		return err
	}
	if off < rd.pos {
		return errors.New("mp4: cannot go back in a stream")
	}
	n, err := io.CopyN(io.Discard, rd.r, off-rd.pos)
	rd.pos += n
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// payload reads a box's payload (the reader is positioned at b.data).
func (rd *Reader) payload(b box, limit int64) ([]byte, error) {
	if b.size < 0 || b.size > limit {
		return nil, ErrTooLarge
	}
	if rd.size >= 0 && b.data+b.size > rd.size {
		return nil, io.ErrUnexpectedEOF
	}
	if rd.rs != nil {
		if _, err := rd.rs.Seek(b.data, io.SeekStart); err != nil {
			return nil, err
		}
	}
	const chunk = 1 << 20
	p := make([]byte, 0, min(b.size, chunk))
	for int64(len(p)) < b.size {
		n := int(min(b.size-int64(len(p)), chunk))
		p = append(p, make([]byte, n)...)
		m, err := io.ReadFull(rd.r, p[len(p)-n:])
		rd.pos += int64(m)
		if err != nil {
			return nil, unexpected(err)
		}
	}
	return p, nil
}

// Tracks returns the tracks, in moov order. Timestamps are in each
// track's media timescale. For audio, CodecDelay holds the edit list's
// start offset (encoder priming) in samples and timestamps are not
// shifted by it; for video the edit list's offset is subtracted, so the first
// shown frame is at time 0. A track that the edit list starts late, with
// empty edits, has that time added to its timestamps. Track.Duration is the
// length of what the track holds, without that time.
func (rd *Reader) Tracks() []media.Track { return rd.tracks }

func (rd *Reader) parseMoov(p []byte) error {
	cs, err := children(p)
	if err != nil && len(cs) == 0 {
		return err
	}
	if mv := find(cs, "mvhd"); mv != nil {
		r := bits{b: mv}
		v, _ := r.fullBox()
		if v == 1 {
			r.skip(16)
		} else {
			r.skip(8)
		}
		rd.movieTS = r.u32()
	}
	var trex = map[uint32][4]uint32{}
	if mvex := find(cs, "mvex"); mvex != nil {
		rd.fragmented = true
		ms, _ := children(mvex)
		for _, m := range ms {
			if m.typ != "trex" {
				continue
			}
			r := bits{b: m.data}
			r.fullBox()
			id := r.u32()
			trex[id] = [4]uint32{r.u32(), r.u32(), r.u32(), r.u32()}
		}
	}
	for _, c := range cs {
		if c.typ != "trak" {
			continue
		}
		t, ts, m, err := rd.parseTrak(c.data)
		if err != nil {
			return err
		}
		if t == nil || rd.byID[ts.id] != nil {
			continue
		}
		if ts.bare == 0 {
			rd.tableSamples += ts.count
		}
		if d, ok := trex[ts.id]; ok {
			ts.defDesc, ts.defDur, ts.defSize, ts.defFlags = d[0], d[1], d[2], d[3]
		}
		ts.idx = len(rd.tracks)
		rd.tracks = append(rd.tracks, *t)
		rd.meta = append(rd.meta, m)
		rd.ti = append(rd.ti, ts)
		rd.byID[ts.id] = ts
	}
	if len(rd.tracks) == 0 {
		return fmt.Errorf("%w: no tracks", ErrFormat)
	}
	rd.parseMovieData(find(cs, "udta"))
	return nil
}

func (rd *Reader) parseTrak(p []byte) (*media.Track, *trackState, trackMeta, error) {
	var meta trackMeta
	cs, _ := children(p)
	t := &media.Track{Default: true}
	ts := &trackState{maxSamples: rd.maxSamples}
	if tk := find(cs, "tkhd"); tk != nil {
		r := bits{b: tk}
		v, flags := r.fullBox()
		meta.enabled = flags&1 != 0
		if v == 1 {
			r.skip(16)
		} else {
			r.skip(8)
		}
		ts.id = r.u32()
		r.skip(4)
		if v == 1 {
			r.skip(8)
		} else {
			r.skip(4)
		}
		r.skip(16)
		var m [9]int32
		for i := range m {
			m[i] = int32(r.u32())
		}
		t.Rotation = rotation(m)
		// The frame of a subtitle track, which its pictures are placed in.
		meta.width, meta.height = int(r.u32()>>16), int(r.u32()>>16)
	}
	if ts.id == 0 {
		return nil, nil, meta, nil
	}
	t.ID = int(ts.id & 0x7fffffff)
	mdia := find(cs, "mdia")
	if mdia == nil {
		return nil, nil, meta, nil
	}
	ms, _ := children(mdia)
	if md := find(ms, "mdhd"); md != nil {
		r := bits{b: md}
		v, _ := r.fullBox()
		var dur uint64
		if v == 1 {
			r.skip(16)
			ts.timescale = r.u32()
			dur = r.u64()
		} else {
			r.skip(8)
			ts.timescale = r.u32()
			dur = uint64(r.u32())
		}
		if dur != 0xffffffff && dur < 1<<62 {
			t.Duration = int64(dur)
		}
		t.Language = language(r.u16(), rd.Brand == "qt  ")
	}
	// The extended language tag (BCP 47) says more than the code.
	if el := find(ms, "elng"); len(el) > 4 {
		if tag := chapters.Title(el[4:min(len(el), 4+64)]); tag != "" {
			t.Language = tag
		}
	}
	if ts.timescale == 0 {
		return nil, nil, meta, ErrFormat
	}
	t.Timescale = int64(ts.timescale)
	if hd := find(ms, "hdlr"); len(hd) >= 12 {
		switch string(hd[8:12]) {
		case "vide":
			t.Kind = media.KindVideo
		case "soun":
			t.Kind = media.KindAudio
		case "text", "sbtl", "subt", "clcp", "subp":
			t.Kind = media.KindSubtitle
		default:
			t.Kind = media.KindData
		}
		if len(hd) > 24 {
			name := hd[24:]
			for i, c := range name {
				if c == 0 {
					name = name[:i]
					break
				}
			}
			// QuickTime writes the length first.
			if len(name) > 0 && int(name[0]) == len(name)-1 && name[0] < 0x20 {
				name = name[1:]
			}
			t.Name = string(name)
		}
	}
	minf := find(ms, "minf")
	is, _ := children(minf)
	stbl := find(is, "stbl")
	ss, _ := children(stbl)
	if sd := find(ss, "stsd"); sd != nil {
		if err := parseStsd(t, sd); err != nil {
			return nil, nil, meta, err
		}
	} else {
		return nil, nil, meta, nil
	}
	ts.codec = t.Codec
	ts.frame = pcmFrame(t)
	if sd := find(ss, "stsd"); sd != nil {
		ts.blockFrames, ts.blockSize = qtBlocks(t, sd)
	}
	ts.fileSize, ts.maxPacket = rd.size, rd.maxSample
	// A rate of 65536 Hz or more does not fit a sample entry of version 0.
	// FFmpeg writes 0; the time base then is the rate.
	if t.Codec == media.CodecPCM && t.SampleRate == 0 {
		t.SampleRate = int(min(ts.timescale, math.MaxInt32))
	}
	// Fixed-size samples are backed by no table, so they share one
	// budget across every track (and fragment) of the file.
	if err := ts.parseStbl(ss, rd.sampleLimit()-rd.bareSamples, rd.samplesLeft()); err != nil {
		return nil, nil, meta, err
	}
	rd.bareSamples += ts.bare
	// Edit list.
	if edts := find(cs, "edts"); edts != nil {
		es, _ := children(edts)
		if el := find(es, "elst"); el != nil {
			rd.applyEdits(t, ts, el)
		}
	}
	parseUserData(t, find(cs, "udta"))
	if tr := find(cs, "tref"); tr != nil {
		refs, _ := children(tr)
		for r := (bits{b: find(refs, "chap")}); r.left() >= 4 && len(meta.chapters) < 8; {
			meta.chapters = append(meta.chapters, r.u32())
		}
	}
	if t.Kind == media.KindVideo && ts.count > 1 && t.Duration > 0 {
		t.FrameRate = float64(ts.count) * float64(ts.timescale) / float64(t.Duration)
	}
	if t.Codec == media.CodecVobSub && t.Width == 0 {
		t.Width, t.Height = meta.width, meta.height
	}
	return t, ts, meta, nil
}

// rotation derives a clockwise rotation from a tkhd matrix.
func rotation(m [9]int32) int {
	a, b, c, d := m[0], m[1], m[3], m[4]
	switch {
	case a == 0 && b > 0 && c < 0 && d == 0:
		return 90
	case a < 0 && b == 0 && c == 0 && d < 0:
		return 180
	case a == 0 && b < 0 && c > 0 && d == 0:
		return 270
	}
	return 0
}

// An empty edit that says more than this is taken for damage.
const maxDelay = 24 * 60 * 60 // seconds

// applyEdits reads an edit list. Empty edits before the first other one delay
// the track; the media time of that one is where the track begins. Later gaps,
// repeats and rates are not followed.
func (rd *Reader) applyEdits(t *media.Track, ts *trackState, el []byte) {
	r := bits{b: el}
	v, _ := r.fullBox()
	n := r.u32()
	var total int64
	var empty uint64 // in the movie's time base
	edits := 0
	start := int64(-1)
	for i := uint32(0); i < n && !r.err && i < 1<<16; i++ {
		var segDur uint64
		var mt int64
		if v == 1 {
			segDur, mt = r.u64(), int64(r.u64())
		} else {
			segDur, mt = uint64(r.u32()), int64(int32(r.u32()))
		}
		r.u32() // rate
		if r.err {
			break
		}
		if mt < 0 {
			if mt == -1 && edits == 0 {
				empty += min(segDur, 1<<48)
				empty = min(empty, 1<<48)
			}
			continue
		}
		edits++
		if start < 0 {
			start = mt
		}
		if segDur < 1<<62 {
			total += int64(segDur)
		}
	}
	if rd.movieTS > 0 && ts.timescale > 0 && empty/uint64(rd.movieTS) < maxDelay {
		// To the nearest tick of the track, as FFmpeg does.
		scale, movie := uint64(ts.timescale), uint64(rd.movieTS)
		ts.delay = int64(empty/movie*scale + (empty%movie*scale+movie/2)/movie)
	}
	ts.shift = -ts.delay
	if start > 0 {
		if t.Kind == media.KindAudio {
			t.CodecDelay = start * int64(max(t.SampleRate, 1)) / int64(ts.timescale)
			if t.SampleRate == 0 {
				t.CodecDelay = start
			}
		} else {
			ts.skip = start
			ts.shift += start
		}
	}
	if total > 0 && rd.movieTS > 0 {
		stored := t.Duration - max(start, 0) // by the media, which counts in finer steps
		t.Duration = total * int64(ts.timescale) / int64(rd.movieTS)
		if t.Kind == media.KindAudio && edits == 1 && stored > 0 && !rd.fragmented {
			// The time base of the movie is often a millisecond.
			if tick := int64(ts.timescale)/int64(rd.movieTS) + 1; t.Duration > stored-tick {
				t.Duration = stored
			}
			t.ExactEnd = true
		}
	} else if start > 0 && t.Duration > start {
		t.Duration -= start
	}
}

// Duration returns how long the movie plays: to where the last of its tracks
// ends, with the time that an edit list delays a track by. 0 means that the
// file does not say.
//
// Experimental: new in 1.5.
func (rd *Reader) Duration() time.Duration {
	var d time.Duration
	for _, ts := range rd.ti {
		if t := &rd.tracks[ts.idx]; t.Duration > 0 && t.Duration < 1<<62 {
			d = max(d, media.ToDuration(t.Duration+ts.delay, int64(ts.timescale)))
		}
	}
	return d
}

// samplesLeft is how many more samples that a table lists all tracks
// together may hold. A table can take half a byte per sample and a sample
// some 60 bytes in memory, so a bound for each track alone is not enough
// (#103).
func (rd *Reader) samplesLeft() int {
	return max(rd.maxSamples, maxTableSamples) - rd.tableSamples
}

// sampleCap is the most samples the track may hold.
func (ts *trackState) sampleCap() int {
	if ts.maxSamples == 0 {
		return DefaultMaxSamples
	}
	return ts.maxSamples
}

// pcmGroup is the most frames of uncompressed sound in one packet.
const pcmGroup = 1024

// parseStbl expands the sample tables. limit bounds the samples of a
// fixed-size stsz (which no table backs); their number is left in ts.bare.
// left bounds the samples of the other size tables.
func (ts *trackState) parseStbl(ss []child, limit, left int) error {
	// Sample sizes.
	var sizes []uint32
	var fixed uint32
	count := 0
	group := 1
	blocks := false // the table's samples are the frames of ADPCM blocks
	if sz := find(ss, "stsz"); sz != nil {
		r := bits{b: sz}
		r.fullBox()
		fixed = r.u32()
		count = int(r.u32())
		// Old QuickTime files give uncompressed sound a sample size of 1,
		// and mean a frame of the sample entry.
		if fixed > 0 && uint64(fixed) < uint64(ts.frame) {
			fixed = uint32(ts.frame)
		}
		// Of QuickTime's ADPCM a block is a packet.
		if fixed == 1 && ts.blockFrames > 0 && int64(ts.blockSize) <= ts.maxPacket {
			blocks, group = true, ts.blockFrames
		}
		// A frame of uncompressed sound is a sample of the file. Many go
		// into one packet, and the limits count the packets.
		if !blocks && ts.frame > 0 && int(fixed) == ts.frame && find(ss, "stss") == nil {
			group = int(max(min(int64(pcmGroup), ts.maxPacket/int64(ts.frame)), 1))
		}
		if count < 0 || count/group > ts.sampleCap() || count/group == ts.sampleCap() && count%group != 0 {
			return ErrTooLarge
		}
		if fixed > 0 {
			// Not more packets than the file has bytes for, and no more
			// frames.
			most := int64(max(limit, 0)) * int64(group)
			switch {
			case blocks && ts.fileSize >= 0:
				most = min(most, (ts.fileSize/int64(ts.blockSize)+1)*int64(group))
			case group > 1 && ts.fileSize >= 0:
				most = min(most, ts.fileSize/int64(ts.frame))
			}
			count = int(min(int64(count), most))
			ts.bare = count / group
			if count%group != 0 {
				ts.bare++
			}
		}
		if fixed == 0 {
			if count > left {
				return ErrTooLarge
			}
			if r.left() < 4*count {
				return ErrFormat
			}
			sizes = make([]uint32, count)
			for i := range sizes {
				sizes[i] = r.u32()
			}
		}
	} else if sz := find(ss, "stz2"); sz != nil {
		r := bits{b: sz}
		r.fullBox()
		field := r.u32() & 0xff
		count = int(r.u32())
		if count < 0 || count > ts.sampleCap() || (field != 4 && field != 8 && field != 16) || int64(r.left())*8 < int64(count)*int64(field) {
			return ErrFormat
		}
		if count > left {
			return ErrTooLarge
		}
		sizes = make([]uint32, count)
		for i := range sizes {
			switch field {
			case 4:
				b := r.b[r.off+i/2]
				if i%2 == 0 {
					sizes[i] = uint32(b >> 4)
				} else {
					sizes[i] = uint32(b & 15)
				}
			case 8:
				sizes[i] = uint32(r.b[r.off+i])
			case 16:
				sizes[i] = uint32(r.b[r.off+2*i])<<8 | uint32(r.b[r.off+2*i+1])
			}
		}
	}
	if count == 0 {
		return nil
	}
	// Chunk offsets.
	var chunks []int64
	if co := find(ss, "stco"); co != nil {
		r := bits{b: co}
		r.fullBox()
		n := int(r.u32())
		if n < 0 || n > r.left()/4 { // n < 0: a count of 2^31 or more on 32-bit
			return ErrFormat
		}
		chunks = make([]int64, n)
		for i := range chunks {
			chunks[i] = int64(r.u32())
		}
	} else if co := find(ss, "co64"); co != nil {
		r := bits{b: co}
		r.fullBox()
		n := int(r.u32())
		if n < 0 || n > r.left()/8 {
			return ErrFormat
		}
		chunks = make([]int64, n)
		for i := range chunks {
			chunks[i] = int64(r.u64() & (1<<62 - 1))
		}
	}
	// Sample to chunk.
	sc := find(ss, "stsc")
	if sc == nil || len(chunks) == 0 {
		return ErrFormat
	}
	r := bits{b: sc}
	r.fullBox()
	n := int(r.u32())
	if n < 0 || n > r.left()/12 {
		return ErrFormat
	}
	type chunkRun struct{ first, per uint32 }
	perChunk := make([]chunkRun, n)
	for i := range perChunk {
		perChunk[i] = chunkRun{r.u32(), r.u32()}
		r.u32()
		if perChunk[i].first == 0 {
			return ErrFormat
		}
	}
	// Decode times, composition offsets and sync samples.
	times := newSpans(find(ss, "stts"))
	offsets := newSpans(find(ss, "ctts"))
	if sy := find(ss, "stss"); sy != nil {
		// Only those that it lists are sync samples.
		ts.other = make([]uint64, (count+63)/64)
		for i := range ts.other {
			ts.other[i] = math.MaxUint64
		}
		r := bits{b: sy}
		r.fullBox()
		n := int(r.u32())
		for e := 0; e < n && !r.err; e++ {
			if k := int(r.u32()); k >= 1 && k <= count {
				ts.setKey(k-1, true)
			}
		}
	}
	if sizes != nil {
		ts.runs = make([]run, 0, count)
	}
	var dts int64
	done := 0 // samples of the file
	for ri, ru := range perChunk {
		last := uint32(len(chunks))
		if ri+1 < len(perChunk) {
			last = min(last, perChunk[ri+1].first-1)
		}
		if ru.per == 0 {
			continue // no samples: do not walk the chunks
		}
		for c := ru.first; c <= last && done < count; c++ {
			off := chunks[c-1]
			for k := uint32(0); k < ru.per && done < count; k++ {
				s := sample{off: off, size: fixed, dts: dts, key: ts.isKey(ts.count)}
				if sizes != nil {
					s.size = sizes[done]
				}
				s.dur = times.next()
				s.cts = int32(offsets.next())
				n := 1
				if group > 1 {
					// Uncompressed sound, which is not reordered.
					n = int(min(uint32(group), ru.per-k))
					n = min(n, count-done)
					s.size = fixed * uint32(n)
					if blocks {
						s.size = uint32(ts.blockSize)
					}
					s.dur = uint32(min(uint64(s.dur)+times.sum(n-1), math.MaxUint32))
					offsets.sum(n - 1)
					k += uint32(n - 1)
				}
				done += n
				ts.add(s, true)
				off += int64(s.size)
				dts += int64(s.dur)
			}
		}
	}
	// Tables that disagree leave fewer: what has an offset is kept.
	if len(ts.runs) < cap(ts.runs)/2 {
		ts.runs = slices.Clone(ts.runs)
	}
	return nil
}

// spans reads a table of runs of samples with the same value, such as stts.
type spans struct {
	r       bits
	entries int // still to read
	left    uint32
	value   uint32
}

// newSpans takes the table, which can be nil.
func newSpans(p []byte) spans {
	s := spans{r: bits{b: p}}
	if p != nil {
		s.r.fullBox()
		s.entries = int(s.r.u32())
	}
	return s
}

// sum returns the sum of the values of the next n samples, n at most 2^31.
func (s *spans) sum(n int) (total uint64) {
	for n > 0 {
		if s.left == 0 {
			if s.entries <= 0 || s.r.err {
				break
			}
			s.entries--
			s.left, s.value = s.r.u32(), s.r.u32()
			continue
		}
		m := min(uint32(n), s.left)
		total += uint64(m) * uint64(s.value)
		s.left -= m
		n -= int(m)
	}
	return total
}

// next returns the value of the next sample, 0 behind the end of the table.
func (s *spans) next() uint32 {
	for s.left == 0 {
		if s.entries <= 0 || s.r.err {
			return 0
		}
		s.entries--
		s.left, s.value = s.r.u32(), s.r.u32()
	}
	s.left--
	return s.value
}

// sampleLimit bounds sample counts that no table backs: every sample
// has at least one byte in the file, so the bound is for all tracks and
// fragments together (Reader.bareSamples).
func (rd *Reader) sampleLimit() int {
	if rd.size >= 0 {
		return int(min(rd.size, int64(rd.maxSamples)))
	}
	return 1 << 22
}

// fragmentDurations gives the tracks of a fragmented file, whose header
// says nothing about how long it plays, the length of their fragments.
func (rd *Reader) fragmentDurations() {
	if !rd.fragmented {
		return
	}
	for _, ts := range rd.byID {
		t := &rd.tracks[ts.idx]
		if t.Duration != 0 || ts.fragDTS <= ts.skip {
			continue
		}
		t.Duration = ts.fragDTS - ts.skip
		if t.Kind == media.KindVideo && t.FrameRate == 0 && ts.count > 1 && ts.fragDTS > 0 {
			t.FrameRate = float64(ts.count) * float64(ts.timescale) / float64(ts.fragDTS)
		}
	}
}

// loadAllFragments parses every moof of a seekable fragmented file.
func (rd *Reader) loadAllFragments() error {
	off := int64(0)
	for {
		b, err := rd.header(off)
		if err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}
		if b.typ == "moof" {
			p, err := rd.payload(b, rd.maxMoof)
			if err != nil {
				if err == io.ErrUnexpectedEOF {
					return nil
				}
				return err
			}
			if err := rd.parseMoof(p, b.start, nil); err != nil {
				return err
			}
			rd.fragmented = true
		}
		if b.size < 0 {
			return nil
		}
		off = b.data + b.size
	}
}

// parseMoof adds the samples of one movie fragment. If added is not nil,
// references to the new runs of samples are appended to it.
func (rd *Reader) parseMoof(p []byte, moofStart int64, added *[]runRef) error {
	cs, _ := children(p)
	// prevEnd is where the data of the previous traf ended: the base of a
	// later traf whose tfhd has neither base-data-offset nor
	// default-base-is-moof (ISO 14496-12 8.8.7.1, #356).
	prevEnd := int64(-1)
	for _, c := range cs {
		if c.typ != "traf" {
			continue
		}
		tcs, _ := children(c.data)
		th := find(tcs, "tfhd")
		if th == nil {
			continue
		}
		r := bits{b: th}
		_, fl := r.fullBox()
		ts := rd.byID[r.u32()]
		if ts == nil {
			continue
		}
		base := moofStart
		if fl&1 != 0 {
			base = int64(r.u64() & (1<<62 - 1))
		} else if fl&0x20000 == 0 && prevEnd >= 0 {
			base = prevEnd
		}
		desc, dur, size, flags := ts.defDesc, ts.defDur, ts.defSize, ts.defFlags
		_ = desc
		if fl&2 != 0 {
			r.u32()
		}
		if fl&8 != 0 {
			dur = r.u32()
		}
		if fl&0x10 != 0 {
			size = r.u32()
		}
		if fl&0x20 != 0 {
			flags = r.u32()
		}
		if fl&0x20000 != 0 {
			base = moofStart
		}
		if td := find(tcs, "tfdt"); td != nil {
			r := bits{b: td}
			v, _ := r.fullBox()
			if v == 1 {
				ts.fragDTS = int64(r.u64() & (1<<62 - 1))
			} else {
				ts.fragDTS = int64(r.u32())
			}
		}
		dataOff := base
		for _, tc := range tcs {
			if tc.typ != "trun" {
				continue
			}
			r := bits{b: tc.data}
			v, tf := r.fullBox()
			n := int(r.u32())
			if n > ts.sampleCap()-ts.count {
				return ErrTooLarge
			}
			if tf&1 != 0 {
				dataOff = base + int64(int32(r.u32()))
			}
			first := flags
			hasFirst := tf&4 != 0
			if hasFirst {
				first = r.u32()
			}
			per := 0
			for _, bit := range []uint32{0x100, 0x200, 0x400, 0x800} {
				if tf&bit != 0 {
					per += 4
				}
			}
			if n < 0 || (per > 0 && n > r.left()/per) || (per == 0 && n > 0 && n > rd.sampleLimit()-rd.bareSamples) {
				return ErrFormat
			}
			if per == 0 {
				// Nothing in the file backs these samples, so count them
				// across every trun, not one at a time.
				rd.bareSamples += n
			} else {
				if n > rd.samplesLeft() {
					return ErrTooLarge
				}
				rd.tableSamples += n
			}
			for i := 0; i < n; i++ {
				s := sample{dur: dur, size: size}
				sf := flags
				if i == 0 && hasFirst {
					sf = first
				}
				if tf&0x100 != 0 {
					s.dur = r.u32()
				}
				if tf&0x200 != 0 {
					s.size = r.u32()
				}
				if tf&0x400 != 0 {
					sf = r.u32()
				}
				if tf&0x800 != 0 {
					if v == 0 {
						s.cts = int32(r.u32() & 0x7fffffff)
						if c := r.b[r.off-4]; c&0x80 != 0 { // some writers use signed offsets with version 0
							s.cts = int32(uint32(r.b[r.off-4])<<24 | uint32(r.b[r.off-3])<<16 | uint32(r.b[r.off-2])<<8 | uint32(r.b[r.off-1]))
						}
					} else {
						s.cts = int32(r.u32())
					}
				}
				if r.err {
					return ErrFormat
				}
				s.key = sf&0x10000 == 0 && (sf>>24&3 != 1)
				if ts.codec != "" && rd.tracks[ts.idx].Kind == media.KindAudio {
					s.key = true
				}
				s.off = dataOff
				s.dts = ts.fragDTS
				dataOff += int64(s.size)
				ts.fragDTS += int64(s.dur)
				// In a stream, runs of tracks that take turns must not
				// grow, or samples at the same offset would change places.
				join := true
				if added != nil {
					a := *added
					join = len(a) > 0 && a[len(a)-1].t == ts
				}
				if ts.add(s, join) && added != nil {
					*added = append(*added, runRef{t: ts, i: int32(len(ts.runs) - 1)})
				}
			}
		}
		prevEnd = dataOff
	}
	return nil
}

// checkOverlap refuses a file whose samples share so many bytes that reading
// them would take far longer than the file says (see overlapTimes). Samples
// that ReadPacket does not read, past the end or over MaxPacket, do not count.
func (rd *Reader) checkOverlap() error {
	if rd.size < 0 || rd.maxSample == math.MaxInt {
		return nil
	}
	var total int64
	for _, ts := range rd.ti {
		for _, r := range ts.runs {
			n := int64(r.size)
			if n == 0 || n > rd.maxSample || n > rd.size {
				continue
			}
			// The samples of the run that are within the file.
			in := r.before(rd.size-n, true)
			if in > 0 {
				total += n * int64(in-r.before(0, false))
			}
		}
	}
	if total > overlapFree && (total-overlapFree)/overlapTimes > rd.size {
		return fmt.Errorf("%w: samples of %d bytes in a file of %d", ErrTooLarge, total, rd.size)
	}
	return nil
}

// buildOrder puts the samples in the order of their file offsets.
func (rd *Reader) buildOrder() {
	n := 0
	for _, ts := range rd.ti {
		n += len(ts.runs)
	}
	refs := make([]runRef, 0, n)
	for _, ts := range rd.ti {
		for i := range ts.runs {
			refs = append(refs, runRef{t: ts, i: int32(i)})
		}
	}
	rd.order = newQueue(refs)
}

// ReadPacket returns the next sample in file order.
func (rd *Reader) ReadPacket() (media.Packet, error) {
	if rd.rs == nil {
		return rd.readStream()
	}
	if ts, s, ok := rd.order.peek(); ok {
		rd.order.drop()
		if int64(s.size) > rd.maxSample {
			return media.Packet{}, ErrTooLarge
		}
		if rd.size >= 0 && s.off+int64(s.size) > rd.size {
			return media.Packet{}, io.EOF // truncated file
		}
		data := make([]byte, s.size)
		if _, err := rd.rs.Seek(s.off, io.SeekStart); err != nil {
			return media.Packet{}, err
		}
		if _, err := io.ReadFull(rd.rs, data); err != nil {
			return media.Packet{}, unexpected(err)
		}
		return rd.packet(ts, s, data), nil
	}
	return media.Packet{}, io.EOF
}

func (rd *Reader) packet(ts *trackState, s sample, data []byte) media.Packet {
	if !ts.dtsFixed {
		ts.dtsFixed = true
		for _, x := range ts.runs {
			ts.dtsShift = max(ts.dtsShift, -int64(x.cts))
		}
	}
	return media.Packet{
		Track:    rd.tracks[ts.idx].ID,
		DTS:      s.dts - ts.shift - ts.dtsShift,
		PTS:      s.dts + int64(s.cts) - ts.shift,
		Duration: int64(s.dur),
		Key:      s.key,
		Data:     data,
		Pos:      s.off,
	}
}

// readStream reads fragments from a non-seekable input.
func (rd *Reader) readStream() (media.Packet, error) {
	for {
		if ts, s, ok := rd.pending.peek(); ok {
			if s.off < rd.pos {
				rd.pending.drop()
				continue // overlapping or backwards data: skip
			}
			if err := rd.skipTo(s.off); err != nil {
				return media.Packet{}, eofOK(err)
			}
			if int64(s.size) > rd.maxSample {
				return media.Packet{}, ErrTooLarge
			}
			// Grown as it is read: a sample can say more than the stream
			// holds.
			data, err := rd.payload(box{data: s.off, size: int64(s.size)}, rd.maxSample)
			if err != nil {
				return media.Packet{}, eofOK(err)
			}
			rd.pending.drop()
			return rd.packet(ts, s, data), nil
		}
		if rd.scanDone {
			return media.Packet{}, io.EOF
		}
		// Find the next moof.
		b, err := rd.header(max(rd.scanPos, rd.pos))
		if err != nil {
			rd.scanDone = true
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return media.Packet{}, io.EOF
			}
			return media.Packet{}, err
		}
		if b.typ == "moof" {
			if err := rd.streamMoof(b); err != nil {
				return media.Packet{}, err
			}
			continue
		}
		if b.size < 0 {
			rd.scanDone = true
			continue
		}
		rd.scanPos = b.data + b.size
	}
}

func (rd *Reader) streamMoof(b box) error {
	p, err := rd.payload(b, rd.maxMoof)
	if err != nil {
		return err
	}
	rd.scanPos = b.data + b.size
	var added []runRef
	if rd.size < 0 {
		// An unbounded stream has no file size to cap the total, so the
		// bare-sample budget applies to one fragment at a time.
		rd.bareSamples = 0
	}
	// Drop samples already returned so memory stays flat. The arrays go
	// too: fragments that each fill another track would add up.
	rd.pending = queue{}
	for _, ts := range rd.ti {
		ts.runs, ts.count, ts.other = nil, 0, nil
	}
	rd.tableSamples = 0
	if err := rd.parseMoof(p, b.start, &added); err != nil {
		return err
	}
	rd.pending = newQueue(added)
	// The next box scan starts after the data the fragment refers to.
	for _, a := range added {
		r := a.run()
		if e := r.off + int64(r.n)*int64(r.size); e > rd.scanPos {
			rd.scanPos = e
		}
	}
	return nil
}

func eofOK(err error) error {
	if err == io.ErrUnexpectedEOF {
		return io.EOF
	}
	return err
}

// Seek moves to the last sync sample at or before t on the given track
// (0: the first video track, else the first track). For audio t is
// presentation time, so the edit list offset is added, and a t less than
// 0 reaches the samples that the edit list hides. The next packet is that
// sample; packets of other tracks stored after it follow.
func (rd *Reader) Seek(track int, t time.Duration) error {
	if rd.rs == nil {
		return errors.New("mp4: Seek needs an io.ReadSeeker")
	}
	var ts *trackState
	for _, x := range rd.ti {
		tr := rd.tracks[x.idx]
		if (track == 0 && tr.Kind == media.KindVideo) || tr.ID == track {
			ts = x
			break
		}
	}
	if ts == nil && track == 0 && len(rd.ti) > 0 {
		ts = rd.ti[0]
	}
	if ts == nil {
		return errors.New("mp4: no such track")
	}
	tr := rd.tracks[ts.idx]
	t = seekat.Before(t, tr.SeekPreroll)
	target := media.FromDuration(t, int64(ts.timescale)) + ts.shift
	if tr.Kind == media.KindAudio && tr.SampleRate > 0 {
		target += tr.CodecDelay * int64(ts.timescale) / int64(tr.SampleRate)
	}
	// The last sync sample that is not after the target, up to the first
	// decode time after it.
	best, at := -1, uint32(0) // the run and the sample in it
	for i := range ts.runs {
		r := &ts.runs[i]
		n, first := int(r.n), int(r.first)
		// The first sample with a decode time after the target, and the
		// samples with a presentation time up to it.
		past := sort.Search(n, func(k int) bool { return r.dts+int64(k)*int64(r.dur) > target })
		upTo := sort.Search(n, func(k int) bool { return r.dts+int64(k)*int64(r.dur)+int64(r.cts) > target })
		k := min(past, upTo) - 1
		for k >= 0 && !ts.isKey(first+k) {
			k--
		}
		if k >= 0 {
			best, at = i, uint32(k)
		}
		if past < n {
			// It can be that one itself, or a later one if there is none yet.
			for k := past; k < upTo && (k == past || best < 0); k++ {
				if ts.isKey(first + k) {
					best, at = i, uint32(k)
				}
			}
			if best >= 0 {
				break
			}
		}
	}
	switch {
	case ts.count == 0:
		rd.order.end()
	case best < 0:
		rd.order.seek(ts, 0, 0)
	default:
		rd.order.seek(ts, best, at)
	}
	return nil
}
