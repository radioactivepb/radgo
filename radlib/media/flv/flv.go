// Package flv reads FLV files (Flash Video), as recorders of live streams
// still write them, with the codecs of the first FLV and those that
// enhanced RTMP added.
//
// Reader implements media.Demuxer and media.Seeker. It reads one video and
// one sound track: H.264 and H.265 as MP4 has them (with an avcC or hvcC
// record), AV1, VP9 and VP8, AAC with its AudioSpecificConfig, MP3, AC-3,
// E-AC-3, Opus, FLAC and PCM. The older codecs of Flash (Sorenson H.263,
// VP6, its screen codecs, its ADPCM, Nellymoser, Speex and G.711) are
// listed and their packets given as the file has them. Package media/speex
// decodes the Speex and media/wav the G.711 ("alaw" and "ulaw"); nothing
// here decodes the others. Messages with several tracks in them are left
// out, and a change of a codec's setup later in the file is not passed on.
//
// Seek uses the list of key frames that many programs put in the file's
// metadata, and reads the file's tags in order where there is none.
//
// An encrypted file is not read: the error matches media.ErrUnsupported.
//
// Files are hostile input: ReaderOptions bounds what one may take.
//
// # Status
//
// Experimental: new in 1.3.
package flv

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

// Errors the reader returns, possibly wrapped.
var (
	ErrFormat = errors.New("flv: malformed file")
	// ErrTooLarge is for data over the reader's limits. It matches
	// media.ErrTooLarge.
	ErrTooLarge = errs.Kind("flv: too large", media.ErrTooLarge)
	// ErrEncrypted is for an encrypted file. It matches
	// media.ErrUnsupported.
	ErrEncrypted = errs.Kind("flv: an encrypted file", media.ErrUnsupported)
)

// Limits used when the matching field of ReaderOptions is zero.
const (
	DefaultProbe     = 8 << 20  // bytes read to find the tracks
	DefaultMaxPacket = 16 << 20 // bytes of one packet, the most a tag holds
)

// ReaderOptions changes how a Reader reads. A nil *ReaderOptions, or a zero or
// negative field, means the default.
type ReaderOptions struct {
	// Probe bounds how far into the file NewReader looks for the setup of
	// its tracks.
	Probe int64
	// MaxPacket bounds the data of one packet.
	MaxPacket int64
}

// The IDs of the two tracks.
const (
	videoID = 1
	audioID = 2
)

const (
	timescale = 1000 // FLV counts in milliseconds

	tagAudio  = 8
	tagVideo  = 9
	tagScript = 18

	headerSize = 11
	// maxIndex bounds the places that Seek remembers.
	maxIndex = 1 << 20
)

// tag is the header of one tag.
type tag struct {
	kind      byte
	encrypted bool
	size      int
	time      int64
	pos       int64
}

// entry is a place that Seek can go to.
type entry struct{ time, pos int64 }

// Reader reads an FLV file.
type Reader struct {
	// Title is the title the metadata gives, or "".
	Title string

	r    io.Reader
	rs   io.ReadSeeker
	br   *bufio.Reader
	base int64 // where the file begins in r
	off  int64 // of the next byte of br, from base
	size int64 // -1 if unknown

	first int64 // of the first tag

	tracks []media.Track
	video  int // index in tracks, or -1
	audio  int

	queue []media.Packet
	eof   bool
	fail  error

	start    int64 // the time that is 0
	duration time.Duration
	meta     metadata

	// The places found by reading on from the first tag, per track.
	index   [2][]entry
	scanned int64 // how far that has come
	done    bool  // it has reached the end

	maxPacket int
}

var (
	_ media.Demuxer = (*Reader)(nil)
	_ media.Seeker  = (*Reader)(nil)
)

// NewReader reads the beginning of an FLV file from r. Given an
// io.ReadSeeker, the file also has a Duration, packets say where they are
// (Pos) and Seek works.
func NewReader(r io.Reader) (*Reader, error) { return NewReaderOptions(r, nil) }

