package tags

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
)

// Limits used when an Options field is zero.
const (
	// DefaultMaxBytes is the default for Options.MaxBytes: 64 MiB.
	DefaultMaxBytes = 64 << 20
	// DefaultMaxFields is the default for Options.MaxFields.
	DefaultMaxFields = 4096
	// DefaultMaxPictures is the default for Options.MaxPictures.
	DefaultMaxPictures = 32
)

// maxDepth bounds the nesting of Matroska SimpleTags and MP4 boxes.
const maxDepth = 16

// Errors Read returns, possibly wrapped.
var (
	// ErrFormat means the file's container or tag structure is damaged
	// beyond what Read can skip.
	ErrFormat = errors.New("tags: malformed file")
	// ErrTooLarge means the file goes over a limit in Options. It
	// matches media.ErrTooLarge.
	ErrTooLarge = errs.Kind("tags: too large", media.ErrTooLarge)
	// ErrUnknownFormat means the file is not one of the formats in the
	// package doc and has no APEv2 or ID3v1 tag. It matches
	// media.ErrUnsupported and errors.ErrUnsupported.
	ErrUnknownFormat = errs.Kind("tags: unrecognized file format", media.ErrUnsupported)
)

// Container names for Tags.Format.
const (
	FormatMP3      = "mp3"
	FormatFLAC     = "flac"
	FormatOgg      = "ogg"
	FormatMP4      = "mp4"
	FormatMatroska = "matroska"
)

// Tag names for Tags.Sources and Field.Source.
const (
	SourceID3v22    = "id3v2.2"
	SourceID3v23    = "id3v2.3"
	SourceID3v24    = "id3v2.4"
	SourceID3v1     = "id3v1"
	SourceAPEv2     = "apev2"
	SourceVorbis    = "vorbis" // Vorbis comments in FLAC or Ogg
	SourceMP4       = "mp4"    // iTunes ilst items
	SourceMatroska  = "matroska"
	sourceContainer = "container" // Matroska Info title, not a tag
)

// Options bounds what Read loads. A nil *Options means all defaults.
type Options struct {
	// MaxBytes bounds the tag data Read loads into memory for one file,
	// all tags and pictures together, counting decompressed and decoded
	// sizes and the keys Read builds (such as "TXXX:" plus a
	// description, or a nested Matroska tag path), in bytes. Zero or
	// negative means DefaultMaxBytes.
	MaxBytes int64
	// MaxFields bounds the number of values in Tags.Fields. Zero or
	// negative means DefaultMaxFields.
	MaxFields int
	// MaxPictures bounds len(Tags.Pictures). Zero or negative means
	// DefaultMaxPictures.
	MaxPictures int
	// SkipPictures leaves Tags.Pictures empty and skips picture data
	// without loading it where the format allows (FLAC PICTURE blocks,
	// Matroska attachments, MP4 covr items), for scans that only need
	// text. Write keeps the file's pictures for Tags read this way while
	// their Pictures stays empty, as with WriteOptions.KeepPictures.
	SkipPictures bool
}

// Tags is the summary of a file's metadata. Text fields are UTF-8; a
// field the file does not have is empty or zero. Where a tag holds
// several values for one field (two ARTIST comments, an ID3v2.4 frame
// with NUL-separated values) they are joined with "; ".
type Tags struct {
	// Format is the container, one of the Format constants, or empty
	// for a file known only by its tags (APEv2 or ID3v1 at the end, or
	// ID3v2 in front of audio that is neither MP3 nor FLAC).
	Format string
	// Sources lists the tags found, one of the Source constants each,
	// in the order their values are preferred.
	Sources []string

	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Composer    string
	Genre       string // ID3v1 genre numbers are resolved to names
	Comment     string
	// Date is the release or recording date as the tag stores it
	// ("2019", "2019-04-05"); Year is its year, 0 if none.
	Date string
	Year int

	// Track and Disc numbers start at 1; TrackTotal and DiscTotal are
	// the counts. Zero means not set.
	Track, TrackTotal int
	Disc, DiscTotal   int

	ReplayGain ReplayGain

	// Duration is the playing time, 0 when unknown. For a constant bit
	// rate MP3 without a Xing or Info header it is estimated from the
	// bit rate and the audio size.
	Duration time.Duration

	// Pictures holds the embedded images, from the preferred tag that
	// has any, in file order.
	Pictures []Picture

	// Fields holds every text value of every tag in file order, as the
	// tag stores it, one entry per value.
	Fields []Field

	// picturesSkipped marks Tags read with Options.SkipPictures: Write
	// then keeps the file's pictures unless Pictures was set.
	picturesSkipped bool
}

