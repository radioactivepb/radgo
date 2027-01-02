package matroska

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/media"
)

// Writer multiplexes tracks into a Matroska or WebM file.
//
// Packet timestamps are in each track's Timescale (Track.Timescale; 0
// means 1000, milliseconds). Packets should be written in roughly
// increasing PTS order across tracks; a new cluster starts at a video key
// frame once the current one holds ClusterDuration, and always before a
// block's offset would leave the 16-bit range.
type Writer struct {
	w      io.Writer
	ws     io.WriteSeeker // nil for live output
	base   int64          // ws offset where the file starts
	tracks []wtrack
	// ClusterDuration is the target length of a cluster in milliseconds:
	// 0 or negative means 2000 with video and 5000 for audio-only files.
	// Set it before the first packet.
	ClusterDuration int64
	// WritingApp is stored in the segment info.
	WritingApp string
	// Title is stored in the segment info.
	Title string

	started            bool
	closed             bool
	off                int64 // bytes written
	segData            int64 // offset of the segment payload
	segSizeAt          int64
	seekAt             int64 // offset of the reserved SeekHead
	durAt              int64 // offset of the Duration float payload
	infoPos, tracksPos int64
	maxEnd             int64 // ms
	hasVideo           bool

	cluster []byte // buffered cluster body
	cTime   int64  // cluster timestamp (ms)
	cOpen   bool
	cKey    bool // cluster starts with a video key frame
	cues    []wcue

	// For MPEG-4, see hold.
	reorders  bool // there is such a track
	held      []media.Packet
	first     int // how many packets were held before held[0]
	heldBytes int
}

type wtrack struct {
	t         media.Track
	num       uint64
	scale     int64 // ticks per second of packet timestamps
	timedText bool  // the packets are MP4's timed text
	times     int   // of an MPEG-4 track: timesUnknown and so on
	waits     int   // 1 + the number of the picture that is held for its B pictures, or 0
}

type wcue struct {
	time  int64
	track uint64
	pos   int64 // cluster offset relative to the segment payload
}

const seekHeadReserve = 160

// NewWriter returns a Writer for w. With an io.WriteSeeker it writes a
// complete file (Cues, SeekHead, duration) on Close; otherwise a live
// stream.
func NewWriter(w io.Writer) *Writer {
	mw := &Writer{w: w, WritingApp: "radlib-go"}
	if ws, ok := w.(io.WriteSeeker); ok {
		if b, err := ws.Seek(0, io.SeekCurrent); err == nil {
			mw.ws, mw.base = ws, b
		}
	}
	return mw
}

// AddTrack adds a track and returns the number packets must use. The
// codec's setup data goes in CodecPrivate, as media.Track describes;
// Opus tracks without one get an OpusHead built from Channels and
// CodecDelay.
func (w *Writer) AddTrack(t media.Track) (int, error) {
	if w.started {
		return 0, errors.New("matroska: AddTrack after the first packet")
	}
	if t.Kind == media.KindUnknown {
		switch t.Codec {
		case media.CodecAV1, media.CodecVP8, media.CodecVP9, media.CodecH264, media.CodecH265, media.CodecTheora, media.CodecMPEG1, media.CodecMPEG2, media.CodecMPEG4, media.CodecMJPEG:
			t.Kind = media.KindVideo
		case media.CodecWebVTT, media.CodecText, media.CodecASS, media.CodecPGS, media.CodecVobSub, media.CodecDVBSub:
			t.Kind = media.KindSubtitle
		default:
			t.Kind = media.KindAudio
		}
	}
	if t.Codec == media.CodecOpus && len(t.CodecPrivate) < 19 {
		if t.Channels < 1 || t.Channels > 2 {
			return 0, errors.New("matroska: Opus with more than 2 channels needs an OpusHead")
		}
		pre := t.CodecDelay
		if pre == 0 {
			pre = 312
		}
		t.CodecDelay = pre
		h := []byte("OpusHead")
		h = append(h, 1, byte(t.Channels))
		h = binary.LittleEndian.AppendUint16(h, uint16(pre))
		h = binary.LittleEndian.AppendUint32(h, 48000)
		h = append(h, 0, 0, 0)
		t.CodecPrivate = h
		if t.SeekPreroll == 0 {
			t.SeekPreroll = 80000000
		}
	}
	if t.Codec == media.CodecPCM && t.PCM.Signed && t.PCM.BitsPerSample <= 8 {
		return 0, fmt.Errorf("matroska: 8-bit PCM is unsigned here: %w", media.ErrUnsupported)
	}
	scale := t.Timescale
	if scale <= 0 {
		scale = 1000
	}
	if t.Kind == media.KindVideo {
		w.hasVideo = true
	}
	// MP4's timed text, as mp4.Reader gives it: the track becomes one of
	// plain text, without its sample entry, and every packet loses the
	// length before its text and the styles after it.
	timed := t.Codec == media.CodecText && len(t.CodecPrivate) >= 8 &&
		(string(t.CodecPrivate[4:8]) == "tx3g" || string(t.CodecPrivate[4:8]) == "text")
	if timed {
		t.CodecPrivate = nil
	}
	w.reorders = w.reorders || t.Codec == media.CodecMPEG4
	w.tracks = append(w.tracks, wtrack{t: t, num: uint64(len(w.tracks) + 1), scale: scale, timedText: timed})
	return len(w.tracks), nil
}

