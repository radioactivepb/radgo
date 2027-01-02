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
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
)

// DefaultPadding is the default for WriteOptions.Padding: 4 KiB.
const DefaultPadding = 4096

// maxPadding bounds WriteOptions.Padding; it is also the largest FLAC
// PADDING block.
const maxPadding = 1<<24 - 1

// maxSlack is how much free space a tag rewritten in place may be left
// with (or WriteOptions.Padding, if larger); with more, as after removing
// a large picture, the file is rewritten so the space is not kept.
const maxSlack = 1 << 20

// Errors Write and WriteFile return, besides those of Read.
var (
	// ErrWriteUnsupported means tags cannot be written to the file's
	// format (see the package doc). It matches media.ErrUnsupported and
	// errors.ErrUnsupported.
	ErrWriteUnsupported = errs.Kind("tags: writing tags to this format is not supported", media.ErrUnsupported)
	// ErrInvalid means a value in the Tags cannot be stored: text that is
	// not valid UTF-8 or holds a NUL, a field key the tag format does not
	// allow, a number out of range, or a picture or tag over the
	// format's size limit.
	ErrInvalid = errors.New("tags: invalid tag value")
)

// WriteOptions configure Write and WriteFile. A nil *WriteOptions means
// all defaults.
type WriteOptions struct {
	// KeepPictures leaves the pictures in the file as they are and
	// ignores Tags.Pictures. Without it, the file's pictures are
	// replaced by Tags.Pictures, so an empty Pictures removes them,
	// except for Tags that Read returned with Options.SkipPictures:
	// while their Pictures is empty, the pictures are kept as if
	// KeepPictures were set.
	KeepPictures bool
	// Padding is the free space, in bytes, left in a tag that has to
	// grow (or is new), so that later edits fit in place. Zero means
	// DefaultPadding; a negative value means none. At most 16 MiB.
	Padding int
	// Atomic makes WriteFile always write a new copy of the file and
	// rename it over the old one, as sys/atomicfile does, even when the
	// new tags fit in place.
	Atomic bool
	// Limits bounds what is loaded from the existing file, as for Read.
	// Its SkipPictures is ignored. Nil means the defaults.
	Limits *Options
}

// WriteFile writes t to the tags of the named file; see Write for what
// is written.
//
// When every changed tag keeps its size (it fits in the space the old
// tag and its padding took, with at most 1 MiB or Padding to spare, or
// is a fixed-size ID3v1 tag), WriteFile overwrites the tags in place
// and syncs the file; the audio is never moved or touched. Otherwise,
// or with WriteOptions.Atomic, it writes the whole file anew next to it
// and renames it over the old one with sys/atomicfile, so after a crash
// the file is either all old or all new. Before anything is written the
// whole result is built, so an error from parsing the file or from a
// value in t leaves the file as it was. An in-place write is one write
// per changed tag: a crash or I/O error during it can leave a damaged
// tag (never damaged audio data, but an MP4 moov box rewritten in place
// can be left damaged: see the package doc); use Atomic where that
// matters more than speed. When the new tags are the same bytes as the
// old ones, nothing is written and the file's modification time does
// not change.
//
// WriteFile is not safe against another process writing the file at the
// same time. The name must be a regular file the caller may write; for
// the atomic replace its folder must be writable too.
func WriteFile(name string, t *Tags, opt *WriteOptions) error {
	if opt == nil {
		opt = &WriteOptions{}
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("tags: %s is not a regular file", name)
	}
	pl, err := makePlan(f, st.Size(), t, opt)
	if err != nil {
		return err
	}
	if !opt.Atomic && pl.inPlace() {
		same, err := pl.unchanged(f)
		if err != nil || same {
			return err
		}
		for _, e := range pl.edits {
			if _, err := f.WriteAt(e.data, e.off); err != nil {
				return err
			}
		}
		return f.Sync()
	}
	af, err := atomicfile.Create(name, nil)
	if err != nil {
		return err
	}
	defer af.Abort()
	if err := pl.writeTo(af, f); err != nil {
		return err
	}
	// Close before the rename: Windows refuses to replace an open file.
	if err := f.Close(); err != nil {
		return err
	}
	return af.Commit()
}

