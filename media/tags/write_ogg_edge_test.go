package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media/ogg"
)

// tagsOggRewrite reads the pages of b and writes them again with f
// applied to each.
func tagsOggRewrite(t testing.TB, b []byte, f func(i int, pg *ogg.Page)) []byte {
	t.Helper()
	pr := ogg.NewPageReader(bytes.NewReader(b))
	var buf bytes.Buffer
	pw := ogg.NewPageWriter(&buf)
	for i := 0; ; i++ {
		pg, err := pr.ReadPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		f(i, pg)
		if err := pw.WritePage(pg); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

// tagsOggHeaderPages checks the header pages of a written stream: the
// granule position is 0 on a page where a packet ends and -1 on others,
// and only the last page may carry EOS, when eos is set.
func tagsOggHeaderPages(t testing.TB, pages []tagsWriteOggPage, eos bool) {
	t.Helper()
	for i, p := range pages {
		if i > 0 && p.granule > 0 {
			break
		}
		ends := slices.ContainsFunc(p.segs, func(s byte) bool { return s < 255 })
		if want := map[bool]int64{true: 0, false: -1}[ends]; p.granule != want {
			t.Fatalf("page %d: granule %d, want %d", i, p.granule, want)
		}
		if p.flags&ogg.FlagEOS != 0 != (eos && i == len(pages)-1) {
			t.Fatalf("page %d of %d: flags %#x", i, len(pages), p.flags)
		}
	}
}

// TestTagsWriteOggTitleLengths writes titles of every length up to
// 1100 bytes: the comment packet crosses multiples of 255 bytes, which
// need a lacing value of 0.
func TestTagsWriteOggTitleLengths(t *testing.T) {
	file := tagsFile(t, "t.opus")
	orig := tagsMust(tagsRead(t, file, nil))
	for n := 1; n <= 1100; n++ {
		tg := *orig
		tg.Title = strings.Repeat("t", n)
		out, err := tagsWrite(t, file, &tg, nil)
		if err != nil {
			t.Fatalf("%d: %v", n, err)
		}
		tagsOggHeaderPages(t, tagsWriteOggPages(t, out), false)
		tagsWriteOggAudio(t, file, out)
		if b := tagsMust(tagsRead(t, out, nil)); b.Title != tg.Title {
			t.Fatalf("%d: title of %d bytes", n, len(b.Title))
		}
	}
}

// TestTagsWriteOggEOS keeps EOS on the last page of a stream of header
// packets only, when they take more pages.
func TestTagsWriteOggEOS(t *testing.T) {
	file := tagsWriteOggFile(t, [][]byte{tagsWriteOpusHead}, 0)
	b, err := oggPaginate([][]byte{append([]byte("OpusTags"), tagsVorbisComments("TITLE=x")...)}, 77, 1, ogg.FlagEOS)
	if err != nil {
		t.Fatal(err)
	}
	file = append(file, b...)
	out, err := tagsWrite(t, file, &Tags{Comment: strings.Repeat("c", 200000)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pages := tagsWriteOggPages(t, out)
	if len(pages) < 4 {
		t.Fatalf("%d pages", len(pages))
	}
	tagsOggHeaderPages(t, pages, true)
	if b := tagsMust(tagsRead(t, out, nil)); len(b.Comment) != 200000 {
		t.Error("comment not written")
	}
}

// TestTagsWriteOggChained renumbers the tagged stream up to its EOS
// page only: a chained stream after it with the same serial is copied
// as it is.
func TestTagsWriteOggChained(t *testing.T) {
	a := tagsWriteOpus(t, 0, "TITLE=a")
	b := tagsWriteOpus(t, 0, "TITLE=b")
	file := slices.Concat(a, b)
	tg := tagsMust(tagsRead(t, file, nil))
	tg.Comment = strings.Repeat("c", 100000)
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(out, b) {
		t.Error("chained stream changed")
	}
	tagsWriteOggAudio(t, a, out[:len(out)-len(b)])
}

// TestTagsWriteOggSeqGap refuses header pages whose sequence numbers
// skip.
func TestTagsWriteOggSeqGap(t *testing.T) {
	big := append([]byte("OpusTags"), tagsVorbisComments("TITLE=x", "X="+strings.Repeat("a", 70000))...)
	file := tagsWriteOggFile(t, [][]byte{tagsWriteOpusHead, big}, 2)
	gap := tagsOggRewrite(t, file, func(i int, pg *ogg.Page) {
		if i >= 2 {
			pg.Sequence += 5
		}
	})
	if _, err := tagsRead(t, gap, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tagsWrite(t, gap, &Tags{Title: "y"}, nil); !errors.Is(err, ErrWriteUnsupported) {
		t.Errorf("gap: %v", err)
	}
}

// TestTagsWriteOggFLACBlocks refuses Ogg FLAC header packets that are
// not metadata blocks: block type 127 (an audio frame, 0xFF..., taken
// for one when the header count is 0) and a last block without its
// flag.
func TestTagsWriteOggFLACBlocks(t *testing.T) {
	s := newState(bytes.NewReader(tagsFile(t, "t.oga")), int64(len(tagsFile(t, "t.oga"))), nil)
	s.lay = &layout{v1: -1}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	id := slices.Clone(s.lay.ogg.packets[0])
	vc := tagsVorbisComments("TITLE=x")
	file := func(count uint16, last byte) []byte {
		id := slices.Clone(id)
		binary.BigEndian.PutUint16(id[7:], count)
		f := tagsWriteOggFile(t, [][]byte{id, flacBlockBytes(4|last, vc)}, 0)
		var buf bytes.Buffer
		pw := ogg.NewPageWriter(&buf)
		for i := range 3 {
			pg := &ogg.Page{Serial: 77, Sequence: uint32(2 + i), Granule: int64(4096 * (i + 1)),
				Segments: []byte{6}, Data: []byte{0xFF, 0xF8, 0x69, 0x08, byte(i), 0x01}}
			if i == 2 {
				pg.Flags = ogg.FlagEOS
			}
			if err := pw.WritePage(pg); err != nil {
				t.Fatal(err)
			}
		}
		return append(f, buf.Bytes()...)
	}
	for _, c := range []struct {
		count uint16
		last  byte
		ok    bool
	}{{0, 0, false}, {1, 0, false}, {0, 0x80, true}, {1, 0x80, true}} {
		f := file(c.count, c.last)
		if _, err := tagsRead(t, f, nil); err != nil {
			t.Fatal(err)
		}
		out, err := tagsWrite(t, f, &Tags{Title: "y"}, nil)
		if !c.ok {
			if !errors.Is(err, ErrFormat) {
				t.Errorf("count %d, last %#x: %v", c.count, c.last, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("count %d: %v", c.count, err)
		}
		if b := tagsMust(tagsRead(t, out, nil)); b.Title != "y" {
			t.Errorf("title %q", b.Title)
		}
		tagsWriteOggAudio(t, f, out)
	}
}

// TestTagsWriteOggOpusTrailer keeps binary data after the OpusTags
// comments when its first byte has the low bit set, and drops it
// otherwise.
func TestTagsWriteOggOpusTrailer(t *testing.T) {
	for _, c := range []struct {
		trailer string
		keep    bool
	}{{"\x01keep me", true}, {"\x00drop me", false}} {
		tags := slices.Concat([]byte("OpusTags"), tagsVorbisComments("TITLE=x"), []byte(c.trailer))
		file := tagsWriteOggFile(t, [][]byte{tagsWriteOpusHead, tags}, 5)
		for _, title := range []string{"y", strings.Repeat("y", 5000)} {
			out, err := tagsWrite(t, file, &Tags{Title: title}, nil)
			if err != nil {
				t.Fatal(err)
			}
			s := newState(bytes.NewReader(out), int64(len(out)), nil)
			s.lay = &layout{v1: -1}
			if err := s.run(); err != nil {
				t.Fatal(err)
			}
			pk := s.lay.ogg.packets[1]
			if bytes.HasSuffix(pk, []byte(c.trailer)) != c.keep || bytes.Contains(pk, []byte(c.trailer[1:])) != c.keep {
				t.Errorf("%q: packet ends % x", c.trailer, pk[max(0, len(pk)-16):])
			}
			if b := tagsMust(tagsRead(t, out, nil)); b.Title != title {
				t.Errorf("title %q", b.Title)
			}
			tagsWriteOggAudio(t, file, out)
		}
	}
}