// ReplayGain holds ReplayGain 2.0 values.
type ReplayGain struct {
	// TrackGain and AlbumGain are in dB; HasTrack and HasAlbum report
	// whether the gain is set.
	TrackGain, AlbumGain float64
	HasTrack, HasAlbum   bool
	// TrackPeak and AlbumPeak are linear sample peaks, 1.0 being full
	// scale; 0 means not set.
	TrackPeak, AlbumPeak float64
}

// Field is one raw tag value.
type Field struct {
	// Source is the tag it came from, one of the Source constants.
	Source string
	// Key is the tag's own name: the ID3v2 frame ID ("TIT2", or
	// "TXXX:description", and "COMM:description" and "USLT:description"
	// for those frames when the description is not empty), the Vorbis
	// comment or APEv2 key as stored, the MP4 item type ("©nam", or
	// "----:mean:name" for freeform items), the Matroska TagName (nested
	// names joined with "/"), or the ID3v1 field name ("title").
	Key   string
	Value string
}

// Get returns the first value in t.Fields whose key matches key, ignoring
// ASCII case, and whether there is one.
func (t *Tags) Get(key string) (string, bool) {
	for _, f := range t.Fields {
		if strings.EqualFold(f.Key, key) {
			return f.Value, true
		}
	}
	return "", false
}

// Cover returns the front cover, or else the first picture, or nil when
// t has no pictures. The result points into t.Pictures.
func (t *Tags) Cover() *Picture {
	for i := range t.Pictures {
		if t.Pictures[i].Type == PictureFrontCover {
			return &t.Pictures[i]
		}
	}
	if len(t.Pictures) > 0 {
		return &t.Pictures[0]
	}
	return nil
}

// Picture is an embedded image.
type Picture struct {
	Type PictureType
	// MIME is the image type, such as "image/jpeg"; when the tag does
	// not say, Read sniffs JPEG, PNG, GIF, BMP and WebP data.
	MIME        string
	Description string
	// Width and Height in pixels, 0 when the tag does not say (only
	// FLAC picture blocks do; Read does not decode images).
	Width, Height int
	Data          []byte
}

// PictureType is the ID3v2 APIC picture type, also used by FLAC.
type PictureType uint8

// Picture types (ID3v2.4 section 4.14).
const (
	PictureOther PictureType = iota
	PictureFileIcon
	PictureOtherFileIcon
	PictureFrontCover
	PictureBackCover
	PictureLeaflet
	PictureMedia
	PictureLeadArtist
	PictureArtist
	PictureConductor
	PictureBand
	PictureComposer
	PictureLyricist
	PictureRecordingLocation
	PictureDuringRecording
	PictureDuringPerformance
	PictureScreenCapture
	PictureBrightFish
	PictureIllustration
	PictureBandLogo
	PicturePublisherLogo
)

var pictureNames = [...]string{"other", "file icon", "other file icon", "front cover", "back cover",
	"leaflet", "media", "lead artist", "artist", "conductor", "band", "composer", "lyricist",
	"recording location", "during recording", "during performance", "screen capture",
	"bright coloured fish", "illustration", "band logo", "publisher logo"}

// String returns the type's name as the ID3v2 specification gives it, in
// lower case, or "type N" for an unknown value.
func (p PictureType) String() string {
	if int(p) < len(pictureNames) {
		return pictureNames[p]
	}
	return "type " + strconv.Itoa(int(p))
}

// ReadFile opens the named file and reads its tags with Read.
func ReadFile(name string, opt *Options) (*Tags, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return Read(f, st.Size(), opt)
}

// Read reads the tags of the size-byte file r. It returns ErrFormat,
// ErrTooLarge or ErrUnknownFormat (wrapped) for a file it cannot read,
// or an error from r. The returned Tags do not alias r. Read may be
// called from several goroutines at once if r allows concurrent ReadAt
// calls, as *os.File does.
func Read(r io.ReaderAt, size int64, opt *Options) (*Tags, error) {
	s := newState(r, size, opt)
	if err := s.run(); err != nil {
		return nil, err
	}
	return s.result(), nil
}

// part is what one tag contributes: its raw fields and pictures, and the
// summary values in canonical keys.
type part struct {
	source string
	vals   map[string][]string
	pics   []Picture
}

// Canonical keys.
const (
	kTitle       = "title"
	kArtist      = "artist"
	kAlbum       = "album"
	kAlbumArtist = "albumartist"
	kComposer    = "composer"
	kGenre       = "genre"
	kComment     = "comment"
	kDate        = "date"
	kTrack       = "track"
	kTrackTotal  = "tracktotal"
	kDisc        = "disc"
	kDiscTotal   = "disctotal"
	kRGTrackGain = "rgtrackgain"
	kRGTrackPeak = "rgtrackpeak"
	kRGAlbumGain = "rgalbumgain"
	kRGAlbumPeak = "rgalbumpeak"
	kR128Track   = "r128track"
	kR128Album   = "r128album"
	kTDAT        = "tdat" // ID3v2.3 TDAT, merged into kDate
	kTIME        = "time" // ID3v2.3 TIME, written with the date but not read
)