// Write writes a copy of the size-byte file r to w with its tags set
// from t. Reading the result gives back t's summary fields (Title to
// ReplayGain) and, unless pictures are kept (see
// WriteOptions.KeepPictures), its Pictures. Date and Year are compared
// with the file's: when Date differs, it is written and Year follows
// from it; when only Year differs, Date becomes that year. An empty
// Date with a Year above 0 always means that year; to remove the date,
// clear both Date and Year.
//
// Which tags are written depends on the format:
//
//   - MP3: an ID3v2 tag, added if missing, in the file's version when
//     it is 2.3 or 2.4, else 2.4. APEv2 and ID3v1 tags the file
//     already has are updated to match, so no stale value shows
//     through; none is added.
//   - FLAC: the Vorbis comments and PICTURE blocks. An ID3v2 tag in
//     front of the stream is updated to match too.
//   - Ogg Vorbis, Opus and FLAC (the stream Read uses): the comment
//     header, re-paged with the header packets after it. Pictures go
//     into METADATA_BLOCK_PICTURE comments (Vorbis, Opus) or PICTURE
//     packets (FLAC); the Vorbis setup header and other FLAC blocks
//     are kept. When the header takes a different number of pages,
//     the stream's later pages are renumbered and their CRCs
//     rewritten; other streams' pages are not touched. Padding is the
//     zero bytes after the Opus comments or a FLAC PADDING packet;
//     Vorbis has none. An Ogg Skeleton stream is kept true: its header
//     count for the stream and, in version 4.0, the segment length, the
//     offset of the first data page and the offsets of its seek index
//     (an index with no room for a longer offset loses its last key
//     point). A stream whose comment header shares a page
//     with other data gives ErrWriteUnsupported.
//   - MP4 and M4A: the moov/udta/meta/ilst items, added if missing,
//     with a free box after ilst as padding. When moov changes size, a
//     free box right after it takes up the change if it can (when moov
//     shrinks, only while that free box stays within 1 MiB or Padding,
//     or was larger already; the old moov bytes it then covers are
//     zeroed, so removed data does not stay in the file); otherwise
//     the file offsets that point at what moves are corrected: every
//     track's chunk offsets (stco, co64) and offsets of auxiliary
//     information (saio, which encrypted files have) and the item
//     locations (iloc) of meta boxes. Items Read made no Field of are
//     kept as they are; a
//     "covr" item holds the pictures, which lose their Type and
//     Description. The whole moov box is loaded, counted against
//     WriteOptions.Limits. Fragmented files (moof, mvex) give
//     ErrWriteUnsupported, as does a chunk offset that would pass
//     4 GiB in an stco box.
//   - Other files Read knows only by their tags: the ID3v2, APEv2 and
//     ID3v1 tags they have; at least one of the first two.
//
// Matroska files give ErrWriteUnsupported.
//
// The raw values in t.Fields carry over: each tag gets the values whose
// Field.Source is that tag (any ID3v2 version counts for ID3v2), and
// the main tag (ID3v2, Vorbis comments, MP4 ilst, or APEv2 when there
// is no ID3v2) also gets those with an empty Source, so a caller adds a
// value with a key in that tag's own naming (see Field.Key). Where a
// summary field differs from what those raw values give, the raw values
// behind it are replaced by the summary value under the tag's usual
// key (TIT2, TITLE, Title); unchanged ones keep their keys and their
// separate values. So, to change a file's tags and keep the rest, pass
// the Tags Read returned, with summary fields changed; to drop a raw
// value, remove it from Fields. Data the summary and Fields do not
// cover is kept: other ID3v2 frames (except those marked to be
// discarded when the tag changes, and all of them when an ID3v2.2 tag
// is upgraded), other FLAC metadata blocks, binary APEv2 items. The
// Vorbis vendor string is kept. ReplayGain is written as REPLAYGAIN_
// values (MP4: "----:com.apple.iTunes:REPLAYGAIN_" items), gains
// rounded to 0.01 dB and peaks to 6 decimals; except in Opus, where, as
// RFC 7845 section 5.2.1 asks, a changed gain is written as
// R128_TRACK_GAIN or R128_ALBUM_GAIN (gain - 5 dB in 1/256 dB, the
// inverse of what Read does; the limit is on gain - 5 dB within Q7.8,
// so a gain of about -123 to +133 dB is accepted, else ErrInvalid) and
// any REPLAYGAIN_ value for it is removed, and TrackPeak and AlbumPeak
// are not written (a peak comment the file has is kept). MP4 keys are
// the item types as Read gives them ("©nam", "trkn", "----:mean:name"); the
// integer items Read gives as numbers (tmpo, cpil and the like) are
// written back as integers, other values as UTF-8 text.
//
// Each format's own limits apply. ID3v2.3 has one value per frame, so
// several are joined with "; ". Its date frames hold a year (TYER), a
// day and month (TDAT) and a time (TIME), so of a Date that starts
// with a year only the year and the valid "-MM-DD" and "THH:MM" parts
// that follow it in that form are written, and it reads back as "YYYY"
// or "YYYY-MM-DD"; other text goes into TYER whole. ID3v1 truncates to
// 30 bytes. APEv2 has
// one picture per type and only front, back and other cover types.
// Pictures without a MIME type get a sniffed one. Summary text is
// trimmed of surrounding white space, as Read does, and an ID3v2 genre
// that is only a number reads back as the ID3v1 genre of that number.
//
// A raw value in t.Fields that the file holds as it is (same Source,
// Key and Value) is written back unchanged even where Write would not
// accept it from the caller, such as a Vorbis comment key with odd
// characters or a value holding a NUL. That includes Vorbis, APEv2
// and MP4 text Read shows changed (bytes that are not UTF-8 as U+FFFD,
// trailing NULs cut): such a Field, passed back as Read gave it, is
// written with the bytes the file holds. Vorbis comments and APEv2
// text items with no value (empty or only NULs), of which Read makes
// no Field, are kept as stored; a Vorbis one goes after the other
// comments, and is dropped when a new value with its key is written.
// Such Vorbis comments count against WriteOptions.Limits.MaxFields
// together with the fields.
//
// Write returns the errors Read does for a file it cannot parse;
// ErrFormat also for a tag Read could only partly parse (an ID3v2
// frame, APEv2 item or Vorbis comment it had to stop at), since
// rewriting it would lose the rest; ErrWriteUnsupported, also for an
// MP3 whose ID3v2 tag Read could not use (an unknown version, a
// compressed ID3v2.2 tag); ErrInvalid (wrapped) for a value in t it
// cannot store; or an error from r or w. Nothing is written to w before the
// new tags are built, but after an error from r or w, w holds part of
// the file.
func Write(w io.Writer, r io.ReaderAt, size int64, t *Tags, opt *WriteOptions) error {
	if opt == nil {
		opt = &WriteOptions{}
	}
	pl, err := makePlan(r, size, t, opt)
	if err != nil {
		return err
	}
	return pl.writeTo(w, r)
}

