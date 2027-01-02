package matroska

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdur"
	"git.radon.win/radon/radgo/radlib/media/internal/seekat"
	"git.radon.win/radon/radgo/radlib/media/internal/vfw"
)

// Default limits on what a Reader loads into memory, used when the
// matching ReaderOptions field is zero. DefaultMaxTracks and
// DefaultMaxCues are the other two.
const (
	// DefaultMaxHeader bounds one Info, Tracks, SeekHead or Cues
	// element, the CodecPrivate of all tracks together, and their
	// names, languages and codec IDs together, in bytes.
	DefaultMaxHeader = 64 << 20
	// DefaultMaxPacket bounds one SimpleBlock or BlockGroup as stored,
	// in bytes.
	DefaultMaxPacket = 256 << 20
	// DefaultMaxDecoded bounds the decoded (inflated) frames of one
	// block, in bytes.
	DefaultMaxDecoded = 64 << 20
)

// ReaderOptions bounds what a Reader loads into memory. A nil
// *ReaderOptions or a zero field means the default; a negative field
// means no limit (as far as an int can count on the platform), for
// trusted input only. Going over a limit gives an error wrapping
// ErrTooLarge, which also matches media.ErrTooLarge; the package
// documentation says which limit fails what.
type ReaderOptions struct {
	MaxHeader  int64 // bytes; zero means DefaultMaxHeader
	MaxPacket  int64 // bytes; zero means DefaultMaxPacket
	MaxDecoded int64 // bytes; zero means DefaultMaxDecoded
	MaxTracks  int   // TrackEntry elements; zero means DefaultMaxTracks
	MaxCues    int   // cue entries; zero means DefaultMaxCues
}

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

// DefaultMaxTracks is the most TrackEntry elements NewReader accepts,
// counted across every Tracks element of the file, including entries it
// skips (no track number, or a repeated one). More is ErrTooLarge. Real
// files have a few dozen tracks at most; the cap keeps a small file from
// making the reader build millions of tracks. ReaderOptions.MaxTracks
// overrides it.
const DefaultMaxTracks = 1024

// DefaultMaxCues is the most cue entries (CueTrackPositions with a
// cluster position) the reader keeps, counted across every Cues element
// of the file. More fails NewReader with ErrTooLarge when the Cues come
// before the first Cluster; Cues read later (by ReadPacket or Seek) that
// pass the cap are dropped instead, and Seek scans the clusters, which
// may be slow on a large file. 2M entries take 48 MiB; a cue on every
// frame of a 60 fps video is 9.7 hours. ReaderOptions.MaxCues overrides
// it.
const DefaultMaxCues = 1 << 21

// maxDecoded bounds the decoded (inflated) frames of one block,
// maxPrivateTotal the CodecPrivate (decoded, or as stored when it is not
// encoded) of all tracks together, and maxCues the cue entries, when
// ReaderOptions leave them zero; variables so tests can lower them.
var (
	maxDecoded      int64 = DefaultMaxDecoded
	maxPrivateTotal int64 = DefaultMaxHeader
	maxCues               = DefaultMaxCues
)

// Reader demultiplexes a Matroska or WebM file.
type Reader struct {
	er                    *ElementReader
	DocType               string
	Title                 string
	MuxingApp, WritingApp string
	// Duration is the segment's length from its Info element, or 0 when
	// the file does not say (live streams, some muxers). It is the end of
	// the last block. Every Track.Duration holds it less the delay of the
	// track, which is too long for a track that ends before the others.
	Duration time.Duration

	tracks   []media.Track
	tinfo    map[uint64]*trackInfo
	tsScale  int64 // ns per tick
	ticks    int64 // timescale of the media.Tracks
	mult     int64 // raw timestamp to ticks multiplier
	duration float64

	segStart int64 // offset of the segment payload
	segEnd   int64 // -1 if unknown
	cuesPos  int64 // -1 if unknown
	cues     []cue
	cuesRead bool
	firstClu int64 // offset of the first cluster

	chaptersPos  int64 // -1 if unknown
	chaptersRead bool
	chapterList  []media.Chapter

	attachedPos  int64 // -1 if unknown
	attachedRead bool
	attached     []attachment

	// Cluster state.
	inCluster  bool
	clusterEnd int64 // -1 for unknown size
	clusterTS  int64
	queue      []media.Packet
	blockSize  int64 // bytes of the last block element read
	eof        bool
	bound      int64 // offset no element but a Cluster or Segment may pass, or 0

	entries      int      // TrackEntry elements seen, across all Tracks
	inf          inflater // zlib reader reused across frames
	cpBudget     int64    // CodecPrivate bytes still allowed
	textBudget   int64    // name, language and codec ID bytes still allowed
	cueSorts     int      // times the cues were sorted (tests)
	hasCuesCalls int      // times hasCues ran (tests)

	// Resolved ReaderOptions.
	maxHeader, maxPrivate, maxBlock, maxDecoded int64
	maxTracks, maxCues                          int
}

type trackInfo struct {
	idx        int   // index in tracks
	defaultDur int64 // ns
	enc        trackEncodings
	err        error // why the track's frames cannot be decoded, or nil
	lacing     bool
	samples    func([]byte) int64 // samples in an audio frame, -1 if unknown
	vorbis     *pktdur.Vorbis     // of the headers, for samples, see restart
	rate       int64
	delay      int64 // CodecDelay in ns
}

type cue struct {
	time  int64 // raw ticks
	track uint64
	pos   int64 // absolute cluster offset
}

// NewReader parses the file header and track list of r. Seeking needs r
// to be an io.ReadSeeker; without one, Reader still reads live streams.
func NewReader(r io.Reader) (*Reader, error) {
	return NewReaderOptions(r, nil)
}