func (p *part) add(key, v string) {
	v = strings.TrimSpace(strings.TrimRight(v, "\x00"))
	if v == "" {
		return
	}
	if p.vals == nil {
		p.vals = map[string][]string{}
	}
	p.vals[key] = append(p.vals[key], v)
}

// state is one Read call.
type state struct {
	r        io.ReaderAt
	size     int64
	opt      Options
	budget   int64
	nfields  int
	npics    int
	format   string
	parts    []*part // in priority order
	fields   []Field
	duration time.Duration
	lay      *layout // set only by the write pass
}

func newState(r io.ReaderAt, size int64, opt *Options) *state {
	s := &state{r: r, size: size}
	if opt != nil {
		s.opt = *opt
	}
	if s.opt.MaxBytes <= 0 {
		s.opt.MaxBytes = DefaultMaxBytes
	}
	if s.opt.MaxFields <= 0 {
		s.opt.MaxFields = DefaultMaxFields
	}
	if s.opt.MaxPictures <= 0 {
		s.opt.MaxPictures = DefaultMaxPictures
	}
	s.budget = s.opt.MaxBytes
	return s
}

// spend takes n bytes from the budget.
func (s *state) spend(n int64) error {
	if n < 0 || n > s.budget {
		return fmt.Errorf("%w: tag data over %d bytes", ErrTooLarge, s.opt.MaxBytes)
	}
	s.budget -= n
	return nil
}

// read loads n bytes at off, counting them against the budget. Reading
// past the end of the file is ErrFormat.
func (s *state) read(off, n int64) ([]byte, error) {
	if off < 0 || n < 0 || off > s.size || n > s.size-off {
		return nil, fmt.Errorf("%w: data past the end of the file", ErrFormat)
	}
	if err := s.spend(n); err != nil {
		return nil, err
	}
	return s.readFree(off, n)
}

// readFree reads n bytes at off without counting them; for small
// fixed-size headers only.
func (s *state) readFree(off, n int64) ([]byte, error) {
	if off < 0 || n < 0 || off > s.size || n > s.size-off {
		return nil, fmt.Errorf("%w: data past the end of the file", ErrFormat)
	}
	b := make([]byte, n)
	m, err := s.r.ReadAt(b, off)
	if m == len(b) {
		return b, nil
	}
	if err == io.EOF || err == nil {
		err = fmt.Errorf("%w: file shorter than its size", ErrFormat)
	}
	return nil, err
}

// textField records a raw text value stored as raw: invalid UTF-8 is
// shown as U+FFFD, and for Write the stored value is kept when the
// Field differs from it (#575).
func (s *state) textField(src, key, raw string) error {
	v := strings.ToValidUTF8(raw, "\uFFFD")
	n := len(s.fields)
	if err := s.field(src, key, v); err != nil {
		return err
	}
	if s.lay != nil && len(s.fields) > n && s.fields[n].Value != raw {
		if s.lay.raw == nil {
			s.lay.raw = map[Field][]string{}
		}
		s.lay.raw[s.fields[n]] = append(s.lay.raw[s.fields[n]], raw)
	}
	return nil
}

// field records a raw value.
func (s *state) field(src, key, value string) error {
	value = strings.TrimRight(value, "\x00")
	if value == "" {
		return nil
	}
	if s.nfields >= s.opt.MaxFields {
		return fmt.Errorf("%w: more than %d fields", ErrTooLarge, s.opt.MaxFields)
	}
	s.nfields++
	s.fields = append(s.fields, Field{Source: src, Key: key, Value: value})
	return nil
}

// picture adds a picture to p, checking the count limit.
func (s *state) picture(p *part, pic Picture) error {
	if s.opt.SkipPictures || len(pic.Data) == 0 {
		return nil
	}
	if s.npics >= s.opt.MaxPictures {
		return fmt.Errorf("%w: more than %d pictures", ErrTooLarge, s.opt.MaxPictures)
	}
	s.npics++
	if pic.MIME == "" || !strings.Contains(pic.MIME, "/") {
		pic.MIME = sniffImage(pic.Data, pic.MIME)
	}
	p.pics = append(p.pics, pic)
	return nil
}

// sniffImage names the image type of b, or maps an ID3v2.2 format name.
func sniffImage(b []byte, hint string) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("GIF8")):
		return "image/gif"
	case bytes.HasPrefix(b, []byte("BM")):
		return "image/bmp"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	switch strings.ToUpper(hint) {
	case "JPG", "JPEG":
		return "image/jpeg"
	case "PNG":
		return "image/png"
	}
	return hint
}

