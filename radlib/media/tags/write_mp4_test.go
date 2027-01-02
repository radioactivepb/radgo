package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// tagsWriteMP4Top lists the top-level boxes of an MP4 file: type and
// [header, end) offsets.
func tagsWriteMP4Top(t testing.TB, b []byte) map[string][2]int {
	t.Helper()
	out := map[string][2]int{}
	for p := 0; p+8 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[p:]))
		if n < 8 || p+n > len(b) {
			t.Fatalf("box at %d: size %d", p, n)
		}
		typ := string(b[p+4 : p+8])
		if _, ok := out[typ]; !ok {
			out[typ] = [2]int{p, p + n}
		}
		p += n
	}
	return out
}

// tagsWriteMP4Chunks returns the chunk offsets of the file's tracks
// (from every stco box found in moov by its name) and the media data.
func tagsWriteMP4Chunks(t testing.TB, b []byte) ([]int, []byte) {
	t.Helper()
	top := tagsWriteMP4Top(t, b)
	moov, mdat := top["moov"], top["mdat"]
	mv := b[moov[0]:moov[1]]
	var offs []int
	for i := 0; ; {
		j := bytes.Index(mv[i:], []byte("stco"))
		if j < 0 {
			break
		}
		at := i + j + 4 // version and flags
		n := int(binary.BigEndian.Uint32(mv[at+4:]))
		for k := range n {
			offs = append(offs, int(binary.BigEndian.Uint32(mv[at+8+4*k:])))
		}
		i = at
	}
	if len(offs) == 0 {
		t.Fatal("no chunk offsets")
	}
	return offs, b[mdat[0]:mdat[1]]
}

// tagsWriteMP4Audio checks that out has the media data of b and that
// every chunk offset still points at the same bytes in it.
func tagsWriteMP4Audio(t testing.TB, b, out []byte) {
	t.Helper()
	o1, m1 := tagsWriteMP4Chunks(t, b)
	o2, m2 := tagsWriteMP4Chunks(t, out)
	if !bytes.Equal(m1, m2) || len(o1) != len(o2) {
		t.Fatal("media data changed")
	}
	for i := range o1 {
		if o1[i]-tagsWriteMP4Top(t, b)["mdat"][0] != o2[i]-tagsWriteMP4Top(t, out)["mdat"][0] {
			t.Fatalf("chunk %d: offset %d, was %d", i, o2[i], o1[i])
		}
	}
}

// TestTagsWriteMP4RoundTrip changes every summary field of M4A files
// with moov after and before the media data.
func TestTagsWriteMP4RoundTrip(t *testing.T) {
	cover := tagsFile(t, "cover.png")
	for _, name := range []string{"t.m4a", "fast.m4a"} {
		t.Run(name, func(t *testing.T) {
			file := tagsFile(t, name)
			tg := tagsMust(tagsRead(t, file, nil))
			tg.Title = "Ünïcode ☃ title"
			tg.Artist = ""
			tg.Album = "New Album"
			tg.AlbumArtist = "AA"
			tg.Composer = "C"
			tg.Genre = "Jazz"
			tg.Comment = "New comment"
			tg.Date, tg.Year = "2021-12-31", 2021
			tg.Track, tg.TrackTotal = 5, 0
			tg.Disc, tg.DiscTotal = 0, 3
			tg.ReplayGain = ReplayGain{TrackGain: 1.25, HasTrack: true, TrackPeak: 0.5, AlbumGain: -3, HasAlbum: true, AlbumPeak: 0.75}
			tg.Pictures = []Picture{
				{Type: PictureFrontCover, MIME: "image/png", Data: cover},
				{Type: PictureFrontCover, MIME: "image/jpeg", Data: []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2}},
			}
			tg.Fields = append(tg.Fields, Field{Key: "----:com.example:CUSTOM", Value: "custom value"},
				Field{Key: "tmpo", Value: "120"}, Field{Key: "cpil", Value: "1"})
			out, err := tagsWrite(t, file, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			back := tagsMust(tagsRead(t, out, nil))
			tagsWriteCheck(t, back, tg)
			if !tagsWritePicsEqual(back.Pictures, tg.Pictures) {
				t.Errorf("pictures %+v", back.Pictures)
			}
			for k, v := range map[string]string{"----:com.example:CUSTOM": "custom value", "tmpo": "120", "cpil": "1"} {
				if got, _ := back.Get(k); got != v {
					t.Errorf("%s = %q", k, got)
				}
			}
			if back.Duration != tagsMust(tagsRead(t, file, nil)).Duration || back.Duration == 0 {
				t.Errorf("duration %v", back.Duration)
			}
			tagsWriteMP4Audio(t, file, out)
			again, err := tagsWrite(t, out, back, nil)
			if err != nil || !bytes.Equal(again, out) {
				t.Errorf("second write differs: %v", err)
			}
			// A small change fits in the padding.
			back.Title = "x"
			small, err := tagsWrite(t, out, back, nil)
			if err != nil || len(small) != len(out) {
				t.Errorf("not in place: %d -> %d bytes, %v", len(out), len(small), err)
			}
			tagsWriteMP4Audio(t, file, small)
		})
	}
}