// layout is where the tags of a file are, recorded by the write pass.
type layout struct {
	id3         *id3Layout
	flac        *flacLayout
	ogg         *oggLayout
	mp4         *mp4Layout
	ape         *apeLayout
	v1          int64 // offset of the ID3v1 tag, -1 if none
	vendor      string
	vorbisBad   bool     // a Vorbis comment block Read could not parse to its end
	picComments []string // Vorbis comments holding pictures, as stored
	// raw holds, for each Field whose Value is not the value as stored
	// (invalid UTF-8 shown as U+FFFD, trailing NULs cut), the stored
	// values in file order, to write back when the Field is kept
	// (#575).
	raw map[Field][]string
	// vorbisEmpty holds Vorbis comments, as stored, whose value Read
	// made no Field of (empty or only NULs), to keep (#575).
	vorbisEmpty []string
}

type id3Layout struct {
	end    int64 // end of the tag (and footer), where the old tag's space ends
	ver    byte
	read   bool // Read used the tag (a version it knows)
	clean  bool // Read parsed every frame (they end at padding or the tag's end)
	unsync bool // ID3v2.4 tag-level unsynchronisation
	frames []rawFrame
}

// rawFrame is an ID3v2 frame as stored, after tag-level
// unsynchronisation (in ID3v2.2 and 2.3) is undone.
type rawFrame struct {
	id      string
	flags   uint16
	raw     []byte
	decoded bool   // its data could be read (not encrypted, say)
	lang    string // COMM and USLT language
	text    string // COMM and USLT: Field key, NUL, value
}