func (s *state) run() error {
	if s.size < 4 {
		return ErrUnknownFormat
	}
	head, err := s.readFree(0, min(s.size, 12))
	if err != nil {
		return err
	}
	switch {
	case string(head[:3]) == "ID3":
		return s.readMP3OrFLAC()
	case string(head[:4]) == "fLaC":
		return s.readFLAC(0)
	case string(head[:4]) == "OggS":
		return s.readOgg()
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		return s.readMP4()
	case string(head[:4]) == "\x1A\x45\xDF\xA3":
		return s.readMatroska()
	}
	if _, ok := mp3Header(head); ok {
		s.format = FormatMP3
		end, err := s.readEndTags()
		if err != nil {
			return err
		}
		s.mp3Duration(0, end)
		return nil
	}
	if _, err := s.readEndTags(); err != nil {
		return err
	}
	if len(s.parts) == 0 {
		return ErrUnknownFormat
	}
	return nil
}

// result builds the summary.
func (s *state) result() *Tags {
	t := &Tags{Format: s.format, Duration: s.duration, Fields: s.fields, picturesSkipped: s.opt.SkipPictures}
	for _, p := range s.parts {
		if p.source != sourceContainer {
			t.Sources = append(t.Sources, p.source)
		}
	}
	get := func(key string) []string {
		for _, p := range s.parts {
			if v := p.vals[key]; len(v) > 0 {
				return v
			}
		}
		return nil
	}
	str := func(key string) string { return strings.Join(get(key), "; ") }
	t.Title = str(kTitle)
	t.Artist = str(kArtist)
	t.Album = str(kAlbum)
	t.AlbumArtist = str(kAlbumArtist)
	t.Composer = str(kComposer)
	t.Genre = str(kGenre)
	if c := get(kComment); len(c) > 0 {
		t.Comment = c[0]
	}
	if d := get(kDate); len(d) > 0 {
		t.Date = d[0]
		t.Year = parseYear(d[0])
	}
	t.Track, t.TrackTotal = numPair(get(kTrack))
	if n := firstNum(get(kTrackTotal)); n > 0 {
		t.TrackTotal = n
	}
	t.Disc, t.DiscTotal = numPair(get(kDisc))
	if n := firstNum(get(kDiscTotal)); n > 0 {
		t.DiscTotal = n
	}
	rg := &t.ReplayGain
	rg.TrackGain, rg.HasTrack = gain(get(kRGTrackGain))
	rg.AlbumGain, rg.HasAlbum = gain(get(kRGAlbumGain))
	rg.TrackPeak, _ = gain(get(kRGTrackPeak))
	rg.AlbumPeak, _ = gain(get(kRGAlbumPeak))
	if !rg.HasTrack {
		rg.TrackGain, rg.HasTrack = r128(get(kR128Track))
	}
	if !rg.HasAlbum {
		rg.AlbumGain, rg.HasAlbum = r128(get(kR128Album))
	}
	if rg.TrackPeak < 0 {
		rg.TrackPeak = 0
	}
	if rg.AlbumPeak < 0 {
		rg.AlbumPeak = 0
	}
	for _, p := range s.parts {
		if len(p.pics) > 0 {
			t.Pictures = p.pics
			break
		}
	}
	return t
}

// parseYear returns the year a date starts with.
func parseYear(d string) int {
	if len(d) < 4 {
		return 0
	}
	y, err := strconv.Atoi(d[:4])
	if err != nil || y <= 0 {
		return 0
	}
	return y
}

// numPair parses "3", "3/12" or "03 / 12".
func numPair(v []string) (n, total int) {
	if len(v) == 0 {
		return 0, 0
	}
	a, b, _ := strings.Cut(v[0], "/")
	return atoi(a), atoi(b)
}

func firstNum(v []string) int {
	if len(v) == 0 {
		return 0
	}
	return atoi(v[0])
}

// atoi parses a small non-negative number, 0 on failure.
func atoi(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 1<<30 {
		return 0
	}
	return n
}

// gain parses "-6.48 dB" or "0.988".
func gain(v []string) (float64, bool) {
	if len(v) == 0 {
		return 0, false
	}
	s := strings.TrimSpace(v[0])
	if len(s) > 2 && strings.EqualFold(s[len(s)-2:], "db") {
		s = strings.TrimSpace(s[:len(s)-2])
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1e6 {
		return 0, false
	}
	return f, true
}

// r128 converts an Opus R128 gain (Q7.8 dB relative to -23 LUFS) to a
// ReplayGain gain (relative to -18 LUFS).
func r128(v []string) (float64, bool) {
	if len(v) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(v[0]))
	if err != nil || n < -32768 || n > 32767 {
		return 0, false
	}
	return float64(n)/256 + 5, true
}