// TestTagsWriteMP4New adds udta, meta and ilst to a file with none.
func TestTagsWriteMP4New(t *testing.T) {
	file := tagsFile(t, "fast.m4a")
	top := tagsWriteMP4Top(t, file)
	moov := file[top["moov"][0]:top["moov"][1]]
	i := bytes.Index(moov, []byte("udta"))
	if i < 4 {
		t.Fatal("no udta")
	}
	n := int(binary.BigEndian.Uint32(moov[i-4:]))
	// Cut udta out of moov and the chunk offsets down by its size.
	mv := slices.Concat(moov[:i-4], moov[i-4+n:])
	binary.BigEndian.PutUint32(mv, uint32(len(mv)))
	at := bytes.Index(mv, []byte("stco")) + 4
	for k := range int(binary.BigEndian.Uint32(mv[at+4:])) {
		p := at + 8 + 4*k
		binary.BigEndian.PutUint32(mv[p:], binary.BigEndian.Uint32(mv[p:])-uint32(n))
	}
	bare := slices.Concat(file[:top["moov"][0]], mv, file[top["moov"][1]:])
	tg := tagsMust(tagsRead(t, bare, nil))
	if tg.Title != "" {
		t.Fatalf("title %q", tg.Title)
	}
	tagsWriteMP4Audio(t, file, bare)
	out, err := tagsWrite(t, bare, &Tags{Title: "New", Track: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := tagsMust(tagsRead(t, out, nil)); b.Title != "New" || b.Track != 1 {
		t.Errorf("%+v", b)
	}
	tagsWriteMP4Audio(t, file, out)
	// The padding went into the new meta box: the next change fits.
	again, err := tagsWrite(t, out, &Tags{Title: "Newer", Track: 1}, nil)
	if err != nil || len(again) != len(out) {
		t.Errorf("not in place: %d -> %d bytes, %v", len(out), len(again), err)
	}
}

// TestTagsWriteMP4Free lets a free box after moov take up the growth:
// the media data does not move.
func TestTagsWriteMP4Free(t *testing.T) {
	file := tagsFile(t, "fast.m4a")
	top := tagsWriteMP4Top(t, file)
	const grow = 20000
	moov := slices.Clone(file[top["moov"][0]:top["moov"][1]])
	at := bytes.Index(moov, []byte("stco")) + 4
	for k := range int(binary.BigEndian.Uint32(moov[at+4:])) {
		p := at + 8 + 4*k
		binary.BigEndian.PutUint32(moov[p:], binary.BigEndian.Uint32(moov[p:])+grow)
	}
	free := make([]byte, 8+grow)
	binary.BigEndian.PutUint32(free, uint32(len(free)))
	copy(free[4:], "free")
	padded := slices.Concat(file[:top["moov"][1]-len(moov)], moov, free, file[top["free"][1]:])
	tagsWriteMP4Audio(t, file, padded)
	tg := tagsMust(tagsRead(t, padded, nil))
	tg.Comment = string(bytes.Repeat([]byte{'c'}, 10000))
	out, err := tagsWrite(t, padded, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(padded) || tagsWriteMP4Top(t, out)["mdat"] != tagsWriteMP4Top(t, padded)["mdat"] {
		t.Errorf("media data moved: %d -> %d bytes", len(padded), len(out))
	}
	tagsWriteMP4Audio(t, file, out)
	if b := tagsMust(tagsRead(t, out, nil)); b.Comment != tg.Comment || b.Title != "Fast" {
		t.Errorf("%q", b.Title)
	}
}

// TestTagsWriteMP4Keeps keeps items Read does not turn into Fields and,
// with KeepPictures, the covr item.
func TestTagsWriteMP4Keeps(t *testing.T) {
	file := tagsFile(t, "t.m4a")
	tg := tagsMust(tagsRead(t, file, &Options{SkipPictures: true}))
	tg.Title = "kept"
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, b := tagsMust(tagsRead(t, file, nil)), tagsMust(tagsRead(t, out, nil))
	if b.Title != "kept" || len(a.Pictures) == 0 || !tagsWritePicsEqual(a.Pictures, b.Pictures) {
		t.Errorf("title %q, %d pictures", b.Title, len(b.Pictures))
	}
	tagsWriteMP4Audio(t, file, out)
}

// TestTagsWriteMP4Unsupported refuses fragmented files.
func TestTagsWriteMP4Unsupported(t *testing.T) {
	file := tagsFile(t, "fast.m4a")
	moof := []byte{0, 0, 0, 16, 'm', 'o', 'o', 'f', 0, 0, 0, 8, 'm', 'f', 'h', 'd'}
	frag := append(slices.Clone(file), moof...)
	if _, err := tagsRead(t, frag, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tagsWrite(t, frag, &Tags{Title: "x"}, nil); !errors.Is(err, ErrWriteUnsupported) {
		t.Errorf("fragmented: %v", err)
	}
	for _, c := range []Field{{Key: "toolong", Value: "x"}, {Key: "----:mean", Value: "x"}, {Key: "trkn", Value: "x"}, {Key: "tmpo", Value: "1e9"}} {
		if _, err := tagsWrite(t, file, &Tags{Fields: []Field{c}}, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v", c, err)
		}
	}
}

// TestTagsWriteMP4File writes in place, then atomically, on disk.
func TestTagsWriteMP4File(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "a.m4a")
	orig := tagsFile(t, "fast.m4a")
	if err := os.WriteFile(name, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	tg := tagsMust(ReadFile(name, nil))
	tg.Album = "Album"
	if err := WriteFile(name, tg, nil); err != nil { // grows: atomic, with padding
		t.Fatal(err)
	}
	st0, _ := os.Stat(name)
	tg.Album = "Another album"
	if err := WriteFile(name, tg, nil); err != nil {
		t.Fatal(err)
	}
	st1, _ := os.Stat(name)
	if !os.SameFile(st0, st1) || st0.Size() != st1.Size() {
		t.Error("not in place")
	}
	b, _ := os.ReadFile(name)
	tagsWriteMP4Audio(t, orig, b)
	if got := tagsMust(ReadFile(name, nil)); got.Album != "Another album" || got.Title != "Fast" {
		t.Errorf("%+v", got)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("%d files in the folder", len(ents))
	}
}

// FuzzWriteMP4 writes tags to arbitrary MP4 files: Write must not
// panic, what it writes must read back with the new tags, and the
// media data must not change.
func FuzzWriteMP4(f *testing.F) {
	for _, name := range []string{"t.m4a", "fast.m4a"} {
		b, _ := os.ReadFile(filepath.Join("testdata", name))
		f.Add(b, 0, false)
		f.Add(b, 5000, true)
	}
	// saio and iloc boxes, whose offsets move too.
	where, _ := tagsMP4Where(f, false)
	f.Add(where, 5000, false)
	where, _ = tagsMP4Where(f, true)
	f.Add(where, 100, false)
	f.Fuzz(func(t *testing.T, b []byte, grow int, keep bool) {
		lim := &Options{MaxBytes: 1 << 20, MaxFields: 64, MaxPictures: 4}
		tg, err := tagsRead(t, b, lim)
		if err != nil || tg.Format != FormatMP4 {
			return
		}
		tg.Title = "Changed" + string(bytes.Repeat([]byte{'x'}, grow&0x3FFF))
		out, err := tagsWrite(t, b, tg, &WriteOptions{Limits: lim, KeepPictures: keep, Padding: grow % 5000})
		if err != nil {
			return
		}
		back, err := tagsRead(t, out, nil)
		if err != nil {
			t.Fatalf("written file unreadable: %v", err)
		}
		if back.Title != tg.Title || back.Duration != tg.Duration {
			t.Fatalf("title %q duration %v, want %v", back.Title, back.Duration, tg.Duration)
		}
		// The media data: top-level mdat boxes, not "mdat" bytes
		// anywhere (they may be inside moov).
		top, err := newState(bytes.NewReader(b), int64(len(b)), nil).boxes(0, int64(len(b)), 1<<16)
		if err != nil {
			t.Fatalf("input written but its top-level boxes don't parse: %v", err)
		}
		for _, m := range top {
			if m.typ == "mdat" && !bytes.Contains(out, b[m.hdr:m.end]) {
				t.Fatal("media data changed")
			}
		}
	})
}