type flacLayout struct {
	start  int64 // "fLaC"
	end    int64 // the end of the last metadata block: the audio
	blocks []flacBlock
}

type flacBlock struct {
	typ    byte
	off, n int64 // body
}

type apeLayout struct {
	start, end int64 // header (or first item) to end of footer
	items      []apeRaw
	clean      bool // Read parsed every item the footer counts
}

type apeRaw struct {
	key   string
	flags uint32
	val   []byte
}

// edit replaces n bytes at off with data.
type edit struct {
	off, n int64
	data   []byte
}

// plan is the new file: the old one with edits applied in order.
type plan struct {
	size  int64
	edits []edit
	// renum, if set, renumbers the Ogg pages after the last edit.
	renum *oggRenum
}

func (p *plan) inPlace() bool {
	if p.renum != nil {
		return false
	}
	for _, e := range p.edits {
		if int64(len(e.data)) != e.n {
			return false
		}
	}
	return true
}

// unchanged reports whether every edit of an in-place plan writes the
// bytes r already holds.
func (p *plan) unchanged(r io.ReaderAt) (bool, error) {
	for _, e := range p.edits {
		b := make([]byte, len(e.data))
		if _, err := r.ReadAt(b, e.off); err != nil && !(err == io.EOF && e.off+e.n == p.size) {
			return false, err
		}
		if !bytes.Equal(b, e.data) {
			return false, nil
		}
	}
	return true, nil
}

func (p *plan) writeTo(w io.Writer, r io.ReaderAt) error {
	edits := p.edits
	if p.renum != nil {
		// Edits behind where the renumbering starts (pages of other
		// streams, at their old size) are read through it.
		i := 0
		for i < len(edits) && edits[i].off < p.renum.from {
			i++
		}
		if i < len(edits) {
			r, edits = &patched{r, edits[i:]}, edits[:i]
		}
	}
	var pos int64
	for _, e := range edits {
		if err := copyRange(w, r, pos, e.off); err != nil {
			return err
		}
		if _, err := w.Write(e.data); err != nil {
			return err
		}
		pos = e.off + e.n
	}
	if p.renum != nil {
		if err := copyRange(w, r, pos, p.renum.from); err != nil {
			return err
		}
		return p.renum.copy(w, r, p.size)
	}
	return copyRange(w, r, pos, p.size)
}

// patched reads r with edits that keep their size applied.
type patched struct {
	r     io.ReaderAt
	edits []edit
}

func (p *patched) ReadAt(b []byte, off int64) (int, error) {
	n, err := p.r.ReadAt(b, off)
	for _, e := range p.edits {
		from, to := max(off, e.off), min(off+int64(n), e.off+e.n)
		if from < to {
			copy(b[from-off:to-off], e.data[from-e.off:])
		}
	}
	return n, err
}

// copyRange copies r[from:to) to w.
func copyRange(w io.Writer, r io.ReaderAt, from, to int64) error {
	if to <= from {
		return nil
	}
	n, err := io.Copy(w, io.NewSectionReader(r, from, to-from))
	if err == nil && n != to-from {
		err = fmt.Errorf("%w: file shorter than its size", ErrFormat)
	}
	return err
}

// writer builds the new tags of one file.
type writer struct {
	r      io.ReaderAt
	size   int64
	opt    *WriteOptions
	lay    *layout
	t      *Tags          // as given
	tgt    *Tags          // the summary to write
	origin map[Field]bool // the file's own raw values
	// keepPics keeps the file's pictures: WriteOptions.KeepPictures, or
	// Tags from a Read with SkipPictures and no Pictures set since.
	keepPics bool
	budget   int64 // for loading kept data
}