// NewReaderOptions is NewReader with limits on what the Reader loads
// into memory; nil means the defaults, as for NewReader. The limits
// apply from the first element.
func NewReaderOptions(r io.Reader, opt *ReaderOptions) (*Reader, error) {
	var o ReaderOptions
	if opt != nil {
		o = *opt
	}
	rd := &Reader{er: NewElementReader(r), tinfo: map[uint64]*trackInfo{}, tsScale: 1000000, cuesPos: -1, segEnd: -1, firstClu: -1, chaptersPos: -1, attachedPos: -1,
		maxHeader:  limit(o.MaxHeader, DefaultMaxHeader),
		maxPrivate: limit(o.MaxHeader, maxPrivateTotal),
		maxBlock:   limit(o.MaxPacket, DefaultMaxPacket),
		maxDecoded: limit(o.MaxDecoded, maxDecoded),
		maxTracks:  limit(o.MaxTracks, DefaultMaxTracks),
		maxCues:    limit(o.MaxCues, maxCues),
	}
	rd.cpBudget = rd.maxPrivate
	rd.textBudget = rd.maxHeader
	er := rd.er
	e, err := er.Next()
	if err != nil {
		return nil, pkgError(unexpected(err))
	}
	if e.ID != idEBML {
		return nil, fmt.Errorf("%w: not an EBML file", ErrFormat)
	}
	hdr, err := er.Payload(e, 4096)
	if err != nil {
		return nil, err
	}
	rd.DocType = "matroska"
	children(hdr, func(id uint32, d []byte) error {
		if id == idDocType {
			rd.DocType = strings.TrimRight(string(d), "\x00")
		}
		return nil
	})
	if rd.DocType != "matroska" && rd.DocType != "webm" {
		return nil, fmt.Errorf("matroska: unsupported DocType %q: %w", rd.DocType, media.ErrUnsupported)
	}
	// Find the Segment.
	for {
		e, err = er.Next()
		if err != nil {
			return nil, pkgError(wrapf(unexpected(err), "no Segment"))
		}
		if e.ID == idSegment {
			break
		}
		if e.Size < 0 {
			return nil, ErrFormat
		}
		if err := er.Skip(e.Size); err != nil {
			return nil, pkgError(err)
		}
	}
	rd.segStart = e.Data
	rd.segEnd = e.End()
	// Read top-level elements until the first Cluster.
	var seekCues int64 = -1
	haveTracks := false
	for {
		e, err = er.Next()
		if err != nil {
			if err == io.EOF && haveTracks {
				rd.eof = true
				break
			}
			return nil, pkgError(wrapf(unexpected(err), "reading segment"))
		}
		if e.ID == idCluster {
			rd.firstClu = e.Offset
			rd.enterCluster(e)
			break
		}
		if e.Size < 0 {
			return nil, ErrFormat
		}
		switch e.ID {
		case idInfo, idTracks, idSeekHead, idCues:
			p, err := er.Payload(e, rd.maxHeader)
			if err != nil {
				return nil, err
			}
			switch e.ID {
			case idInfo:
				err = rd.parseInfo(p)
			case idTracks:
				err = rd.parseTracks(p)
				haveTracks = true
			case idSeekHead:
				children(p, func(id uint32, d []byte) error {
					if id != idSeek {
						return nil
					}
					var sid uint64
					pos := int64(-1)
					children(d, func(id uint32, d []byte) error {
						switch id {
						case idSeekID:
							sid = readUint(d)
						case idSeekPosition:
							pos = int64(readUint(d))
						}
						return nil
					})
					switch {
					case sid == idCues && pos >= 0:
						seekCues = rd.segStart + pos
					case sid == idChapters && pos >= 0:
						rd.chaptersPos = rd.segStart + pos
					case sid == idAttachments && pos >= 0:
						rd.attachedPos = rd.segStart + pos
					}
					return nil
				})
			case idCues:
				err = rd.parseCues(p)
			}
			if err != nil {
				return nil, pkgError(err)
			}
		case idChapters:
			// Too large a list is left out, as it is not needed to play.
			if e.Size > rd.maxHeader {
				rd.chaptersRead = true
				if err := er.Skip(e.Size); err != nil {
					return nil, pkgError(err)
				}
				break
			}
			p, err := er.Payload(e, rd.maxHeader)
			if err != nil {
				return nil, err
			}
			rd.parseChapters(p)
		default:
			if e.ID == idAttachments {
				rd.attachedPos = e.Offset
			}
			if err := er.Skip(e.Size); err != nil {
				return nil, pkgError(err)
			}
		}
	}
	if !haveTracks {
		return nil, fmt.Errorf("%w: no Tracks element before the first Cluster", ErrFormat)
	}
	// Sorted once here, not per Cues element: a file may hold many.
	rd.sortCues()
	if !rd.cuesRead && seekCues >= 0 {
		rd.cuesPos = seekCues
	}
	rd.timebase()
	return rd, nil
}

func (rd *Reader) parseInfo(p []byte) error {
	return children(p, func(id uint32, d []byte) error {
		switch id {
		case idTimestampScale:
			if v := int64(readUint(d)); v > 0 && v <= 1e12 {
				rd.tsScale = v
			}
		case idDuration:
			rd.duration = readFloat(d)
		case idTitle:
			rd.Title = string(d)
		case idMuxingApp:
			rd.MuxingApp = string(d)
		case idWritingApp:
			rd.WritingApp = string(d)
		}
		return nil
	})
}

// timebase picks the tracks' Timescale from TimestampScale.
func (rd *Reader) timebase() {
	if 1000000000%rd.tsScale == 0 {
		rd.ticks, rd.mult = 1000000000/rd.tsScale, 1
	} else {
		rd.ticks, rd.mult = 1000000000, rd.tsScale
	}
	// The duration in ns must fit an int64 (and a time.Duration): with a
	// large TimestampScale, duration*mult could overflow even under the
	// 1e15 tick bound.
	ok := rd.duration > 0 && rd.duration < 1e15 && rd.duration*float64(rd.tsScale) < math.MaxInt64/2
	if ok {
		rd.Duration = time.Duration(rd.duration * float64(rd.tsScale))
	}
	for _, ti := range rd.tinfo {
		t := &rd.tracks[ti.idx]
		t.Timescale = rd.ticks
		if ok {
			// The times of blocks count the samples that are hidden at the
			// start, and so does the segment's duration.
			delay := float64(ti.delay) / float64(rd.tsScale)
			t.Duration = int64(math.Round(max(rd.duration-delay, 0) * float64(rd.mult)))
		}
	}
}

