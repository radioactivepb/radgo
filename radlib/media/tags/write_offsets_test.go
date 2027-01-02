package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// tagsBE writes numbers of the given widths, big-endian: pairs of width
// and value.
func tagsBE(pairs ...int) []byte {
	var out []byte
	for i := 0; i < len(pairs); i += 2 {
		b := make([]byte, pairs[i])
		mp4PutUint(b, uint64(pairs[i+1]))
		out = append(out, b...)
	}
	return out
}

// tagsMP4Where is a file made from fast.m4a (moov before mdat) that
// says in every way it can where bytes of it are: saio boxes of both
// versions and a top-level meta box with an iloc of each version.
// marks are the file offsets they hold, in the order tagsMP4Held finds
// them.
//
// With udtaFirst, udta comes before the track, so that offsets into moov
// behind the tags move with them, and a free box follows moov.
func tagsMP4Where(t testing.TB, udtaFirst bool) (file []byte, marks []int) {
	t.Helper()
	const (
		meta0 = 4 + 2 + 2 // version 0: ID, data reference, base
		ref   = 0x11223344
	)
	// The offsets are placeholders, found again by their values below.
	n := 0
	next := func() int { n++; return ref + n }
	saio0 := mp4Box("saio", tagsBE(4, 0, 4, 2, 4, next(), 4, next()))
	saio1 := mp4Box("saio", tagsBE(1, 1, 3, 1), []byte("cenc"), tagsBE(4, 0, 4, 1, 8, next()))
	// Version 0, no extent offsets: the base holds the place.
	iloc0 := mp4Box("iloc", tagsBE(4, 0, 1, 0x04, 1, 0x40, 2, 1,
		2, 1, 2, 0, 4, next(), 2, 1, 4, 5))
	// Version 1: offsets from a base of 0, an item in idat (left alone).
	iloc1 := mp4Box("iloc", tagsBE(4, 1<<24, 1, 0x44, 1, 0x00, 2, 2,
		2, 2, 2, 0, 2, 0, 2, 2, 4, next(), 4, 5, 4, next(), 4, 5,
		2, 3, 2, 1, 2, 0, 2, 1, 4, 3, 4, 5))
	// Version 2: 8-byte base and offsets, an extent index.
	iloc2 := mp4Box("iloc", tagsBE(4, 2<<24, 1, 0x88, 1, 0x84, 4, 1,
		4, 70000, 2, 0, 2, 0, 8, next(), 2, 1, 4, 1, 8, 2, 8, 5))
	meta := func(iloc []byte) []byte {
		return mp4Box("meta", make([]byte, 4), mp4Box("hdlr", make([]byte, 8), []byte("pict"), make([]byte, 13)), iloc)
	}
	file = tagsFile(t, "fast.m4a")
	file = tagsMP4Splice(t, file, []string{"moov", "trak", "mdia", "minf", "stbl"}, func(b []byte) []byte {
		return slices.Concat(b, saio0, saio1, mp4Box("senc", []byte("senc data in moov")))
	})
	if udtaFirst {
		file = tagsMP4Splice(t, file, []string{"moov"}, func(b []byte) []byte {
			var udta, rest []byte
			for p := 0; p < len(b); {
				n := int(binary.BigEndian.Uint32(b[p:]))
				if string(b[p+4:p+8]) == "udta" {
					udta = b[p : p+n]
				} else {
					rest = append(rest, b[p:p+n]...)
				}
				p += n
			}
			if udta == nil {
				t.Fatal("no udta")
			}
			return append(slices.Clone(udta), rest...)
		})
	}
	// The meta boxes go before and after moov; a large free box after
	// moov takes up a change of moov's size.
	top := tagsWriteMP4Top(t, file)
	moovEnd := top["moov"][1]
	var before, after []byte
	before = meta(iloc0)
	after = slices.Concat(meta(iloc1), meta(iloc2))
	if udtaFirst {
		after = slices.Concat(mp4Box("free", make([]byte, 100_000)), after)
	}
	grown := len(before) + len(after)
	file = slices.Concat(file[:top["moov"][0]], before, file[top["moov"][0]:moovEnd], after, file[moovEnd:])
	top = tagsWriteMP4Top(t, file)
	tagsMP4Offsets(file[top["moov"][0]:top["moov"][1]], func(v int64) int64 { return v + int64(grown) })

	// Where the placeholders point: into mdat, and one saio entry into
	// the senc box of moov.
	mdat := top["mdat"][0] + 8
	senc := bytes.Index(file, []byte("senc data in moov"))
	marks = []int{mdat + 10, senc + 2, mdat + 20, mdat + 30, mdat + 40, mdat + 50, mdat + 60}
	for i, m := range marks {
		width, val := 4, m
		old := tagsBE(4, ref+i+1)
		if i == 2 || i == 6 { // 8 bytes: saio version 1, iloc version 2
			width, old = 8, tagsBE(8, ref+i+1)
		}
		if i == 6 {
			val = m - 2 // base; the extent adds 2
		}
		at := bytes.Index(file, old)
		if at < 0 {
			t.Fatalf("placeholder %d not found", i)
		}
		copy(file[at:], tagsBE(width, val))
	}
	return file, marks
}