func makePlan(r io.ReaderAt, size int64, t *Tags, opt *WriteOptions) (*plan, error) {
	if opt.Padding > maxPadding {
		return nil, fmt.Errorf("%w: padding over 16 MiB", ErrInvalid)
	}
	var lim Options
	if opt.Limits != nil {
		lim = *opt.Limits
	}
	lim.SkipPictures = true
	s := newState(r, size, &lim)
	s.lay = &layout{v1: -1}
	if err := s.run(); err != nil {
		return nil, err
	}
	cur := s.result()
	tgt, err := target(t, cur)
	if err != nil {
		return nil, err
	}
	w := &writer{r: r, size: size, opt: opt, lay: s.lay, t: t, tgt: tgt, budget: s.opt.MaxBytes,
		origin: map[Field]bool{}, keepPics: opt.KeepPictures || t.picturesSkipped && len(t.Pictures) == 0}
	for _, f := range cur.Fields {
		w.origin[f] = true
	}
	lay := s.lay
	pl := &plan{size: size}
	add := func(e edit, err error) error {
		if err != nil {
			return err
		}
		if e.off < 0 || e.n < 0 || e.off+e.n > size ||
			(len(pl.edits) > 0 && e.off < pl.edits[len(pl.edits)-1].off+pl.edits[len(pl.edits)-1].n) {
			return fmt.Errorf("%w: overlapping tags", ErrFormat)
		}
		pl.edits = append(pl.edits, e)
		return nil
	}
	id3Read := lay.id3 != nil && lay.id3.read
	switch {
	case s.format == FormatMP3 && lay.id3 != nil && !lay.id3.read:
		// An ID3v2 tag Read could not use (an unknown version, a
		// compressed ID3v2.2 tag) is not replaced.
		return nil, fmt.Errorf("%w: ID3v2.%d tag", ErrWriteUnsupported, lay.id3.ver)
	case id3Read && !lay.id3.clean:
		return nil, fmt.Errorf("%w: ID3v2 tag with frames that cannot be parsed", ErrFormat)
	case lay.ape != nil && !lay.ape.clean:
		return nil, fmt.Errorf("%w: APEv2 tag with items that cannot be parsed", ErrFormat)
	case (s.format == FormatFLAC || s.format == FormatOgg) && lay.vorbisBad:
		return nil, fmt.Errorf("%w: Vorbis comments that cannot be parsed", ErrFormat)
	}
	switch s.format {
	case FormatMP3:
		if err := add(w.id3(true)); err != nil {
			return nil, err
		}
	case FormatFLAC:
		if id3Read {
			if err := add(w.id3(false)); err != nil {
				return nil, err
			}
		}
		if err := add(w.flac()); err != nil {
			return nil, err
		}
	case FormatOgg:
		edits, renum, err := w.ogg()
		if err != nil {
			return nil, err
		}
		for _, e := range edits {
			if err := add(e, nil); err != nil {
				return nil, err
			}
		}
		pl.renum = renum
	case FormatMP4:
		edits, err := w.mp4()
		if err != nil {
			return nil, err
		}
		for _, e := range edits {
			if err := add(e, nil); err != nil {
				return nil, err
			}
		}
	case "":
		if !id3Read && lay.ape == nil {
			return nil, ErrWriteUnsupported
		}
		if id3Read {
			if err := add(w.id3(true)); err != nil {
				return nil, err
			}
		}
	default:
		return nil, ErrWriteUnsupported
	}
	if s.format == FormatMP3 || s.format == "" {
		if lay.ape != nil {
			if err := add(w.ape(!id3Read && s.format == "")); err != nil {
				return nil, err
			}
		}
		if lay.v1 >= 0 {
			if err := add(edit{off: lay.v1, n: 128, data: w.id3v1()}, nil); err != nil {
				return nil, err
			}
		}
	}
	return pl, nil
}

// load reads n bytes at off for data that is kept, counting them
// against the limit.
func (w *writer) load(off, n int64) ([]byte, error) {
	if off < 0 || n < 0 || off > w.size || n > w.size-off {
		return nil, fmt.Errorf("%w: data past the end of the file", ErrFormat)
	}
	if n > w.budget {
		return nil, fmt.Errorf("%w: kept tag data over the limit", ErrTooLarge)
	}
	w.budget -= n
	b := make([]byte, n)
	m, err := w.r.ReadAt(b, off)
	if m == len(b) {
		return b, nil
	}
	if err == nil || err == io.EOF {
		err = fmt.Errorf("%w: file shorter than its size", ErrFormat)
	}
	return nil, err
}