// NewReaderOptions is NewReader with options.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	var o ReaderOptions
	if opt != nil {
		o = *opt
	}
	if o.Probe <= 0 {
		o.Probe = DefaultProbe
	}
	if o.MaxPacket <= 0 {
		o.MaxPacket = DefaultMaxPacket
	}
	rd := &Reader{r: r, size: -1, video: -1, audio: -1, maxPacket: int(min(o.MaxPacket, 1<<30))}
	if rs, ok := r.(io.ReadSeeker); ok {
		if at, err := rs.Seek(0, io.SeekCurrent); err == nil {
			end, err := rs.Seek(0, io.SeekEnd)
			if err != nil {
				return nil, err
			}
			if _, err := rs.Seek(at, io.SeekStart); err != nil {
				return nil, err
			}
			rd.rs, rd.base, rd.size = rs, at, end-at
		}
	}
	rd.br = bufio.NewReaderSize(r, 64<<10)
	var h [9]byte
	if _, err := io.ReadFull(rd.br, h[:]); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			err = fmt.Errorf("%w: no FLV header", ErrFormat)
		}
		return nil, err
	}
	start := binary.BigEndian.Uint32(h[5:])
	if string(h[:3]) != "FLV" || start < 9 || start > 1<<16 {
		return nil, fmt.Errorf("%w: no FLV header", ErrFormat)
	}
	rd.off = 9
	rd.discard(int(start) - 9 + 4) // and the size of the tag before the first
	rd.first, rd.scanned = rd.off, rd.off
	if err := rd.probe(h[4], o.Probe); err != nil {
		return nil, err
	}
	if rd.rs != nil {
		if err := rd.measure(); err != nil {
			return nil, err
		}
	}
	if rd.duration <= 0 {
		rd.duration = seconds(rd.meta.duration)
	}
	for i := range rd.tracks {
		rd.tracks[i].Duration = media.FromDuration(rd.duration, timescale)
	}
	return rd, nil
}

// seconds turns a number of the metadata into a time, or 0 for one that
// makes no sense.
func seconds(s float64) time.Duration {
	if !(s > 0 && s < math.MaxInt32) {
		return 0
	}
	return time.Duration(s * float64(time.Second))
}

// Tracks returns the file's tracks: the video has ID 1 and the sound ID 2.
// Do not change the slice.
func (rd *Reader) Tracks() []media.Track { return rd.tracks }

// Duration returns how long the file plays, or 0 if that cannot be told.
func (rd *Reader) Duration() time.Duration { return rd.duration }

// probe reads until the tracks that the header announces have their setup.
func (rd *Reader) probe(flags byte, limit int64) error {
	ready := func() bool {
		for _, t := range rd.tracks {
			switch t.Codec {
			case media.CodecH264, media.CodecH265, media.CodecAAC:
				if t.CodecPrivate == nil {
					return false
				}
			}
		}
		return !(flags&1 != 0 && rd.video < 0) && !(flags&4 != 0 && rd.audio < 0) && len(rd.tracks) > 0
	}
	size := 0
	for tags := 0; !rd.eof && rd.fail == nil && rd.off < limit && size < 64<<20 && tags < 1<<16 &&
		(!ready() || len(rd.queue) == 0); tags++ {
		n := len(rd.queue)
		if err := rd.step(); err != nil {
			return err
		}
		for _, p := range rd.queue[min(n, len(rd.queue)):] {
			size += len(p.Data)
		}
	}
	if errors.Is(rd.fail, ErrEncrypted) {
		return rd.fail
	}
	if len(rd.tracks) == 0 {
		return fmt.Errorf("%w: no streams", ErrFormat)
	}
	for i, p := range rd.queue {
		if i == 0 || p.DTS < rd.start {
			rd.start = p.DTS
		}
	}
	if rd.video >= 0 {
		t := &rd.tracks[rd.video]
		if t.Width == 0 && rd.meta.width >= 1 && rd.meta.width < 1<<16 && rd.meta.height >= 1 && rd.meta.height < 1<<16 {
			t.Width, t.Height = int(rd.meta.width), int(rd.meta.height)
		}
		if rd.meta.frameRate > 0 && rd.meta.frameRate < 1000 {
			t.FrameRate = rd.meta.frameRate
		}
	}
	return nil
}

// ReadPacket returns the next packet in file order, or io.EOF. Times are in
// milliseconds from the first one of the file.
func (rd *Reader) ReadPacket() (media.Packet, error) {
	for {
		if len(rd.queue) > 0 {
			p := rd.queue[0]
			rd.queue = rd.queue[1:]
			p.PTS -= rd.start
			p.DTS -= rd.start
			return p, nil
		}
		if rd.fail != nil {
			err := rd.fail
			if !errors.Is(err, ErrEncrypted) {
				rd.fail = nil
			}
			return media.Packet{}, err
		}
		if rd.eof {
			return media.Packet{}, io.EOF
		}
		if err := rd.step(); err != nil {
			return media.Packet{}, err
		}
	}
}

// discard skips n bytes, or what is left.
func (rd *Reader) discard(n int) {
	m, _ := rd.br.Discard(n)
	rd.off += int64(m)
}

// header reads a tag's header. It reports whether it can be one.
func header(b []byte) (t tag, ok bool) {
	t.kind, t.encrypted = b[0]&0x1f, b[0]&0x20 != 0
	t.size = int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	t.time = int64(b[7])<<24 | int64(b[4])<<16 | int64(b[5])<<8 | int64(b[6])
	ok = b[0]&0xc0 == 0 && (t.kind == tagAudio || t.kind == tagVideo || t.kind == tagScript) &&
		b[8] == 0 && b[9] == 0 && b[10] == 0
	return t, ok
}