func (rd *Reader) parseTracks(p []byte) error {
	return children(p, func(id uint32, d []byte) error {
		if id != idTrackEntry {
			return nil
		}
		if rd.entries >= rd.maxTracks {
			return wrapf(ErrTooLarge, "more than %d tracks", rd.maxTracks)
		}
		rd.entries++
		t := media.Track{Default: true, Language: "eng"}
		ti := &trackInfo{lacing: true}
		var num uint64
		var sbr bool      // see frameSamples
		var fields uint64 // see parseVideo
		var codecID string
		var bcp47 string
		seenEnc := false
		err := children(d, func(id uint32, d []byte) error {
			switch id {
			case idTrackNumber:
				num = readUint(d)
			case idTrackType:
				switch readUint(d) {
				case 1:
					t.Kind = media.KindVideo
				case 2:
					t.Kind = media.KindAudio
				case 0x11:
					t.Kind = media.KindSubtitle
				default:
					t.Kind = media.KindData
				}
			case idFlagDefault:
				t.Default = readUint(d) != 0
			case idFlagForced:
				t.Forced = readUint(d) != 0
			case idFlagLacing:
				ti.lacing = readUint(d) != 0
			case idDefaultDuration:
				ti.defaultDur = int64(readUint(d))
			case idName:
				t.Name = string(d)
			case idLanguage:
				t.Language = strings.TrimRight(string(d), "\x00")
			case idLanguageBCP47:
				bcp47 = string(d)
			case idCodecID:
				codecID = strings.TrimRight(string(d), "\x00")
			case idCodecPrivate:
				// A slice of p for now; copied below once charged to
				// the budget.
				t.CodecPrivate = d
			case idCodecDelay:
				if v := readUint(d); v <= math.MaxInt64 {
					t.CodecDelay = int64(v) // ns for now
				}
			case idSeekPreRoll:
				t.SeekPreroll = int64(readUint(d))
			case idVideo:
				fields = parseVideo(&t, d)
			case idAudio:
				sbr = parseAudio(&t, d)
			case idContentEncodings:
				if seenEnc {
					// Which one applies is undefined: fail the track.
					ti.enc = trackEncodings{}
					if ti.err == nil {
						ti.err = wrapf(ErrFormat, "repeated ContentEncodings")
					}
					return nil
				}
				seenEnc = true
				ti.enc, ti.err = parseEncodings(d)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if num == 0 || num > 1<<31 {
			return nil
		}
		if bcp47 != "" {
			t.Language = bcp47
		}
		t.ID = int(num)
		t.Codec = codecName(codecID)
		if len(t.CodecPrivate) > 0 && ti.err == nil && len(ti.enc.private) > 0 {
			// Decoded CodecPrivate is retained, so all tracks share one
			// budget.
			cp, err := decodeContent(&rd.inf, t.CodecPrivate, ti.enc.private, rd.cpBudget)
			if err == nil && int64(len(cp)) > rd.cpBudget {
				err = rd.privateTooLarge()
			}
			if err != nil {
				// Charge the inflating done before the failure too, so
				// failing tracks cannot each redo up to the whole budget.
				rd.cpBudget -= min(max(rd.inf.n, int64(len(t.CodecPrivate))), rd.cpBudget)
				ti.err = wrapf(err, "CodecPrivate")
			} else {
				rd.cpBudget -= int64(len(cp))
			}
			t.CodecPrivate = cp
		} else if len(t.CodecPrivate) > 0 && ti.err == nil {
			// Stored CodecPrivate is retained too: same budget.
			if n := int64(len(t.CodecPrivate)); n > rd.cpBudget {
				ti.err = wrapf(rd.privateTooLarge(), "CodecPrivate")
			} else {
				rd.cpBudget -= n
				t.CodecPrivate = append([]byte(nil), t.CodecPrivate...)
			}
		}
		if ti.err != nil {
			// The encodings are unknown or not undone: never hand out
			// CodecPrivate as it is stored.
			t.CodecPrivate = nil
			ti.err = &TrackError{Track: t.ID, Err: ti.err}
		}
		if codecID == "V_MS/VFW/FOURCC" && len(t.CodecPrivate) >= 40 {
			// A BITMAPINFOHEADER, which has the name of the codec, and what the
			// codec has of its own. Packets of other codecs than this one may
			// need changes.
			switch codec := vfw.Codec(string(t.CodecPrivate[16:20])); codec {
			case media.CodecMJPEG:
				t.Codec = codec
			case media.CodecMPEG4:
				t.Codec = codec
				if t.CodecPrivate = t.CodecPrivate[40:]; len(t.CodecPrivate) == 0 {
					t.CodecPrivate = nil
				}
			}
		}
		if codecID == "V_QUICKTIME" && len(t.CodecPrivate) >= 8 {
			// A sample description, as in a MOV file.
			switch string(t.CodecPrivate[4:8]) {
			case "jpeg", "mjpa", "mjpb":
				t.Codec = media.CodecMJPEG
			}
		}
		if t.Codec == media.CodecMJPEG {
			// Matroska's other numbers aren't QuickTime's.
			if t.CodecPrivate = nil; fields == 1 || fields == 6 {
				t.CodecPrivate = []byte{2, byte(fields)}
			}
		}
		if t.Codec == media.CodecPCM {
			t.PCM.Float = codecID == "A_PCM/FLOAT/IEEE"
			t.PCM.BigEndian = codecID == "A_PCM/INT/BIG"
		}
		if strings.HasPrefix(codecID, "A_AAC/") && len(t.CodecPrivate) == 0 {
			t.CodecPrivate = aacConfig(t.SampleRate, t.Channels)
		}
		ti.delay = t.CodecDelay
		if t.CodecDelay > 0 && t.Codec == media.CodecOpus {
			t.CodecDelay = rescale(t.CodecDelay, 48000, 1e9) // whatever the rate of its source
		} else if t.CodecDelay > 0 && t.SampleRate > 0 {
			t.CodecDelay = rescale(t.CodecDelay, int64(t.SampleRate), 1e9)
		}
		if ti.defaultDur > 0 && t.Kind == media.KindVideo {
			t.FrameRate = 1e9 / float64(ti.defaultDur)
		}
		if t.Codec == media.CodecVorbis {
			ti.vorbis = vorbisDurations(t.CodecPrivate)
			ti.restart(false)
		} else {
			ti.samples = frameSamples(t, sbr)
		}
		ti.rate = int64(t.SampleRate)
		if t.Codec == media.CodecOpus {
			ti.rate = 48000
		}
		if _, dup := rd.tinfo[num]; dup {
			return nil
		}
		// Each Tracks element is bounded, but there may be many.
		rd.textBudget -= int64(len(t.Name) + len(t.Language) + len(codecID))
		if rd.textBudget < 0 {
			return wrapf(ErrTooLarge, "names of all tracks together over %d bytes", rd.maxHeader)
		}
		ti.idx = len(rd.tracks)
		rd.tinfo[num] = ti
		rd.tracks = append(rd.tracks, t)
		return nil
	})
}

// parseVideo reads the format of pictures. order is how the fields of a frame
// are stored.
func parseVideo(t *media.Track, d []byte) (order uint64) {
	unit := uint64(0)
	children(d, func(id uint32, d []byte) error {
		switch id {
		case idPixelWidth:
			t.Width = int(min(readUint(d), 1<<20))
		case idFieldOrder:
			order = readUint(d)
		case idPixelHeight:
			t.Height = int(min(readUint(d), 1<<20))
		case idDisplayWidth:
			t.DisplayWidth = int(min(readUint(d), 1<<20))
		case idDisplayHeight:
			t.DisplayHeight = int(min(readUint(d), 1<<20))
		case idDisplayUnit:
			unit = readUint(d)
		case idColour:
			children(d, func(id uint32, d []byte) error {
				v := int(min(readUint(d), 255))
				switch id {
				case idMatrixCoeffs:
					t.Color.Matrix = v
				case idBitsPerChannel:
					t.Color.BitDepth = v
				case idRange:
					t.Color.FullRange = v == 2
				case idTransferChar:
					t.Color.Transfer = v
				case idPrimaries:
					t.Color.Primaries = v
				}
				return nil
			})
		}
		return nil
	})
	if unit != 0 && unit != 3 { // only pixel and aspect-ratio units give a size
		t.DisplayWidth, t.DisplayHeight = 0, 0
	}
	if unit == 3 && t.DisplayWidth > 0 && t.DisplayHeight > 0 && t.Height > 0 {
		t.DisplayWidth = t.Height * t.DisplayWidth / t.DisplayHeight
		t.DisplayHeight = t.Height
	}
	if t.DisplayWidth == t.Width && t.DisplayHeight == t.Height {
		t.DisplayWidth, t.DisplayHeight = 0, 0
	}
	return order
}

// parseAudio reads the format of sound. sbr is frameSamples's.
func parseAudio(t *media.Track, d []byte) (sbr bool) {
	t.SampleRate, t.Channels = 8000, 1
	out := 0.0
	children(d, func(id uint32, d []byte) error {
		switch id {
		case idSamplingFrequency:
			if f := readFloat(d); f > 0 && f < 1e7 {
				t.SampleRate = int(f + 0.5)
			}
		case idOutputSamplingFrq:
			out = readFloat(d)
		case idChannels:
			t.Channels = int(min(readUint(d), 255))
		case idBitDepth:
			t.PCM.BitsPerSample = int(min(readUint(d), 64))
		}
		return nil
	})
	if out > 0 && out < 1e7 {
		core := t.SampleRate
		t.SampleRate = int(out + 0.5) // SBR output rate
		sbr = t.SampleRate >= 2*core-1
	}
	return sbr
}

// vorbisDurations reads the headers of a Vorbis track, or returns nil. It is
// done once per track: a setup header can be large.
func vorbisDurations(private []byte) *pktdur.Vorbis {
	h, err := xiphUnlace(private)
	if err != nil || len(h) != 3 {
		return nil
	}
	return pktdur.NewVorbis(h[0], h[2])
}

// restart readies samples for reading from a new place. Only Vorbis frames
// say their length with the help of the one before. inside says that the first
// frame is not the first one of the track.
func (ti *trackInfo) restart(inside bool) {
	if ti.vorbis == nil {
		return
	}
	v := *ti.vorbis
	if inside {
		v.Resume()
	}
	ti.samples = v.Next
}

// frameSamples returns a function giving the samples in one frame of
// an audio codec whose frames say so by themselves. sbr says that
// t.SampleRate is that of HE-AAC, twice the rate of its core.
func frameSamples(t media.Track, sbr bool) func([]byte) int64 {
	switch t.Codec {
	case media.CodecOpus:
		return pktdur.Opus
	case media.CodecAAC:
		n := int64(1024)
		if sbr {
			n = 2048
		}
		return func([]byte) int64 { return n }
	case media.CodecALAC:
		if len(t.CodecPrivate) >= 24 {
			if n := binary.BigEndian.Uint32(t.CodecPrivate); n > 0 && n <= 1<<16 {
				return func(p []byte) int64 { return pktdur.ALAC(p, int64(n)) }
			}
		}
	case media.CodecMP3:
		return func(p []byte) int64 {
			if len(p) < 4 || p[0] != 0xff || p[1]&0xe0 != 0xe0 {
				return -1
			}
			if p[1]&0x18 == 0x18 { // MPEG-1
				return 1152
			}
			return 576
		}
	case media.CodecFLAC:
		return func(p []byte) int64 { return pktdur.FLAC(p, 0) }
	// The other layers of MPEG audio keep the CodecID as their name.
	case "A_MPEG/L2":
		return func([]byte) int64 { return 1152 }
	case "A_MPEG/L1":
		return func([]byte) int64 { return 384 }
	}
	return nil
}

// xiphUnlace splits Xiph-laced codec headers.
func xiphUnlace(b []byte) ([][]byte, error) {
	if len(b) < 1 {
		return nil, ErrFormat
	}
	return unlace(b, 1)
}

// codecName maps a Matroska CodecID to a media codec name.
func codecName(id string) string {
	switch {
	case id == "A_OPUS":
		return media.CodecOpus
	case id == "A_VORBIS":
		return media.CodecVorbis
	case id == "A_FLAC":
		return media.CodecFLAC
	case strings.HasPrefix(id, "A_AAC"):
		return media.CodecAAC
	case id == "A_ALAC":
		return media.CodecALAC
	case id == "A_MPEG/L3":
		return media.CodecMP3
	case id == "A_AC3", id == "A_AC3/BSID9", id == "A_AC3/BSID10":
		return media.CodecAC3
	case id == "A_EAC3":
		return media.CodecEAC3
	case id == "A_WAVPACK4":
		return media.CodecWavPack
	case id == "A_DTS", strings.HasPrefix(id, "A_DTS/"):
		return media.CodecDTS
	case id == "S_TEXT/ASS", id == "S_TEXT/SSA", id == "S_ASS", id == "S_SSA":
		return media.CodecASS
	case strings.HasPrefix(id, "A_PCM/"):
		return media.CodecPCM
	case id == "V_AV1":
		return media.CodecAV1
	case id == "V_VP8":
		return media.CodecVP8
	case id == "V_VP9":
		return media.CodecVP9
	case id == "V_MPEG4/ISO/AVC":
		return media.CodecH264
	case id == "V_MPEGH/ISO/HEVC":
		return media.CodecH265
	case id == "V_THEORA":
		return media.CodecTheora
	case id == "S_HDMV/PGS":
		return media.CodecPGS
	case id == "S_VOBSUB":
		return media.CodecVobSub
	case id == "S_DVBSUB":
		return media.CodecDVBSub
	case id == "V_MPEG1":
		return media.CodecMPEG1
	case id == "V_MPEG2":
		return media.CodecMPEG2
	case id == "V_MPEG4/ISO/SP", id == "V_MPEG4/ISO/ASP", id == "V_MPEG4/ISO/AP":
		return media.CodecMPEG4
	case id == "V_MJPEG":
		return media.CodecMJPEG
	case id == "S_TEXT/UTF8":
		return media.CodecText
	case id == "S_TEXT/WEBVTT", id == "D_WEBVTT/SUBTITLES", id == "D_WEBVTT/CAPTIONS", id == "D_WEBVTT/DESCRIPTIONS":
		return media.CodecWebVTT
	}
	return id
}

// codecID maps a media codec name to a Matroska CodecID.
func codecID(t media.Track) string {
	switch t.Codec {
	case media.CodecOpus:
		return "A_OPUS"
	case media.CodecVorbis:
		return "A_VORBIS"
	case media.CodecFLAC:
		return "A_FLAC"
	case media.CodecAAC:
		return "A_AAC"
	case media.CodecALAC:
		return "A_ALAC"
	case media.CodecMP3:
		return "A_MPEG/L3"
	case media.CodecWavPack:
		return "A_WAVPACK4"
	case media.CodecAC3:
		return "A_AC3"
	case media.CodecEAC3:
		return "A_EAC3"
	case media.CodecASS:
		// The older format has styles of its own kind.
		if bytes.Contains(t.CodecPrivate, []byte("[V4 Styles]")) {
			return "S_TEXT/SSA"
		}
		return "S_TEXT/ASS"
	case media.CodecPCM:
		switch {
		case t.PCM.Float:
			return "A_PCM/FLOAT/IEEE"
		case t.PCM.BigEndian:
			return "A_PCM/INT/BIG"
		}
		return "A_PCM/INT/LIT"
	case media.CodecAV1:
		return "V_AV1"
	case media.CodecVP8:
		return "V_VP8"
	case media.CodecVP9:
		return "V_VP9"
	case media.CodecH264:
		return "V_MPEG4/ISO/AVC"
	case media.CodecH265:
		return "V_MPEGH/ISO/HEVC"
	case media.CodecTheora:
		return "V_THEORA"
	case media.CodecPGS:
		return "S_HDMV/PGS"
	case media.CodecVobSub:
		return "S_VOBSUB"
	case media.CodecDVBSub:
		return "S_DVBSUB"
	case media.CodecMPEG1:
		return "V_MPEG1"
	case media.CodecMPEG2:
		return "V_MPEG2"
	case media.CodecMPEG4:
		return "V_MPEG4/ISO/ASP"
	case media.CodecMJPEG:
		return "V_MJPEG"
	case media.CodecText:
		return "S_TEXT/UTF8"
	case media.CodecWebVTT:
		return "D_WEBVTT/SUBTITLES"
	}
	return t.Codec
}

// aacConfig builds an AAC-LC AudioSpecificConfig for legacy CodecIDs.
func aacConfig(rate, ch int) []byte {
	rates := []int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}
	idx := 4
	for i, r := range rates {
		if r == rate {
			idx = i
		}
	}
	// channelConfiguration (ISO/IEC 14496-3 table 1.19) is not the
	// channel count: 7.1 is 7, 6.1 is 11, 22.2 is 13; other counts get 0.
	config := 0
	switch ch {
	case 1, 2, 3, 4, 5, 6:
		config = ch
	case 7:
		config = 11
	case 8:
		config = 7
	case 24:
		config = 13
	}
	v := 2<<11 | idx<<7 | config<<3
	return []byte{byte(v >> 8), byte(v)}
}

// parseCues adds the cue entries of the Cues payload p to rd.cues,
// unsorted (see sortCues). Past rd.maxCues entries in all it drops every
// cue and returns ErrTooLarge; damaged cues are otherwise ignored, as
// they are only a seek index.
func (rd *Reader) parseCues(p []byte) error {
	rd.cuesRead = true
	err := children(p, func(id uint32, d []byte) error {
		if id != idCuePoint {
			return nil
		}
		var t int64
		first := len(rd.cues)
		// Only ErrTooLarge stops the walk: a malformed child (ErrFormat)
		// keeps the positions read so far and the later CuePoints.
		err := children(d, func(id uint32, d []byte) error {
			switch id {
			case idCueTime:
				t = int64(readUint(d))
			case idCueTrackPositions:
				c := cue{pos: -1}
				children(d, func(id uint32, d []byte) error {
					switch id {
					case idCueTrack:
						c.track = readUint(d)
					case idCueClusterPosition:
						c.pos = rd.segStart + int64(readUint(d))
					}
					return nil
				})
				if c.pos >= 0 {
					if len(rd.cues) >= rd.maxCues {
						return wrapf(ErrTooLarge, "more than %d cues", rd.maxCues)
					}
					rd.cues = append(rd.cues, c)
				}
			}
			return nil
		})
		if errors.Is(err, ErrTooLarge) {
			return err
		}
		// CueTime may follow the positions.
		for i := first; i < len(rd.cues); i++ {
			rd.cues[i].time = t
		}
		return nil
	})
	if !errors.Is(err, ErrTooLarge) {
		return nil
	}
	rd.cues = nil
	return err
}

// sortCues orders the cues by time, keeping file order for equal times.
func (rd *Reader) sortCues() {
	rd.cueSorts++
	sort.SliceStable(rd.cues, func(i, j int) bool { return rd.cues[i].time < rd.cues[j].time })
}

// Tracks returns the file's tracks. Timestamps are in units of
// Track.Timescale (1000 per second for the usual TimestampScale).
// CodecDelay is converted to samples at the track's sample rate, to the
// nearest one, and SeekPreroll is in nanoseconds. CodecPrivate is returned decoded
// (ContentEncodings with scope 2 undone); it is nil for every track
// whose TrackErr is non-nil, whatever the encodings' scope.
func (rd *Reader) Tracks() []media.Track { return rd.tracks }

// TrackErr returns the *TrackError that ReadPacket returns in place of
// every block of the track with the given Track.ID, or nil when the
// track's ContentEncodings are supported (or it has none) or there is no
// such track. It wraps media.ErrUnsupported for bzlib or lzo1x
// compression, encryption, scope-4 encodings, unknown compression
// algorithms, ContentEncodingType values other than 0 and 1, more than
// one zlib compression in one scope (nested zlib), and a header-stripping
// prefix undone before the zlib step of its scope. It wraps
// ErrTooLarge when the track's decoded CodecPrivate would take the total
// over the 64 MiB shared by all tracks, or when its header-stripping
// prefix (consecutive ones merged) is longer than 256 bytes. It wraps
// ErrFormat for a malformed ContentEncodings element, a repeated one,
// more than 8 ContentEncoding elements, duplicate ContentEncodingOrder
// values, an invalid ContentEncodingScope, or a damaged CodecPrivate.
// Damage found later in single frames is only reported by ReadPacket.
func (rd *Reader) TrackErr(id int) error {
	for _, ti := range rd.tinfo {
		if rd.tracks[ti.idx].ID == id {
			return ti.err
		}
	}
	return nil
}

func (rd *Reader) enterCluster(e Element) {
	rd.inCluster = true
	rd.clusterEnd = e.End()
	rd.clusterTS = 0
}

// ReadPacket returns the next frame, or io.EOF after the last one.
//
// Frames of tracks with ContentEncodings are returned decoded: header
// stripping (ContentCompAlgo 3) and zlib (ContentCompAlgo 0) are undone,
// highest ContentEncodingOrder first, and a block's inflated frames are
// limited to 64 MiB. For a block that cannot be decoded ReadPacket
// returns a *TrackError instead of the block's frames: every block of a
// track that failed when its header was parsed (an unsupported encoding
// such as bzlib, lzo1x or any encryption including WebM's, wrapping
// media.ErrUnsupported; malformed ContentEncodings, wrapping ErrFormat;
// a header-stripping prefix over 256 bytes or the CodecPrivate budget,
// wrapping ErrTooLarge; see TrackErr), and single blocks whose zlib data
// is damaged (ErrFormat) or inflates past 64 MiB (ErrTooLarge). Compressed or encrypted bytes are never returned as
// frames. After a *TrackError the Reader stays usable: the next call
// continues with the next block, so other tracks can still be read.
// Any other error ends the stream.
func (rd *Reader) ReadPacket() (media.Packet, error) {
	for len(rd.queue) == 0 {
		if rd.eof {
			return media.Packet{}, io.EOF
		}
		if err := rd.step(); err != nil {
			if err == io.EOF {
				rd.eof = true
				continue
			}
			return media.Packet{}, err
		}
	}
	p := rd.queue[0]
	rd.queue = rd.queue[1:]
	return p, nil
}

// step reads one element at cluster level.
func (rd *Reader) step() error {
	er := rd.er
	if rd.segEnd >= 0 && er.Pos() >= rd.segEnd {
		return io.EOF
	}
	if rd.inCluster && rd.clusterEnd >= 0 && er.Pos() >= rd.clusterEnd {
		rd.inCluster = false
	}
	e, err := er.Next()
	if err != nil {
		if err == io.ErrUnexpectedEOF {
			return io.EOF // truncated file: stop cleanly
		}
		return err
	}
	if rd.bound > 0 && (e.Data > rd.bound || e.End() > rd.bound && e.ID != idCluster && e.ID != idSegment) {
		return ErrFormat
	}
	switch e.ID {
	case idCluster:
		rd.enterCluster(e)
		return nil
	case idTimestamp:
		p, err := er.Payload(e, 8)
		if err != nil {
			return err
		}
		rd.clusterTS = int64(readUint(p))
		return nil
	case idSimpleBlock:
		p, err := er.Payload(e, rd.maxBlock)
		if err != nil {
			return eofOK(err)
		}
		rd.blockSize = e.Size
		return rd.block(p, e.Offset, true, -1, 0, false, nil)
	case idBlockGroup:
		p, err := er.Payload(e, rd.maxBlock)
		if err != nil {
			return eofOK(err)
		}
		rd.blockSize = e.Size
		var blk, extra []byte
		dur := int64(-1)
		var pad int64
		ref := false
		children(p, func(id uint32, d []byte) error {
			switch id {
			case idBlock:
				blk = d
			case idBlockDuration:
				dur = int64(readUint(d))
			case idReferenceBlock:
				ref = true
			case idDiscardPadding:
				pad = min(readInt(d), int64(time.Hour)) // no packet is longer
			case idBlockAdditions:
				extra = additional(d)
			}
			return nil
		})
		if blk == nil {
			return nil
		}
		return rd.block(blk, e.Offset, !ref, dur, pad, true, extra)
	case idEBML, idSegment:
		// A chained segment in a live stream: skip its header.
		if e.ID == idEBML && e.Size >= 0 {
			return er.Skip(e.Size)
		}
		if e.ID == idSegment {
			rd.segEnd = e.End()
		}
		return nil
	}
	if e.Size < 0 {
		return ErrFormat
	}
	if e.ID == idChapters && !rd.chaptersRead && e.Size <= rd.maxHeader {
		p, err := er.Payload(e, rd.maxHeader)
		if err != nil {
			return eofOK(err)
		}
		rd.parseChapters(p)
		return nil
	}
	if e.ID == idCues && !rd.cuesRead && e.Size <= rd.maxHeader {
		p, err := er.Payload(e, rd.maxHeader)
		if err != nil {
			return eofOK(err)
		}
		// Too many cues found here drops the index (Seek then scans
		// the clusters) but does not end the stream.
		rd.parseCues(p)
		rd.sortCues()
		return nil
	}
	return eofOK(er.Skip(e.Size))
}

func eofOK(err error) error {
	if err == io.ErrUnexpectedEOF {
		return io.EOF
	}
	return err
}

// additional returns the BlockAdditional with the ID 1 of the BlockAdditions
// of a BlockGroup, or nil.
func additional(p []byte) (extra []byte) {
	children(p, func(id uint32, more []byte) error {
		if id != idBlockMore {
			return nil
		}
		var data []byte
		addID := uint64(1) // the default
		children(more, func(id uint32, d []byte) error {
			switch id {
			case idBlockAddID:
				addID = readUint(d)
			case idBlockAdditional:
				data = d
			}
			return nil
		})
		if addID == 1 && len(data) > 0 {
			extra = data
		}
		return nil
	})
	return extra
}

// block splits a Block or SimpleBlock into frames. extra is the
// BlockAdditional of a BlockGroup.
func (rd *Reader) block(p []byte, pos int64, key bool, dur, pad int64, group bool, extra []byte) error {
	num, n, ok := vint(p)
	if !ok || num < 0 || len(p) < n+3 {
		return nil // damaged block: skip
	}
	ti := rd.tinfo[uint64(num)]
	if ti == nil {
		return nil
	}
	t := &rd.tracks[ti.idx]
	rel := int64(int16(uint16(p[n])<<8 | uint16(p[n+1])))
	flags := p[n+2]
	p = p[n+3:]
	if !group {
		key = flags&0x80 != 0
	}
	invisible := flags&0x08 != 0
	// Every packet of these stands alone, whether the muxer marked it or
	// not: GStreamer's leaves the key flag off all sound.
	switch t.Codec {
	case media.CodecAAC, media.CodecAC3, media.CodecEAC3, media.CodecALAC, media.CodecFLAC,
		media.CodecMP3, media.CodecOpus, media.CodecPCM, media.CodecVorbis:
		key = true
	}
	if ti.err != nil {
		return ti.err
	}
	frames, err := unlace(p, (flags>>1)&3)
	if err != nil {
		return nil
	}
	if len(ti.enc.frame) > 0 {
		budget := rd.maxDecoded
		for i, f := range frames {
			d, err := decodeContent(&rd.inf, f, ti.enc.frame, budget)
			if err != nil {
				return &TrackError{Track: t.ID, Err: err}
			}
			budget -= int64(len(d))
			if budget < 0 {
				return &TrackError{Track: t.ID, Err: wrapf(ErrTooLarge, "decoded block larger than %d bytes", rd.maxDecoded)}
			}
			frames[i] = d
		}
	}
	// A packet must not keep a large element alive of which it is a small part:
	// who counts what packets take sees only their data.
	kept := int64(len(extra))
	for _, f := range frames {
		kept += int64(len(f))
	}
	if rd.blockSize > 2*kept+4096 {
		for i, f := range frames {
			frames[i] = bytes.Clone(f)
		}
		extra = bytes.Clone(extra)
	}
	ts := (rd.clusterTS + rel) * rd.mult
	defDur := int64(0)
	if ti.defaultDur > 0 {
		defDur = ti.defaultDur * rd.ticks / 1e9
	}
	var total int64
	if dur >= 0 {
		total = dur * rd.mult
	}
	// Only the block has a time. Those of the frames after the first come from
	// the lengths, each rounded to the nearest tick from the start of the
	// block, so that the rounding does not add up (#419).
	rest, first := int64(0), true
	length := func(n, rate int64) int64 {
		if first && len(frames) > 1 {
			rest = rate / 2
		}
		first = false
		rest += n * rd.ticks % rate
		d := n*rd.ticks/rate + rest/rate
		rest %= rate
		return d
	}
	for i, f := range frames {
		pk := media.Packet{Track: t.ID, PTS: ts, DTS: ts, Key: key, Data: f, Discard: invisible, Pos: pos}
		if len(frames) == 1 {
			pk.Additional = extra // of a laced block it cannot say whose it is
		}
		fs := int64(-1)
		if ti.samples != nil && ti.rate > 0 {
			fs = ti.samples(f)
		}
		switch {
		case dur >= 0 && len(frames) == 1:
			pk.Duration = total
		case defDur > 0:
			pk.Duration = length(ti.defaultDur, 1e9)
		case fs >= 0:
			pk.Duration = length(fs, ti.rate)
		case dur >= 0:
			pk.Duration = total / int64(len(frames))
		}
		if i == len(frames)-1 && pad > 0 && fs >= 0 {
			// Some muxers have taken the padding off BlockDuration already
			// (#418), so begin with the length that the codec gives.
			pk.Duration = fs * rd.ticks / ti.rate
		}
		if i == len(frames)-1 && pad > 0 {
			pk.Padding = time.Duration(pad)
		}
		if i == len(frames)-1 && pad > 0 && pk.Duration > 0 {
			pk.Duration -= pad * rd.ticks / 1e9
			if pk.Duration < 0 {
				pk.Duration = 0
			}
		}
		ts += pk.Duration
		if i > 0 && len(frames) > 1 {
			pk.Key = pk.Key && t.Kind == media.KindAudio
		}
		rd.queue = append(rd.queue, pk)
	}
	return nil
}

// unlace splits laced frames.
func unlace(p []byte, lacing byte) ([][]byte, error) {
	if lacing == 0 {
		return [][]byte{p}, nil
	}
	if len(p) < 1 {
		return nil, ErrFormat
	}
	n := int(p[0]) + 1
	p = p[1:]
	sizes := make([]int, n)
	switch lacing {
	case 1: // Xiph
		total := 0
		for i := 0; i < n-1; i++ {
			for {
				if len(p) == 0 {
					return nil, ErrFormat
				}
				v := int(p[0])
				p = p[1:]
				sizes[i] += v
				if sizes[i] > len(p)-total { // also keeps the sum from wrapping on 32-bit
					return nil, ErrFormat
				}
				if v != 255 {
					break
				}
			}
			total += sizes[i]
		}
		if total > len(p) {
			return nil, ErrFormat
		}
		sizes[n-1] = len(p) - total
	case 3: // EBML
		if n == 1 { // one frame: no size fields
			sizes[0] = len(p)
			break
		}
		v, l, ok := vint(p)
		if !ok || v < 0 || v > int64(len(p)) {
			return nil, ErrFormat
		}
		p = p[l:]
		sizes[0] = int(v)
		total := sizes[0]
		for i := 1; i < n-1; i++ {
			if len(p) == 0 {
				return nil, ErrFormat
			}
			d, l, ok := svint(p)
			if !ok {
				return nil, ErrFormat
			}
			p = p[l:]
			s := int64(sizes[i-1]) + d
			if s < 0 || s > int64(len(p)-total) { // also keeps the sum from wrapping on 32-bit
				return nil, ErrFormat
			}
			sizes[i] = int(s)
			total += sizes[i]
		}
		if total > len(p) {
			return nil, ErrFormat
		}
		sizes[n-1] = len(p) - total
	case 2: // fixed
		if len(p)%n != 0 {
			return nil, ErrFormat
		}
		for i := range sizes {
			sizes[i] = len(p) / n
		}
	}
	out := make([][]byte, n)
	for i, s := range sizes {
		out[i] = p[:s]
		p = p[s:]
	}
	return out, nil
}

// Seek moves to the last key frame at or before t on the given track
// (0: the first video track, else the first track), found through the
// Cues or, without them, by scanning cluster headers. Of several key
// frames in a cluster with the same time it takes the first. For tracks
// with a seek pre-roll (Opus), t is moved back by it first. A t less than
// 0 reaches packets from before the start, which a cut file can have; a t
// before the first packet means that one. The next packet is that key
// frame (packets of other tracks stored after it follow); callers that
// need an exact position decode from there and drop frames before t.
//
// Without Cues, when the last cluster at or before t starts between two
// key frames, Seek goes back over a limited number of clusters for a video
// track. If it finds none, the next packet is no key frame. The scan takes
// one cluster timed after t, between earlier ones, for a damaged time.
//
// Damage met after the key frame is not an error of Seek: ReadPacket
// returns it after the packets before it. Going back, Seek takes no key
// frame from before damage, as reading from there would not reach t.
func (rd *Reader) Seek(track int, t time.Duration) error {
	if !rd.er.Seekable() {
		return errors.New("matroska: Seek needs an io.ReadSeeker")
	}
	tr := rd.seekTrack(track)
	if tr == nil {
		return errors.New("matroska: no such track")
	}
	t = seekat.Before(t, tr.SeekPreroll)
	target := floorDiv(media.FromDuration(t, rd.ticks), rd.mult)
	if !rd.cuesRead && rd.cuesPos >= 0 {
		rd.loadCues()
	}
	try := []int64{rd.firstClu}
	if len(rd.cues) > 0 {
		own := rd.hasCues(uint64(tr.ID)) // once: the loop is O(cues)
		for _, c := range rd.cues {
			if c.time > target {
				break
			}
			if c.track == uint64(tr.ID) || !own {
				try[0] = c.pos
			}
		}
	} else {
		try = rd.scanClusters(target)
	}
	last := len(try) - 1
	if try[last] < 0 {
		return errors.New("matroska: no clusters")
	}
	found, _, err := rd.seekCluster(try[last:], tr.ID, target*rd.mult)
	if found || err != nil || last == 0 || tr.Kind != media.KindVideo {
		return err
	}
	// A cluster can start between two key frames, and in a file without
	// Cues only reading it tells: then go back, by more each time, up to
	// where the try before began. Damage without a key frame after it ends
	// this, as reading from before it would not reach t.
	for back := 0; back < last; {
		end := last - back
		back = min(2*back+1, last)
		found, damaged, _ := rd.seekCluster(try[last-back:end+1], tr.ID, target*rd.mult)
		if found {
			return nil
		}
		if damaged {
			break
		}
	}
	_, _, err = rd.seekCluster(try[last:], tr.ID, target*rd.mult)
	return err
}

// seekCluster moves to the cluster at clu[0] and there to the key frame
// alignKey finds; clu and the results are those of alignKey.
func (rd *Reader) seekCluster(clu []int64, track int, target int64) (found, damaged bool, err error) {
	if err := rd.er.SeekTo(clu[0]); err != nil {
		return false, true, err
	}
	rd.queue = rd.queue[:0]
	for _, ti := range rd.tinfo {
		ti.restart(clu[0] != rd.firstClu)
	}
	rd.inCluster = false
	rd.eof = false
	return rd.alignKey(clu, track, target)
}

// minAlign is the least bound of alignKey, in bytes: with a small
// MaxPacket a Seek still reads ahead to the key frame. A variable so
// tests can lower it.
var minAlign int64 = 64 << 20

// alignKey reads ahead from a cluster start to the last key frame of the
// track at or before target (in ticks) and drops the packets before it.
// It stops early, at the last key frame so far, after 1<<14 packets or
// when the ones it holds came from more than a bound of bytes, so that
// many large blocks (or small ones that inflate) cannot fill memory. found
// is false when it met no such key frame.
//
// clu holds the offset of the cluster to begin at. With just that one, the
// read ends after target; damage after a key frame ends it too, and the
// reader is left to meet it again.
//
// With more, those are the clusters that follow, and the read ends at the
// last one, from where an earlier call found no key frame. After damage it
// drops what it holds, counts both bounds anew and goes on at the next
// cluster, so that a key frame found has none after it; damaged reports
// whether it met any. An element that reaches past the last cluster is
// damage and is not read, so that no call reads what another one did.
func (rd *Reader) alignKey(clu []int64, track int, target int64) (found, damaged bool, err error) {
	back := len(clu) > 1
	segEnd := rd.segEnd
	if back {
		rd.bound = clu[len(clu)-1]
		defer func() { rd.bound = 0 }()
	}
	var buf []media.Packet
	limit := max(rd.maxBlock, minAlign)
	held := int64(0)
	keyAt := int64(math.MinInt64) // the time of the key frame held
read:
	for n := 0; n < 1<<14 && held <= limit; n++ {
		rd.blockSize = 0
		for len(rd.queue) == 0 && !rd.eof {
			pos := rd.er.Pos()
			if back {
				for len(clu) > 0 && clu[0] <= pos {
					clu = clu[1:]
				}
				if len(clu) == 0 {
					break
				}
			}
			err := rd.step()
			var te *TrackError
			if err == nil || errors.As(err, &te) {
				continue // te: a block of an undecodable track, skip it
			}
			switch {
			case back:
				if err != io.EOF && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrTooLarge) {
					return false, true, err // the file cannot be read
				}
				clear(buf)
				buf, n, held, keyAt, found, damaged = buf[:0], 0, 0, math.MinInt64, false, true
				rd.segEnd = segEnd // damage can look like a Segment
				if err := rd.er.SeekTo(clu[0]); err != nil {
					return false, true, err
				}
			case err == io.EOF:
				rd.eof = true
			case !found:
				return false, true, err
			default:
				if err := rd.er.SeekTo(pos); err != nil {
					return false, true, err
				}
				break read
			}
		}
		if len(rd.queue) == 0 {
			break
		}
		p := rd.queue[0]
		rd.queue = rd.queue[1:]
		// Times are often rounded to milliseconds, so short audio frames
		// can share one; the first of them is the one to begin at.
		if p.Track == track && p.Key && p.PTS <= target && p.PTS > keyAt {
			clear(buf) // the packets before the key frame are not needed
			buf, held, keyAt, found = buf[:0], 0, p.PTS, true
		}
		buf = append(buf, p)
		// A frame may share its block's bytes or have inflated from them.
		held += rd.blockSize + int64(len(p.Data))
		if p.Track == track && p.PTS > target && !back {
			break // going back, a time past the target is damage
		}
	}
	if back && !found {
		rd.segEnd = segEnd
	}
	rd.queue = append(buf, rd.queue...)
	return found, damaged, nil
}

func (rd *Reader) seekTrack(id int) *media.Track {
	for i := range rd.tracks {
		if id == 0 && rd.tracks[i].Kind == media.KindVideo || rd.tracks[i].ID == id {
			return &rd.tracks[i]
		}
	}
	if id == 0 && len(rd.tracks) > 0 {
		return &rd.tracks[0]
	}
	return nil
}

func (rd *Reader) hasCues(track uint64) bool {
	rd.hasCuesCalls++
	for _, c := range rd.cues {
		if c.track == track {
			return true
		}
	}
	return false
}

// loadCues reads the Cues at cuesPos. A missing or unreadable Cues
// element, or one with too many cues, leaves no cues: Seek then scans
// the clusters.
func (rd *Reader) loadCues() {
	er := rd.er
	save := er.Pos()
	defer er.SeekTo(save)
	rd.cuesRead = true
	if er.SeekTo(rd.cuesPos) != nil {
		return
	}
	e, err := er.Next()
	if err != nil || e.ID != idCues {
		return
	}
	p, err := er.Payload(e, rd.maxHeader)
	if err != nil {
		return
	}
	rd.parseCues(p)
	rd.sortCues()
}

// clusterTime reads the Timestamp of cluster e, whose header was read
// last. ok is false when e has none before its blocks. The reader is left
// after the Timestamp or, without one, at a child of e or at its end.
func (rd *Reader) clusterTime(e Element) (ms int64, ok bool, err error) {
	er := rd.er
	// A CRC-32 may come before the Timestamp, as in the files of ffmpeg.
	// The first child is read whatever the size says: it stays 0 when a
	// recording is cut off.
	for first := true; first || e.Size < 0 || er.Pos() < e.End(); first = false {
		c, err := er.Next()
		if err != nil {
			return 0, false, err
		}
		if c.ID == idSimpleBlock || c.ID == idBlockGroup || c.ID == idCluster {
			return 0, false, er.SeekTo(c.Offset)
		}
		if c.ID == idTimestamp {
			p, err := er.Payload(c, 8)
			return int64(readUint(p)), err == nil, err
		}
		if c.Size < 0 || e.Size >= 0 && c.End() > e.End() {
			return 0, false, ErrFormat
		}
		if err := er.Skip(c.Size); err != nil {
			return 0, false, err
		}
	}
	return 0, false, nil
}

// maxBack is how many clusters, at least, Seek can go back over in a file
// without Cues to find a key frame.
const maxBack = 256

// scanClusters walks the cluster headers from the first cluster and
// returns the offsets of the last ones starting at or before target, no
// more than 2*maxBack. It is never empty: the first cluster always counts.
// One cluster timed after target does not end the walk, as its Timestamp
// may be damaged; two do, unless a cluster between them goes on from the
// times before.
func (rd *Reader) scanClusters(target int64) []int64 {
	er := rd.er
	best := []int64{rd.firstClu}
	if er.SeekTo(rd.firstClu) != nil {
		return best
	}
	past := false                  // a cluster after target was met
	latest := int64(math.MinInt64) // the time of the last one taken
	for {
		e, err := er.Next()
		if err != nil {
			return best
		}
		if e.ID != idCluster {
			if e.Size < 0 || er.Skip(e.Size) != nil {
				return best
			}
			continue
		}
		ms, ok, err := rd.clusterTime(e)
		if err != nil {
			if e.Size < 0 || er.SeekTo(e.End()) != nil {
				return best
			}
			continue // damaged inside: its size leads on to the next one
		}
		switch {
		case !ok:
		case ms > target:
			if past {
				return best
			}
			past = true
		case !past || ms >= latest:
			past, latest = false, ms
		}
		// Nor is one without a time, or with one out of order, taken
		// after a cluster timed after target.
		if !past && e.Offset != best[len(best)-1] {
			if len(best) == 2*maxBack {
				best = append(best[:0], best[maxBack:]...)
			}
			best = append(best, e.Offset)
		}
		if e.Size < 0 {
			// Unknown-size cluster: walk its children to find the next one.
			for {
				c, err := er.Next()
				if err != nil {
					return best
				}
				if c.ID == idCluster {
					er.SeekTo(c.Offset)
					break
				}
				if c.Size < 0 || er.Skip(c.Size) != nil {
					return best
				}
			}
			continue
		}
		if er.SeekTo(e.End()) != nil {
			return best
		}
	}
}