func (w *Writer) write(b []byte) error {
	n, err := w.w.Write(b)
	w.off += int64(n)
	return err
}

func (w *Writer) docType() string {
	for _, t := range w.tracks {
		switch t.t.Codec {
		case media.CodecVP8, media.CodecVP9, media.CodecAV1, media.CodecOpus, media.CodecVorbis, media.CodecWebVTT:
		default:
			return "matroska"
		}
	}
	return "webm"
}

func (w *Writer) start() error {
	w.started = true
	if w.ClusterDuration <= 0 {
		w.ClusterDuration = 2000
		if !w.hasVideo {
			w.ClusterDuration = 5000
		}
	}
	var h ElementWriter
	dt := w.docType()
	h.Master(idEBML, func(e *ElementWriter) {
		e.Uint(idEBMLVersion, 1)
		e.Uint(idEBMLReadVersion, 1)
		e.Uint(idEBMLMaxIDLength, 4)
		e.Uint(idEBMLMaxSizeLength, 8)
		e.String(idDocType, dt)
		e.Uint(idDocTypeVersion, 4)
		e.Uint(idDocTypeReadVersion, 2)
	})
	h.Buf = appendID(h.Buf, idSegment)
	w.segSizeAt = int64(len(h.Buf))
	h.Buf = appendSize(h.Buf, UnknownSize, 8)
	w.segData = int64(len(h.Buf))
	if w.ws != nil {
		w.seekAt = int64(len(h.Buf))
		h.Void(seekHeadReserve)
	}
	w.infoPos = int64(len(h.Buf)) - w.segData
	var info ElementWriter
	info.Uint(idTimestampScale, 1000000)
	info.String(idMuxingApp, "radlib-go")
	info.String(idWritingApp, w.WritingApp)
	if w.Title != "" {
		info.String(idTitle, w.Title)
	}
	if w.ws != nil {
		info.Buf = appendID(info.Buf, idDuration)
		info.Buf = appendSize(info.Buf, 8, 0)
		w.durAt = int64(len(h.Buf)) + int64(len(appendSize(appendID(nil, idInfo), int64(len(info.Buf)+8), 0))) + int64(len(info.Buf))
		info.Buf = append(info.Buf, 0, 0, 0, 0, 0, 0, 0, 0)
	}
	h.Bytes(idInfo, info.Buf)
	w.tracksPos = int64(len(h.Buf)) - w.segData
	h.Master(idTracks, func(e *ElementWriter) {
		for _, t := range w.tracks {
			e.Master(idTrackEntry, func(e *ElementWriter) { w.trackEntry(e, t) })
		}
	})
	return w.write(h.Buf)
}