// next returns the header of the next tag, whose data is then to be read or
// skipped. Damaged stretches are skipped.
func (rd *Reader) next() (tag, error) {
	lost := false
	for {
		b, err := rd.br.Peek(headerSize)
		if len(b) < headerSize {
			if err == nil || err == io.ErrUnexpectedEOF {
				err = io.EOF
			}
			return tag{}, err
		}
		t, ok := header(b)
		if ok && lost {
			// Believe a header found by searching only if the size that
			// follows the tag agrees.
			end := headerSize + t.size
			if end+4 > rd.br.Size() {
				ok = false
			} else {
				whole, _ := rd.br.Peek(end + 4)
				ok = len(whole) == end+4 && binary.BigEndian.Uint32(whole[end:]) == uint32(end)
				b = whole
			}
		}
		if ok {
			t.pos = rd.off
			rd.discard(headerSize)
			return t, nil
		}
		lost = true
		rd.discard(1)
	}
}

// step reads the next tag.
func (rd *Reader) step() error {
	t, err := rd.next()
	if err != nil {
		if err == io.EOF {
			rd.eof = true
			return nil
		}
		return err
	}
	if t.size > rd.maxPacket {
		rd.discard(t.size + 4)
		rd.fail = fmt.Errorf("%w: a tag of %d bytes", ErrTooLarge, t.size)
		return nil
	}
	data := make([]byte, t.size)
	n, err := io.ReadFull(rd.br, data)
	rd.off += int64(n)
	if err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			rd.eof = true // the file ends in the middle of the tag
			return nil
		}
		return err
	}
	rd.discard(4)
	if t.encrypted {
		rd.fail = ErrEncrypted
		return nil
	}
	switch t.kind {
	case tagVideo:
		rd.videoTag(t, data)
	case tagAudio:
		rd.audioTag(t, data)
	case tagScript:
		if m, ok := parseMetadata(data); ok && rd.meta.times == nil && rd.meta.duration == 0 {
			rd.meta, rd.Title = m, m.title
		}
	}
	return nil
}

// track returns the track of a kind with that codec, adding it when it is
// the first of its kind, or nil for data of another codec.
func (rd *Reader) track(video bool, codec string) *media.Track {
	i, id, kind := &rd.audio, audioID, media.KindAudio
	if video {
		i, id, kind = &rd.video, videoID, media.KindVideo
	}
	if *i < 0 {
		*i = len(rd.tracks)
		rd.tracks = append(rd.tracks, media.Track{ID: id, Kind: kind, Codec: codec, Timescale: timescale})
	}
	if t := &rd.tracks[*i]; t.Codec == codec {
		return t
	}
	return nil
}

func (rd *Reader) packet(t tag, track int, data []byte, cts int64, key bool) {
	rd.queue = append(rd.queue, media.Packet{
		Track: track, PTS: t.time + cts, DTS: t.time, Key: key, Pos: t.pos, Data: data,
	})
}

// Seek moves to the last key frame at or before t on the track with that ID
// (0: the video track, or else the sound). The next ReadPacket returns it,
// or for sound the packet of the other track that the file has before it.
// It needs an io.ReadSeeker.
func (rd *Reader) Seek(track int, t time.Duration) error {
	if rd.rs == nil {
		return errors.New("flv: Seek needs an io.ReadSeeker")
	}
	i := rd.audio
	if track == videoID || track == 0 && rd.video >= 0 {
		i = rd.video
	}
	if i < 0 || track != 0 && rd.tracks[i].ID != track {
		return errors.New("flv: no such track")
	}
	target := rd.start + media.FromDuration(max(t, 0), timescale)
	pos, ok, err := rd.fromList(rd.tracks[i].Kind, target)
	if err != nil {
		return err
	}
	if !ok {
		if pos, err = rd.fromScan(rd.tracks[i].ID-1, target); err != nil {
			return err
		}
	}
	if err := rd.jump(pos); err != nil {
		return err
	}
	rd.queue, rd.eof, rd.fail = rd.queue[:0], false, nil
	return nil
}

// fromList takes the place from the metadata's list of key frames, if it has
// one and the tag there is what it says.
func (rd *Reader) fromList(kind media.Kind, target int64) (pos int64, ok bool, err error) {
	times, places := rd.meta.times, rd.meta.places
	if kind != media.KindVideo || len(times) == 0 || len(times) != len(places) {
		return 0, false, nil
	}
	// The list's times are seconds, on the file's own clock.
	i, _ := slices.BinarySearch(times, float64(target)/timescale+0.0005)
	if i == 0 {
		return 0, false, nil
	}
	at, when := places[i-1], times[i-1]*timescale
	if !(at >= float64(rd.first) && at < float64(rd.size-headerSize)) || i == len(times) && float64(target)-when > 30*timescale {
		return 0, false, nil // a list that stops early
	}
	pos = int64(at)
	if err := rd.jump(pos); err != nil {
		return 0, false, err
	}
	b, _ := rd.br.Peek(headerSize + 1)
	if len(b) <= headerSize {
		return 0, false, nil
	}
	t, ok := header(b)
	b, _ = rd.br.Peek(min(headerSize+t.size, headerSize+8))
	ok = ok && t.kind == tagVideo && begins(t.kind, b[headerSize:]) && math.Abs(float64(t.time)-when) <= 100
	return pos, ok, nil
}