// tagsMP4Held returns the file offsets the saio and iloc boxes of
// tagsMP4Where's file hold.
func tagsMP4Held(t testing.TB, b []byte) []int {
	t.Helper()
	find := func(typ string, nth int) []byte {
		at := 0
		for i := 0; ; i++ {
			j := bytes.Index(b[at:], []byte(typ))
			if j < 0 {
				t.Fatalf("no %s box %d", typ, nth)
			}
			at += j + 4
			if i == nth {
				return b[at:]
			}
		}
	}
	u := func(p []byte, off, n int) int { return int(mp4Uint(p[off : off+n])) }
	s0, s1 := find("saio", 0), find("saio", 1)
	i0, i1, i2 := find("iloc", 0), find("iloc", 1), find("iloc", 2)
	// iloc1: 4 header, 2 sizes, 2 count; item 1: ID, method, reference,
	// extent count, two extents of offset and length.
	return []int{
		u(s0, 8, 4), u(s0, 12, 4),
		u(s1, 16, 8),
		u(i0, 4+2+2+4, 4),
		u(i1, 8+8, 4), u(i1, 8+8+8, 4),
		u(i2, 4+2+4+4+2+2, 8) + u(i2, 4+2+4+4+2+2+8+2+4, 8),
	}
}

// tagsMP4Marked checks that the offsets in out point at the bytes those
// in file did.
func tagsMP4Marked(t testing.TB, file, out []byte, marks []int) {
	t.Helper()
	got := tagsMP4Held(t, out)
	for i, m := range marks {
		want := file[m : m+2]
		if g := got[i]; g < 0 || g+2 > len(out) || !bytes.Equal(out[g:g+2], want) {
			t.Errorf("offset %d: %d (was %d) does not point at the same bytes", i, got[i], m)
		}
	}
}

// TestTagsWriteMP4Offsets: every absolute offset follows its data, when
// the media data moves and when only a part of moov does.
func TestTagsWriteMP4Offsets(t *testing.T) {
	for _, udtaFirst := range []bool{false, true} {
		file, marks := tagsMP4Where(t, udtaFirst)
		if got := tagsMP4Held(t, file); !slices.Equal(got, marks) {
			t.Fatalf("test file holds %v, want %v", got, marks)
		}
		for _, comment := range []string{strings.Repeat("long ", 2000), ""} {
			tg, err := tagsRead(t, file, nil)
			if err != nil {
				t.Fatal(err)
			}
			tg.Comment, tg.Title = comment, "T"
			if comment == "" {
				tg.Title = ""
			}
			out, err := tagsWrite(t, file, tg, &WriteOptions{Padding: -1})
			if err != nil {
				t.Fatalf("udta first %v: %v", udtaFirst, err)
			}
			if comment != "" && bytes.Index(out, []byte("senc data")) == bytes.Index(file, []byte("senc data")) &&
				bytes.Index(out, []byte("mdat")) == bytes.Index(file, []byte("mdat")) {
				t.Fatalf("udta first %v: nothing moved", udtaFirst)
			}
			tagsMP4Marked(t, file, out, marks)
			if udtaFirst && bytes.Index(out, []byte("mdat")) != bytes.Index(file, []byte("mdat")) {
				t.Error("the free box did not take up the change")
			}
		}
	}
}