func (w *Writer) trackEntry(e *ElementWriter, wt wtrack) {
	t := wt.t
	e.Uint(idTrackNumber, wt.num)
	e.Uint(idTrackUID, rand.Uint64()>>1|1)
	typ := uint64(2)
	switch t.Kind {
	case media.KindVideo:
		typ = 1
	case media.KindSubtitle:
		typ = 0x11
	case media.KindData:
		typ = 0x21
	}
	e.Uint(idTrackType, typ)
	if !t.Default {
		e.Uint(idFlagDefault, 0)
	}
	if t.Forced {
		e.Uint(idFlagForced, 1)
	}
	e.Uint(idFlagLacing, 0)
	if t.Name != "" {
		e.String(idName, t.Name)
	}
	if t.Language != "" {
		if len(t.Language) == 3 {
			e.String(idLanguage, t.Language)
		} else {
			e.String(idLanguageBCP47, t.Language)
		}
	} else {
		e.String(idLanguage, "und")
	}
	e.String(idCodecID, codecID(t))
	if codecID(t) == "A_WAVPACK4" {
		// Its packets may carry the correction of hybrid sound.
		e.Uint(idMaxBlockAddID, 1)
	}
	if len(t.CodecPrivate) > 0 && t.Codec != media.CodecMJPEG {
		e.Bytes(idCodecPrivate, t.CodecPrivate)
	}
	if t.CodecDelay > 0 && t.SampleRate > 0 || t.CodecDelay > 0 && t.Codec == media.CodecOpus {
		rate := int64(t.SampleRate)
		if t.Codec == media.CodecOpus {
			rate = 48000
		}
		e.Uint(idCodecDelay, uint64(rescale(t.CodecDelay, 1e9, rate)))
	}
	if t.SeekPreroll > 0 {
		e.Uint(idSeekPreRoll, uint64(t.SeekPreroll))
	}
	if t.Kind == media.KindVideo && t.FrameRate > 0 {
		e.Uint(idDefaultDuration, uint64(1e9/t.FrameRate+0.5))
	}
	switch t.Kind {
	case media.KindVideo:
		e.Master(idVideo, func(e *ElementWriter) {
			e.Uint(idPixelWidth, uint64(t.Width))
			e.Uint(idPixelHeight, uint64(t.Height))
			if f := t.CodecPrivate; t.Codec == media.CodecMJPEG && len(f) == 2 && f[0] == 2 {
				e.Uint(idFlagInterlaced, 1)
				if f[1] == 1 || f[1] == 6 { // the others aren't QuickTime's
					e.Uint(idFieldOrder, uint64(f[1]))
				}
			}
			if t.DisplayWidth > 0 && t.DisplayHeight > 0 {
				e.Uint(idDisplayWidth, uint64(t.DisplayWidth))
				e.Uint(idDisplayHeight, uint64(t.DisplayHeight))
			}
			c := t.Color
			if c != (media.ColorInfo{}) {
				e.Master(idColour, func(e *ElementWriter) {
					if c.Matrix != 0 {
						e.Uint(idMatrixCoeffs, uint64(c.Matrix))
					}
					if c.BitDepth != 0 {
						e.Uint(idBitsPerChannel, uint64(c.BitDepth))
					}
					if c.FullRange {
						e.Uint(idRange, 2)
					} else {
						e.Uint(idRange, 1)
					}
					if c.Transfer != 0 {
						e.Uint(idTransferChar, uint64(c.Transfer))
					}
					if c.Primaries != 0 {
						e.Uint(idPrimaries, uint64(c.Primaries))
					}
				})
			}
		})
	case media.KindAudio:
		e.Master(idAudio, func(e *ElementWriter) {
			rate := t.SampleRate
			if rate == 0 {
				rate = 48000
			}
			e.Float(idSamplingFrequency, float64(rate))
			ch := t.Channels
			if ch == 0 {
				ch = 2
			}
			e.Uint(idChannels, uint64(ch))
			if t.PCM.BitsPerSample > 0 {
				e.Uint(idBitDepth, uint64(t.PCM.BitsPerSample))
			}
		})
	}
}

// WritePacket adds a frame. The Duration of a subtitle or data packet is
// stored (as a BlockGroup's BlockDuration); audio and video durations
// come from the codec or the track's frame rate. A packet may have a negative PTS (frames
// before the start of an edit, for example) down to 32.768 seconds before
// 0; an earlier PTS is an error.
//
// The packets of an MP4 timed text track (a tx3g or QuickTime text track from
// mp4.Reader) are written as plain UTF-8 text; those without text, which MP4
// has in the pauses, are left out.
//
// MPEG-4 video from AVI and V_MS/VFW/FOURCC tracks has the times of decoding.
// Where a B picture shows that, the Writer puts the times in the order of
// showing. To see it, it holds a picture of such a track, and what comes after
// it, until the next I or P picture or Close: an error of writing can come from
// a later call.
func (w *Writer) WritePacket(p media.Packet) error {
	if w.closed {
		return errors.New("matroska: write after Close")
	}
	if p.Track < 1 || p.Track > len(w.tracks) {
		return errors.New("matroska: unknown track")
	}
	if !w.started {
		if err := w.start(); err != nil {
			return err
		}
	}
	if w.reorders {
		return w.hold(p)
	}
	return w.writePacket(p)
}