func (w *writer) padding() int64 {
	switch {
	case w.opt.Padding < 0:
		return 0
	case w.opt.Padding == 0:
		return DefaultPadding
	}
	return int64(w.opt.Padding)
}

// fits reports whether need bytes go in place of old ones; a FLAC
// region's spare space must fit a PADDING block.
func (w *writer) fits(need, old int64, flac bool) bool {
	spare := old - need
	if spare < 0 || spare > max(maxSlack, w.padding()) {
		return false
	}
	if flac && spare > 0 && (spare < 4 || spare-4 > maxPadding) {
		return false
	}
	return true
}

// target checks t and returns the summary to write; cur is the file's
// summary as it is (nil for none).
func target(t, cur *Tags) (*Tags, error) {
	if t == nil {
		return nil, fmt.Errorf("%w: nil Tags", ErrInvalid)
	}
	tg := *t
	if tg.Year < 0 || tg.Year > 9999 {
		return nil, fmt.Errorf("%w: year %d", ErrInvalid, tg.Year)
	}
	if cur == nil {
		cur = &Tags{}
	}
	// Date and Year say the same thing; the one the caller changed
	// wins. An empty Date with a Year always means that year, so a
	// fresh Tags{Year: y} keeps the date; removing it takes clearing
	// both.
	date := strings.TrimSpace(tg.Date)
	dateChanged := date != cur.Date
	yearChanged := tg.Year != cur.Year
	if date == "" && tg.Year > 0 || yearChanged && !dateChanged {
		tg.Date = ""
		if tg.Year > 0 {
			tg.Date = fmt.Sprintf("%04d", tg.Year)
		}
	}
	for _, v := range []*string{&tg.Title, &tg.Artist, &tg.Album, &tg.AlbumArtist, &tg.Composer, &tg.Genre, &tg.Comment, &tg.Date} {
		if err := checkText(*v); err != nil {
			return nil, err
		}
		*v = strings.TrimSpace(*v) // as Read does
	}
	tg.Year = parseYear(tg.Date)
	for _, n := range []int{tg.Track, tg.TrackTotal, tg.Disc, tg.DiscTotal} {
		if n < 0 || n > 1<<30 {
			return nil, fmt.Errorf("%w: track or disc number %d", ErrInvalid, n)
		}
	}
	rg := &tg.ReplayGain
	for _, g := range []float64{rg.TrackGain, rg.AlbumGain, rg.TrackPeak, rg.AlbumPeak} {
		if math.IsNaN(g) || math.Abs(g) > 1e6 {
			return nil, fmt.Errorf("%w: ReplayGain value %v", ErrInvalid, g)
		}
	}
	if !rg.HasTrack {
		rg.TrackGain = 0
	}
	if !rg.HasAlbum {
		rg.AlbumGain = 0
	}
	rg.TrackPeak, rg.AlbumPeak = max(rg.TrackPeak, 0), max(rg.AlbumPeak, 0)
	return &tg, nil
}

// checkText checks a value a tag can store.
func checkText(v string) error {
	if !utf8.ValidString(v) || strings.IndexByte(v, 0) >= 0 {
		return fmt.Errorf("%w: text %q is not valid UTF-8 without NUL", ErrInvalid, v)
	}
	return nil
}

// Summary groups: the summary fields compared and rewritten together,
// and the canonical keys behind them.
const (
	gTitle = iota
	gArtist
	gAlbum
	gAlbumArtist
	gComposer
	gGenre
	gComment
	gDate
	gTrack
	gDisc
	gTrackGain
	gTrackPeak
	gAlbumGain
	gAlbumPeak
	nGroups
)

var groupKeys = [nGroups][]string{
	{kTitle}, {kArtist}, {kAlbum}, {kAlbumArtist}, {kComposer}, {kGenre}, {kComment},
	{kDate, kTDAT, kTIME}, {kTrack, kTrackTotal}, {kDisc, kDiscTotal},
	{kRGTrackGain, kR128Track}, {kRGTrackPeak}, {kRGAlbumGain, kR128Album}, {kRGAlbumPeak},
}