// TestTagsMP4Iloc: extents that move by different amounts, and a file
// whose offsets cannot be corrected is not written.
func TestTagsMP4Iloc(t *testing.T) {
	mm := mp4Moves{tagsEnd: 500, moovEnd: 1000, delta: 7, shift: 100}
	// Version 0, 4-byte offsets and base: one item with an extent
	// before the tags and one behind moov.
	box := func(base, a, b int) []byte {
		return tagsBE(4, 0, 1, 0x44, 1, 0x40, 2, 1, 2, 1, 2, 0, 4, base, 2, 2, 4, a, 4, 5, 4, b, 4, 5)
	}
	b := box(100, 0, 2000)
	changed, err := mp4Iloc(b, nil, mm)
	if want := box(100, 0, 2100); err != nil || !changed || !bytes.Equal(b, want) {
		t.Errorf("mixed moves: %x %v %v, want %x", b, changed, err, want)
	}
	// Both behind moov: the base takes the move.
	b = box(2000, 0, 50)
	changed, err = mp4Iloc(b, nil, mm)
	if want := box(2100, 0, 50); err != nil || !changed || !bytes.Equal(b, want) {
		t.Errorf("same moves: %x %v %v, want %x", b, changed, err, want)
	}
	// An offset that no longer fits 4 bytes, and no base to take it.
	b = tagsBE(4, 0, 1, 0x44, 1, 0x00, 2, 1, 2, 1, 2, 0, 2, 1)
	b = append(b, 0xFF, 0xFF, 0xFF, 0xCE, 0, 0, 0, 5) // 50 bytes short of 4 GiB
	if _, err := mp4Iloc(b, nil, mm); !errors.Is(err, ErrWriteUnsupported) {
		t.Errorf("past 4 GiB: %v", err)
	}
	// Data in another file stays.
	b = tagsBE(4, 0, 1, 0x44, 1, 0x00, 2, 1, 2, 1, 2, 1, 2, 1, 4, 2000, 4, 5)
	if changed, err := mp4Iloc(b, []bool{false}, mm); err != nil || changed {
		t.Errorf("external data: %v %v", changed, err)
	}
	if changed, err := mp4Iloc(b, []bool{true}, mm); err != nil || !changed {
		t.Errorf("self-contained data: %v %v", changed, err)
	}
	for _, bad := range [][]byte{
		nil,
		tagsBE(4, 3<<24, 1, 0x44, 1, 0x00, 2, 0),
		tagsBE(4, 0, 1, 0x33, 1, 0x00, 2, 0),
		tagsBE(4, 0, 1, 0x44, 1, 0x00, 2, 9),
	} {
		if _, err := mp4Iloc(bad, nil, mm); err == nil {
			t.Errorf("%x: no error", bad)
		}
	}
}