// writePacket puts a packet of a known track into the cluster.
func (w *Writer) writePacket(p media.Packet) error {
	wt := &w.tracks[p.Track-1]
	if wt.timedText {
		if p.Data = timedText(p.Data); len(p.Data) == 0 {
			return nil
		}
	}
	ms := floorDiv(p.PTS*1000, wt.scale)
	dur := p.Duration * 1000 / wt.scale
	isVideo := wt.t.Kind == media.KindVideo
	newCluster := !w.cOpen ||
		ms-w.cTime > math.MaxInt16 || ms-w.cTime < math.MinInt16 ||
		(ms-w.cTime >= w.ClusterDuration && (!w.hasVideo || isVideo && p.Key)) ||
		ms-w.cTime >= 4*w.ClusterDuration
	if newCluster && ms < math.MinInt16 {
		// A cluster timestamp cannot be negative, so a block before 0
		// is stored as a negative offset from a cluster at 0.
		return fmt.Errorf("matroska: packet PTS %d is more than 32.768 s before 0", p.PTS)
	}
	if newCluster {
		if err := w.flushCluster(); err != nil {
			return err
		}
		w.cOpen = true
		w.cTime = max(ms, 0) // the stored Timestamp; blocks before 0 get negative offsets
	}
	if (isVideo && p.Key && (len(w.cues) == 0 || w.cues[len(w.cues)-1].pos != w.off-w.segData || w.cues[len(w.cues)-1].track != wt.num)) ||
		(!w.hasVideo && newCluster) {
		w.cues = append(w.cues, wcue{time: ms, track: wt.num, pos: w.off - w.segData})
	}
	rel := ms - w.cTime
	var blk []byte
	blk = appendSize(blk, int64(wt.num), 0)
	blk = append(blk, byte(rel>>8), byte(rel))
	// Opus end trimming needs a BlockGroup with DiscardPadding; other
	// short audio and video packets need nothing (decoders know their
	// frame sizes).
	trim := int64(0)
	if wt.t.Codec == media.CodecOpus && p.Duration > 0 {
		full := opusSamples(p.Data)
		if full > 0 {
			trim = (full*wt.scale/48000 - p.Duration) * 1e9 / wt.scale
		}
	}
	// Subtitle and data blocks have no frame size or default duration to
	// derive a duration from, so theirs is stored as BlockDuration.
	keepDur := dur > 0 && wt.t.Kind != media.KindVideo && wt.t.Kind != media.KindAudio
	if trim > 0 || keepDur || len(p.Additional) > 0 {
		flags := byte(0)
		if p.Discard {
			flags |= 0x08
		}
		blk = append(blk, flags)
		blk = append(blk, p.Data...)
		var g ElementWriter
		g.Bytes(idBlock, blk)
		if keepDur {
			g.Uint(idBlockDuration, uint64(dur))
		}
		if trim > 0 {
			g.Int(idDiscardPadding, trim)
		}
		if len(p.Additional) > 0 {
			var more, all ElementWriter
			more.Bytes(idBlockAdditional, p.Additional)
			all.Bytes(idBlockMore, more.Buf)
			g.Bytes(idBlockAdditions, all.Buf)
			// A BlockGroup without a reference is a key frame.
			if !p.Key && isVideo {
				g.Int(idReferenceBlock, -max(dur, 1))
			}
		}
		var e ElementWriter
		e.Bytes(idBlockGroup, g.Buf)
		w.cluster = append(w.cluster, e.Buf...)
	} else {
		flags := byte(0)
		if p.Key || !isVideo {
			flags |= 0x80
		}
		if p.Discard {
			flags |= 0x08
		}
		blk = append(blk, flags)
		blk = append(blk, p.Data...)
		w.cluster = appendID(w.cluster, idSimpleBlock)
		w.cluster = appendSize(w.cluster, int64(len(blk)), 0)
		w.cluster = append(w.cluster, blk...)
	}
	if end := ms + dur; end > w.maxEnd {
		w.maxEnd = end
	}
	if ms > w.maxEnd {
		w.maxEnd = ms
	}
	return nil
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// opusSamples returns the 48 kHz samples in an Opus packet, or -1.
func opusSamples(p []byte) int64 {
	if len(p) == 0 {
		return -1
	}
	cfg := p[0] >> 3
	var fs int64
	switch {
	case cfg < 12:
		fs = []int64{480, 960, 1920, 2880}[cfg&3]
	case cfg < 16:
		fs = []int64{480, 960}[cfg&1]
	default:
		fs = []int64{120, 240, 480, 960}[cfg&3]
	}
	switch p[0] & 3 {
	case 0:
		return fs
	case 1, 2:
		return 2 * fs
	}
	if len(p) < 2 {
		return -1
	}
	return int64(p[1]&63) * fs
}

func (w *Writer) flushCluster() error {
	if !w.cOpen {
		return nil
	}
	var e ElementWriter
	e.Uint(idTimestamp, uint64(w.cTime))
	body := append(e.Buf, w.cluster...)
	var c []byte
	c = appendID(c, idCluster)
	c = appendSize(c, int64(len(body)), 0)
	c = append(c, body...)
	w.cluster = w.cluster[:0]
	w.cOpen = false
	return w.write(c)
}

// Flush writes the current cluster, so a live stream's reader sees every
// packet written so far. It ends the cluster early. Only the last I or P
// picture of an MPEG-4 track, and what came after it, stays back while the
// Writer can't tell its time, as WritePacket says.
func (w *Writer) Flush() error {
	if !w.started {
		if err := w.start(); err != nil {
			return err
		}
	}
	if err := w.release(false); err != nil {
		return err
	}
	return w.flushCluster()
}

// Close writes the last cluster and, for seekable output, the Cues, the
// SeekHead, the duration and the segment size.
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
	if err := w.release(true); err != nil {
		return err
	}
	if err := w.flushCluster(); err != nil {
		return err
	}
	if w.ws == nil {
		return nil
	}
	cuesPos := w.off - w.segData
	var cues ElementWriter
	cues.Master(idCues, func(e *ElementWriter) {
		for _, c := range w.cues {
			e.Master(idCuePoint, func(e *ElementWriter) {
				e.Uint(idCueTime, uint64(max(c.time, 0)))
				e.Master(idCueTrackPositions, func(e *ElementWriter) {
					e.Uint(idCueTrack, c.track)
					e.Uint(idCueClusterPosition, uint64(c.pos))
				})
			})
		}
	})
	if len(w.cues) > 0 {
		if err := w.write(cues.Buf); err != nil {
			return err
		}
	}
	end := w.off
	// SeekHead in the reserved space.
	var sh ElementWriter
	sh.Master(idSeekHead, func(e *ElementWriter) {
		seek := func(id uint32, pos int64) {
			e.Master(idSeek, func(e *ElementWriter) {
				e.Bytes(idSeekID, appendID(nil, id))
				e.Uint(idSeekPosition, uint64(pos))
			})
		}
		seek(idInfo, w.infoPos)
		seek(idTracks, w.tracksPos)
		if len(w.cues) > 0 {
			seek(idCues, cuesPos)
		}
	})
	if len(sh.Buf) > seekHeadReserve-2 {
		return fmt.Errorf("matroska: SeekHead does not fit")
	}
	sh.Buf = appendVoid(sh.Buf, seekHeadReserve-len(sh.Buf))
	if err := w.patch(w.seekAt, sh.Buf); err != nil {
		return err
	}
	var d [8]byte
	binary.BigEndian.PutUint64(d[:], math.Float64bits(float64(w.maxEnd)))
	if err := w.patch(w.durAt, d[:]); err != nil {
		return err
	}
	if err := w.patch(w.segSizeAt, appendSize(nil, end-w.segData, 8)); err != nil {
		return err
	}
	_, err := w.ws.Seek(w.base+end, io.SeekStart)
	return err
}

func (w *Writer) patch(off int64, b []byte) error {
	if _, err := w.ws.Seek(w.base+off, io.SeekStart); err != nil {
		return err
	}
	_, err := w.ws.Write(b)
	return err
}

// timedText returns the text of a sample of MP4's timed text as UTF-8: two
// bytes of length, the text, then boxes of styles. UTF-16 is marked by its
// byte order mark.
func timedText(b []byte) []byte {
	if len(b) < 2 {
		return nil
	}
	b = b[2:min(len(b), 2+int(binary.BigEndian.Uint16(b)))]
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	default:
		return b
	}
	units := make([]uint16, 0, len(b)/2)
	for i := 2; i+1 < len(b); i += 2 {
		units = append(units, order.Uint16(b[i:]))
	}
	return []byte(string(utf16.Decode(units)))
}