// same reports whether group g of the summary a equals that of b.
func same(g int, a, b *Tags) bool {
	ra, rb := &a.ReplayGain, &b.ReplayGain
	switch g {
	case gTitle:
		return a.Title == b.Title
	case gArtist:
		return a.Artist == b.Artist
	case gAlbum:
		return a.Album == b.Album
	case gAlbumArtist:
		return a.AlbumArtist == b.AlbumArtist
	case gComposer:
		return a.Composer == b.Composer
	case gGenre:
		return a.Genre == b.Genre
	case gComment:
		return a.Comment == b.Comment
	case gDate:
		return a.Date == b.Date
	case gTrack:
		return a.Track == b.Track && a.TrackTotal == b.TrackTotal
	case gDisc:
		return a.Disc == b.Disc && a.DiscTotal == b.DiscTotal
	case gTrackGain:
		return ra.HasTrack == rb.HasTrack && ra.TrackGain == rb.TrackGain
	case gTrackPeak:
		return ra.TrackPeak == rb.TrackPeak
	case gAlbumGain:
		return ra.HasAlbum == rb.HasAlbum && ra.AlbumGain == rb.AlbumGain
	case gAlbumPeak:
		return ra.AlbumPeak == rb.AlbumPeak
	}
	return false
}

// family describes how one tag format names its values.
type family struct {
	// has reports whether a Field.Source belongs to the tag.
	has func(src string) bool
	// canon maps a raw value to its canonical key and value, as Read
	// does; "" for values the summary does not use.
	canon func(key, val string) (string, string)
	// stale reports raw keys that must not be kept (an ID3v2.3 date
	// frame in an ID3v2.4 tag). They are left out of the comparison
	// with the target, so when they held the summary value it differs
	// and the group is rewritten in this tag's own keys.
	stale func(key string) bool
	// emit gives the raw values that store group g of tgt.
	emit func(g int, tgt *Tags) []Field
	// keyOK reports whether a key added by the caller can be stored;
	// nil when the encoder checks keys itself.
	keyOK func(key string) bool
	// name is the tag format, for errors.
	name string
	// check, when not nil, checks that group g of the target can be
	// stored, before it is emitted.
	check func(g int, tgt *Tags) error
	// ignore, when not nil, reports groups the format does not store:
	// the caller's value is ignored and the file's raw values kept.
	ignore func(g int) bool
}

// fields returns the raw values to write to a tag of family fam: the
// matching Fields of w.t with each summary group that differs from the
// target replaced.
func (w *writer) fields(fam *family, main bool) ([]Field, error) {
	var kept []Field
	for _, f := range w.t.Fields {
		if f.Value == "" || !(fam.has(f.Source) || main && f.Source == "") {
			continue
		}
		// A value as the file holds it is written back as it is, even
		// where Write would not make it (an odd key, a NUL).
		if !w.origin[f] {
			if err := checkText(f.Value); err != nil {
				return nil, err
			}
			if fam.keyOK != nil && !fam.keyOK(f.Key) {
				return nil, fmt.Errorf("%w: %q is not a%s key", ErrInvalid, f.Key, fam.name)
			}
		}
		kept = append(kept, f)
	}
	p := &part{}
	for _, f := range kept {
		if fam.stale != nil && fam.stale(f.Key) {
			continue
		}
		if k, v := fam.canon(f.Key, f.Value); k != "" {
			p.add(k, v)
		}
	}
	mergeTDAT(p)
	sim := (&state{parts: []*part{p}}).result()
	drop := map[string]bool{}
	var add []Field
	for g := range nGroups {
		if same(g, sim, w.tgt) || fam.ignore != nil && fam.ignore(g) {
			continue
		}
		if fam.check != nil {
			if err := fam.check(g, w.tgt); err != nil {
				return nil, err
			}
		}
		for _, k := range groupKeys[g] {
			drop[k] = true
		}
		add = append(add, fam.emit(g, w.tgt)...)
	}
	out := kept[:0]
	for _, f := range kept {
		k, _ := fam.canon(f.Key, f.Value)
		if drop[k] || fam.stale != nil && fam.stale(f.Key) {
			continue
		}
		out = append(out, f)
	}
	return append(out, add...), nil
}