// tagsSkelPage is one Ogg page of packets.
func tagsSkelPage(t testing.TB, serial, seq uint32, flags byte, granule int64, packets ...[]byte) []byte {
	t.Helper()
	pg := &ogg.Page{Serial: serial, Sequence: seq, Flags: flags, Granule: granule}
	for _, p := range packets {
		for n := len(p); ; n -= 255 {
			pg.Segments = append(pg.Segments, byte(min(n, 255)))
			if n < 255 {
				break
			}
		}
		pg.Data = append(pg.Data, p...)
	}
	var buf bytes.Buffer
	if err := ogg.NewPageWriter(&buf).WritePage(pg); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const tagsSkelAudio = 40

// tagsSkeleton is an Ogg Opus file with a Skeleton 4.0 stream whose
// index has a key point for every tenth audio page. spare is the number
// of unused bytes at the end of the index packet.
func tagsSkeleton(t testing.TB, comment string, spare int) []byte {
	t.Helper()
	le := binary.LittleEndian
	vorbis := tagsVorbisComments("COMMENT=" + comment)
	var audio [][]byte
	for i := range tagsSkelAudio {
		flags := byte(0)
		if i == tagsSkelAudio-1 {
			flags = ogg.FlagEOS
		}
		audio = append(audio, tagsSkelPage(t, 77, uint32(2+i), flags, int64(960*(i+1)), []byte{0xF8, byte(i), 0xFE}))
	}
	// The headers, with the Skeleton's numbers filled in once the
	// sizes are known.
	build := func(length, content int, points []int) []byte {
		head := make([]byte, 80)
		copy(head, "fishead\x00")
		le.PutUint16(head[8:], 4)
		le.PutUint64(head[64:], uint64(length))
		le.PutUint64(head[72:], uint64(content))
		bone := make([]byte, 52)
		copy(bone, "fisbone\x00")
		le.PutUint32(bone[8:], 44)
		le.PutUint32(bone[12:], 77)
		le.PutUint32(bone[16:], 2)
		index := make([]byte, 42)
		copy(index, "index\x00")
		le.PutUint32(index[6:], 77)
		le.PutUint64(index[10:], uint64(len(points)))
		le.PutUint64(index[18:], 48000)
		last := 0
		for _, p := range points {
			index = skeletonAppendNumber(index, int64(p-last))
			index = skeletonAppendNumber(index, 9600)
			last = p
		}
		index = append(index, make([]byte, spare)...)
		return slices.Concat(
			tagsSkelPage(t, 5, 0, ogg.FlagBOS, 0, head),
			tagsSkelPage(t, 77, 0, ogg.FlagBOS, 0, tagsWriteOpusHead),
			tagsSkelPage(t, 5, 1, 0, 0, bone),
			tagsSkelPage(t, 77, 1, 0, 0, append([]byte("OpusTags"), vorbis...)),
			tagsSkelPage(t, 5, 2, 0, 0, index),
			tagsSkelPage(t, 5, 3, ogg.FlagEOS, 0, nil),
		)
	}
	points := []int{0, 0, 0, 0}
	var length, content int
	// The numbers' sizes change the offsets they give, until they do
	// not.
	for range 4 {
		hdr := build(length, content, points)
		content, length = len(hdr), len(hdr)
		for i, a := range audio {
			if i%10 == 0 {
				points[i/10] = length
			}
			length += len(a)
		}
	}
	return slices.Concat(append([][]byte{build(length, content, points)}, audio...)...)
}

// tagsSkelCheck checks the Skeleton of a file of tagsSkeleton: its
// numbers are true of the file. It returns the number of key points.
func tagsSkelCheck(t testing.TB, b []byte) int {
	t.Helper()
	le := binary.LittleEndian
	pr := ogg.NewPageReader(bytes.NewReader(b))
	pr.Strict = true
	var content, length, points, seq int
	var index []byte
	var audio []int64
	for {
		pg, err := pr.ReadPage()
		if err != nil {
			break
		}
		switch {
		case pg.Serial == 77:
			if int(pg.Sequence) != seq {
				t.Fatalf("sequence %d, want %d", pg.Sequence, seq)
			}
			seq++
			if pg.Granule > 0 {
				audio = append(audio, pg.Pos)
			}
		case bytes.HasPrefix(pg.Data, []byte("fishead")):
			length, content = int(le.Uint64(pg.Data[64:])), int(le.Uint64(pg.Data[72:]))
		case bytes.HasPrefix(pg.Data, []byte("index")):
			index = slices.Clone(pg.Data)
		}
	}
	if len(audio) != tagsSkelAudio {
		t.Fatalf("%d audio pages", len(audio))
	}
	if length != len(b) || content != int(audio[0]) {
		t.Errorf("segment length %d, content at %d; want %d and %d", length, content, len(b), audio[0])
	}
	points = int(le.Uint64(index[10:]))
	p, off := 42, 0
	for i := range points {
		d, n := skeletonNumber(index[p:])
		tm, m := skeletonNumber(index[p+n:])
		off, p = off+int(d), p+n+m
		if off != int(audio[i*10]) || tm != 9600 {
			t.Errorf("key point %d: offset %d time %d, want offset %d", i, off, tm, audio[i*10])
		}
	}
	return points
}

// TestTagsWriteOggSkeleton: the Skeleton stays true when the comment
// header grows and shrinks.
func TestTagsWriteOggSkeleton(t *testing.T) {
	for _, tt := range []struct {
		name          string
		old, new      int // comment lengths
		spare, points int
	}{
		{"grows", 1, 60_000, 8, 4},
		{"shrinks", 60_000, 1, 0, 4},
		// The first offset goes from one byte under 16384 to one
		// over, where its number takes another byte.
		{"needs a byte", 1, 17_000, 8, 4},
		{"no room", 1, 17_000, 0, 3},
	} {
		file := tagsSkeleton(t, strings.Repeat("o", tt.old), tt.spare)
		if n := tagsSkelCheck(t, file); n != 4 {
			t.Fatalf("%s: test file has %d key points", tt.name, n)
		}
		tg, err := tagsRead(t, file, nil)
		if err != nil {
			t.Fatal(err)
		}
		tg.Comment = strings.Repeat("n", tt.new)
		out, err := tagsWrite(t, file, tg, &WriteOptions{Padding: -1})
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if n := tagsSkelCheck(t, out); n != tt.points {
			t.Errorf("%s: %d key points, want %d", tt.name, n, tt.points)
		}
		back, err := tagsRead(t, out, nil)
		if err != nil || back.Comment != tg.Comment {
			t.Errorf("%s: read back: %v", tt.name, err)
		}
	}
}

// TestSkeletonFisbone: the header count of the rewritten stream
// changes, another stream's does not.
func TestSkeletonFisbone(t *testing.T) {
	for _, serial := range []uint32{77, 78} {
		bone := make([]byte, 52)
		copy(bone, "fisbone\x00")
		binary.LittleEndian.PutUint32(bone[12:], serial)
		binary.LittleEndian.PutUint32(bone[16:], 3)
		pg := &skeletonPage{}
		skeletonPacket([]skeletonPart{{pg, bone[:14]}, {pg, bone[14:]}}, 0, skeletonChange{serial: 77, old: 3, count: 5})
		want := uint32(3)
		if serial == 77 {
			want = 5
		}
		if got := binary.LittleEndian.Uint32(bone[16:]); got != want || pg.dirty != (serial == 77) {
			t.Errorf("serial %d: count %d, dirty %v", serial, got, pg.dirty)
		}
	}
}