// fromScan reads on through the tags until one is after target, and returns
// where the last key one of the track before it is.
func (rd *Reader) fromScan(slot int, target int64) (int64, error) {
	list := rd.index[slot]
	if !rd.done && (len(list) == 0 || list[len(list)-1].time <= target) {
		if err := rd.jump(rd.scanned); err != nil {
			return 0, err
		}
		for {
			t, err := rd.next()
			if err == io.EOF {
				rd.done = true
				break
			}
			if err != nil {
				return 0, err
			}
			b, _ := rd.br.Peek(min(t.size, 8))
			key := begins(t.kind, b)
			past := false
			if key && (t.kind == tagVideo || t.kind == tagAudio) {
				k := 0
				if t.kind == tagAudio {
					k = 1
				}
				if len(rd.index[k]) < maxIndex {
					rd.index[k] = append(rd.index[k], entry{t.time, t.pos})
				}
				past = k == slot && t.time > target
			}
			if err := rd.skip(int64(t.size) + 4); err != nil {
				return 0, err
			}
			rd.scanned = rd.off
			if past {
				break
			}
		}
		list = rd.index[slot]
	}
	i, _ := slices.BinarySearchFunc(list, target, func(e entry, t int64) int {
		if e.time <= t {
			return -1
		}
		return 1
	})
	switch {
	case i > 0:
		return list[i-1].pos, nil
	case len(list) > 0:
		return list[0].pos, nil
	}
	return rd.first, nil
}

// begins reports whether a tag whose data starts with b holds a packet that
// decoding can begin with: a key picture, or sound; not a codec's setup or a
// mark of the end.
func begins(kind byte, b []byte) bool {
	if len(b) == 0 {
		return false
	}
	switch {
	case kind == tagVideo && b[0]&0x80 != 0:
		t := b[0] & 0x0f
		return b[0]>>4&7 == 1 && (t == codedFrames || t == framesNoCTS || t == modEx)
	case kind == tagVideo:
		id := b[0] & 0x0f
		return b[0]>>4 == 1 && (id != 7 && id != 12 || len(b) > 1 && b[1] == 1)
	case kind == tagAudio && b[0]>>4 == 9:
		return b[0]&0x0f == codedFrames
	case kind == tagAudio:
		return b[0]>>4 != 10 || len(b) > 1 && b[1] == 1
	}
	return false
}

// skip passes over n bytes of a seekable file.
func (rd *Reader) skip(n int64) error {
	if n <= int64(rd.br.Buffered()) {
		rd.discard(int(n))
		return nil
	}
	return rd.jump(rd.off + n)
}

// jump continues at off.
func (rd *Reader) jump(off int64) error {
	if _, err := rd.rs.Seek(rd.base+off, io.SeekStart); err != nil {
		return err
	}
	rd.br.Reset(rd.r)
	rd.off = off
	return nil
}

// measure finds how long the file is from its last tags, and leaves the
// reader where it was.
func (rd *Reader) measure() error {
	resume := rd.off
	last := int64(-1)
	// Each tag is followed by its size, so the end of a whole file leads
	// back to its last tags.
	end := rd.size
	for range 16 {
		var n [4]byte
		if end-4 < rd.first {
			break
		}
		if err := rd.jump(end - 4); err != nil {
			return err
		}
		if _, err := io.ReadFull(rd.br, n[:]); err != nil {
			break
		}
		at := end - 4 - int64(binary.BigEndian.Uint32(n[:]))
		if at < rd.first || at > end-4-headerSize {
			break
		}
		if err := rd.jump(at); err != nil {
			return err
		}
		b, _ := rd.br.Peek(headerSize)
		if len(b) < headerSize {
			break
		}
		t, ok := header(b)
		if !ok || at+headerSize+int64(t.size) != end-4 {
			break
		}
		if t.kind != tagScript {
			last = max(last, t.time)
		}
		end = at
	}
	if last >= 0 {
		d := last - rd.start
		if rd.video >= 0 {
			if r := rd.tracks[rd.video].FrameRate; r >= 1 {
				d += int64(timescale/r + 0.5)
			}
		}
		rd.duration = media.ToDuration(max(d, 0), timescale)
	}
	return rd.jump(resume)
}