// stored returns fields with each value the file holds, but Read showed
// changed (invalid UTF-8 as U+FFFD, trailing NULs cut), as stored
// (#575). Values the file holds the same twice are matched in file
// order.
func (w *writer) stored(fields []Field) []Field {
	if len(w.lay.raw) == 0 {
		return fields
	}
	out := make([]Field, len(fields))
	used := map[Field]int{}
	for i, f := range fields {
		if q := w.lay.raw[f]; w.origin[f] && used[f] < len(q) {
			used[f]++
			f.Value = q[used[f]-1]
		}
		out[i] = f
	}
	return out
}

// summaryText returns the value of a plain text group.
func summaryText(g int, t *Tags) string {
	switch g {
	case gTitle:
		return t.Title
	case gArtist:
		return t.Artist
	case gAlbum:
		return t.Album
	case gAlbumArtist:
		return t.AlbumArtist
	case gComposer:
		return t.Composer
	case gGenre:
		return t.Genre
	case gComment:
		return t.Comment
	case gDate:
		return t.Date
	}
	return ""
}

// numText formats "n/total", "n" or "" (n may be 0 when only the total
// is set).
func numText(n, total int) string {
	switch {
	case total > 0:
		return strconv.Itoa(n) + "/" + strconv.Itoa(total)
	case n > 0:
		return strconv.Itoa(n)
	}
	return ""
}

// rgText returns the REPLAYGAIN_ name and value of a ReplayGain group,
// or "" when it is not set.
func rgText(g int, t *Tags) (string, string) {
	rg := &t.ReplayGain
	gainText := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + " dB" }
	peakText := func(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }
	switch g {
	case gTrackGain:
		if rg.HasTrack {
			return "REPLAYGAIN_TRACK_GAIN", gainText(rg.TrackGain)
		}
	case gAlbumGain:
		if rg.HasAlbum {
			return "REPLAYGAIN_ALBUM_GAIN", gainText(rg.AlbumGain)
		}
	case gTrackPeak:
		if rg.TrackPeak > 0 {
			return "REPLAYGAIN_TRACK_PEAK", peakText(rg.TrackPeak)
		}
	case gAlbumPeak:
		if rg.AlbumPeak > 0 {
			return "REPLAYGAIN_ALBUM_PEAK", peakText(rg.AlbumPeak)
		}
	}
	return "", ""
}

// simpleEmit builds an emit function from a table of key names for the
// text groups, a function for track and disc numbers, and a function
// that names ReplayGain values.
func simpleEmit(names [gDate + 1]string, nums func(g int, n, total int) []Field, rg func(name string) string) func(int, *Tags) []Field {
	return func(g int, t *Tags) []Field {
		switch g {
		case gTrack:
			return nums(g, t.Track, t.TrackTotal)
		case gDisc:
			return nums(g, t.Disc, t.DiscTotal)
		case gTrackGain, gTrackPeak, gAlbumGain, gAlbumPeak:
			if k, v := rgText(g, t); k != "" {
				return []Field{{Key: rg(k), Value: v}}
			}
			return nil
		}
		if v := summaryText(g, t); v != "" {
			return []Field{{Key: names[g], Value: v}}
		}
		return nil
	}
}

// pictures returns the pictures to write, MIME types filled in.
func (w *writer) pictures() []Picture {
	if w.keepPics {
		return nil
	}
	out := make([]Picture, 0, len(w.t.Pictures))
	for _, p := range w.t.Pictures {
		if p.MIME == "" || !strings.Contains(p.MIME, "/") {
			p.MIME = sniffImage(p.Data, p.MIME)
			if !strings.Contains(p.MIME, "/") {
				p.MIME = "application/octet-stream"
			}
		}
		out = append(out, p)
	}
	return out
}

// checkPicture checks the text of a picture.
func checkPicture(p *Picture) error {
	if err := checkText(p.Description); err != nil {
		return err
	}
	for i := 0; i < len(p.MIME); i++ {
		if c := p.MIME[i]; c < 0x20 || c > 0x7E {
			return fmt.Errorf("%w: picture MIME type %q", ErrInvalid, p.MIME)
		}
	}
	return nil
}
