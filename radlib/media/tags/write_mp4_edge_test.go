package tags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// tagsMP4Splice replaces the payload of the box at path (for meta, the
// part after its version and flags) with f of it, fixes the sizes of
// the boxes on the path, and moves the chunk offsets by the change when
// moov comes before mdat.
func tagsMP4Splice(t testing.TB, file []byte, path []string, f func([]byte) []byte) []byte {
	t.Helper()
	var splice func(b []byte, path []string) []byte
	splice = func(b []byte, path []string) []byte {
		for p := 0; p+8 <= len(b); {
			n := int(binary.BigEndian.Uint32(b[p:]))
			if n < 8 || p+n > len(b) {
				t.Fatalf("%s: box at %d, size %d", path[0], p, n)
			}
			if string(b[p+4:p+8]) == path[0] {
				skip := 8
				if path[0] == "meta" {
					skip = 12
				}
				var body []byte
				if len(path) == 1 {
					body = f(slices.Clone(b[p+skip : p+n]))
				} else {
					body = splice(b[p+skip:p+n], path[1:])
				}
				bx := slices.Concat(b[p:p+skip], body)
				binary.BigEndian.PutUint32(bx, uint32(len(bx)))
				return slices.Concat(b[:p], bx, b[p+n:])
			}
			p += n
		}
		t.Fatalf("no %s box", path[0])
		return nil
	}
	out := splice(file, path)
	top := tagsWriteMP4Top(t, file)
	if top["moov"][0] < top["mdat"][0] {
		d := int64(len(out) - len(file))
		mv := out[top["moov"][0]:]
		tagsMP4Offsets(mv[:binary.BigEndian.Uint32(mv)], func(v int64) int64 { return v + d })
	}
	return out
}

// tagsMP4Offsets sets every chunk offset (stco and co64 entries) of the
// moov box mv to f of it and returns the old offsets.
func tagsMP4Offsets(mv []byte, f func(int64) int64) []int64 {
	var out []int64
	for _, typ := range []string{"stco", "co64"} {
		width := 4
		if typ == "co64" {
			width = 8
		}
		for i := 0; ; {
			j := bytes.Index(mv[i:], []byte(typ))
			if j < 0 {
				break
			}
			at := i + j + 4
			n := int(binary.BigEndian.Uint32(mv[at+4:]))
			for k := range n {
				p := mv[at+8+width*k:]
				if width == 4 {
					v := int64(binary.BigEndian.Uint32(p))
					out = append(out, v)
					binary.BigEndian.PutUint32(p, uint32(f(v)))
				} else {
					v := int64(binary.BigEndian.Uint64(p))
					out = append(out, v)
					binary.BigEndian.PutUint64(p, uint64(f(v)))
				}
			}
			i = at
		}
	}
	return out
}

func tagsMP4Same(v int64) int64 { return v }

var tagsMP4Ilst = []string{"moov", "udta", "meta", "ilst"}

// tagsMP4AddItems appends items to the ilst of t.m4a.
func tagsMP4AddItems(t testing.TB, items ...[]byte) []byte {
	return tagsMP4Splice(t, tagsFile(t, "t.m4a"), tagsMP4Ilst, func(b []byte) []byte {
		return slices.Concat(append([][]byte{b}, items...)...)
	})
}

// tagsSparse is a file made of byte slices and runs of zeros, so that
// tests can use files of gigabytes.
type tagsSparse []tagsSpan

type tagsSpan struct {
	b     []byte
	zeros int64
}

func (s tagsSparse) size() int64 {
	var n int64
	for _, sp := range s {
		n += int64(len(sp.b)) + sp.zeros
	}
	return n
}

func (s tagsSparse) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	pos := int64(0)
	for _, sp := range s {
		l := int64(len(sp.b)) + sp.zeros
		for n < len(p) && off+int64(n) >= pos && off+int64(n) < pos+l {
			at := off + int64(n) - pos
			if sp.b != nil {
				n += copy(p[n:], sp.b[at:])
			} else {
				k := min(int64(len(p)-n), l-at)
				clear(p[n : n+int(k)])
				n += int(k)
			}
		}
		pos += l
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// tagsPatched is r with an edit applied in place.
type tagsPatched struct {
	r io.ReaderAt
	e edit
}

func (p tagsPatched) ReadAt(b []byte, off int64) (int, error) {
	n, err := p.r.ReadAt(b, off)
	lo, hi := max(off, p.e.off), min(off+int64(n), p.e.off+int64(len(p.e.data)))
	if lo < hi {
		copy(b[lo-off:hi-off], p.e.data[lo-p.e.off:])
	}
	return n, err
}

// TestTagsWriteMP4LargeFree lets free boxes of gigabytes after moov
// take up the growth: only the new moov and the free box's header are
// written, and memory use does not grow with the free box.
func TestTagsWriteMP4LargeFree(t *testing.T) {
	fast := tagsFile(t, "fast.m4a")
	// With a comment of 2 MiB, to remove: more than the slack kept.
	long := tagsMP4Splice(t, fast, tagsMP4Ilst, func(b []byte) []byte {
		return append(b, mp4Box("\xa9cmt", mp4Data(1, bytes.Repeat([]byte{'c'}, 2<<20)))...)
	})
	for _, c := range []struct {
		size  int64
		big   bool // a 64-bit size
		wide  bool // the new size needs 64 bits
		fewer bool // shrink moov
	}{
		{size: 256 << 20},
		{size: 3584 << 20},
		{size: 5 << 30, big: true, wide: true},
		{size: 1<<32 - 1, fewer: true, wide: true},
	} {
		file := fast
		if c.fewer {
			file = long
		}
		top := tagsWriteMP4Top(t, file)
		hdr := binary.BigEndian.AppendUint32(nil, uint32(c.size))
		if c.big {
			hdr = binary.BigEndian.AppendUint64([]byte("\x00\x00\x00\x01"), uint64(c.size))
		}
		hdr = append(hdr[:4], append([]byte("free"), hdr[4:]...)...)
		shift := c.size - int64(top["free"][1]-top["free"][0])
		moov := slices.Clone(file[top["moov"][0]:top["moov"][1]])
		tagsMP4Offsets(moov, func(v int64) int64 { return v + shift })
		sp := tagsSparse{{b: file[:top["moov"][0]]}, {b: moov}, {b: hdr}, {zeros: c.size - int64(len(hdr))}, {b: file[top["mdat"][0]:]}}
		size := sp.size()
		tg, err := Read(sp, size, nil)
		if err != nil {
			t.Fatal(err)
		}
		if c.fewer {
			tg.Comment = ""
		} else {
			tg.Comment = strings.Repeat("c", 10000)
		}
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		pl, err := makePlan(sp, size, tg, &WriteOptions{Padding: -1})
		runtime.ReadMemStats(&m1)
		if err != nil {
			t.Fatalf("%d: %v", c.size, err)
		}
		if a := m1.TotalAlloc - m0.TotalAlloc; a > 16<<20 {
			t.Errorf("%d: %d bytes allocated", c.size, a)
		}
		if len(pl.edits) != 1 || !pl.inPlace() {
			t.Fatalf("%d: %d edits, in place %v", c.size, len(pl.edits), pl.inPlace())
		}
		e := pl.edits[0]
		// When moov shrinks, the old moov's tail is zeroed (#574).
		if e.off != int64(top["moov"][0]) || len(e.data) > 64<<10 && !c.fewer || c.fewer && len(e.data) > len(moov)+64 {
			t.Fatalf("%d: edit of %d bytes at %d", c.size, len(e.data), e.off)
		}
		if c.fewer && bytes.Contains(e.data, bytes.Repeat([]byte{'c'}, 1000)) {
			t.Fatalf("%d: removed comment kept", c.size)
		}
		// The file with the edit: the same boxes, the media data where
		// it was and the chunk offsets unchanged.
		r := tagsPatched{sp, e}
		back, err := Read(r, size, nil)
		if err != nil {
			t.Fatalf("%d: %v", c.size, err)
		}
		if back.Comment != tg.Comment || back.Title != tg.Title {
			t.Errorf("%d: title %q", c.size, back.Title)
		}
		s := newState(r, size, nil)
		bs, err := s.boxes(0, size, 16)
		if err != nil {
			t.Fatal(err)
		}
		var types []string
		for _, b := range bs {
			types = append(types, b.typ)
		}
		if strings.Join(types, " ") != "ftyp moov free mdat" || bs[3].hdr != int64(top["moov"][0]+len(moov))+c.size {
			t.Fatalf("%d: boxes %v, mdat at %d", c.size, types, bs[3].hdr)
		}
		if bs[2].start-bs[2].hdr == 16 != c.wide {
			t.Errorf("%d: free box header of %d bytes", c.size, bs[2].start-bs[2].hdr)
		}
		mv := e.data[:bs[1].end-bs[1].hdr]
		if !slices.Equal(tagsMP4Offsets(mv, tagsMP4Same), tagsMP4Offsets(moov, tagsMP4Same)) {
			t.Errorf("%d: chunk offsets changed", c.size)
		}
	}
}

// TestTagsWriteMP4KeptRaw keeps items Read made no Field of byte for
// byte, unless a Field of the same key replaces them.
func TestTagsWriteMP4KeptRaw(t *testing.T) {
	odd := mp4Box("xyzw", mp4Data(99, []byte{1, 2, 3}))
	free := mp4Box("----", mp4Box("mean", make([]byte, 4), []byte("com.x")),
		mp4Box("name", make([]byte, 4), []byte("RAW")), mp4Data(99, []byte{4, 5}))
	file := tagsMP4AddItems(t, odd, free)
	tg := tagsMust(tagsRead(t, file, nil))
	if _, ok := tg.Get("xyzw"); ok {
		t.Fatal("xyzw read")
	}
	tg.Title = strings.Repeat("T", 3000)
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, odd) || !bytes.Contains(out, free) {
		t.Error("raw items not kept")
	}
	tg.Fields = append(tg.Fields, Field{Key: "xyzw", Value: "new"}, Field{Key: "----:com.x:RAW", Value: "v"})
	out, err = tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, odd) || bytes.Contains(out, free) || bytes.Count(out, []byte("xyzw")) != 1 {
		t.Error("raw items not replaced")
	}
	back := tagsMust(tagsRead(t, out, nil))
	if a, _ := back.Get("xyzw"); a != "new" {
		t.Errorf("xyzw = %q", a)
	}
	if a, _ := back.Get("----:com.x:RAW"); a != "v" {
		t.Errorf("RAW = %q", a)
	}
}

// TestTagsWriteMP4Co64 moves 64-bit chunk offsets with the media data.
func TestTagsWriteMP4Co64(t *testing.T) {
	file := tagsMP4Splice(t, tagsFile(t, "fast.m4a"), []string{"moov", "trak", "mdia", "minf", "stbl"}, func(b []byte) []byte {
		i := bytes.Index(b, []byte("stco")) - 4
		n := int(binary.BigEndian.Uint32(b[i:]))
		cnt := int(binary.BigEndian.Uint32(b[i+12:]))
		co := slices.Concat([]byte("\x00\x00\x00\x00co64\x00\x00\x00\x00"), b[i+12:i+16])
		for k := range cnt {
			co = binary.BigEndian.AppendUint64(co, uint64(binary.BigEndian.Uint32(b[i+16+4*k:])))
		}
		binary.BigEndian.PutUint32(co, uint32(len(co)))
		return slices.Concat(b[:i], co, b[i+n:])
	})
	offsets := func(b []byte) []int64 {
		top := tagsWriteMP4Top(t, b)
		mv := b[top["moov"][0]:top["moov"][1]]
		if bytes.Contains(mv, []byte("stco")) {
			t.Fatal("stco left")
		}
		var out []int64
		for _, v := range tagsMP4Offsets(mv, tagsMP4Same) {
			out = append(out, v-int64(top["mdat"][0]))
		}
		return out
	}
	before := offsets(file)
	if len(before) == 0 {
		t.Fatal("no co64")
	}
	tg := tagsMust(tagsRead(t, file, nil))
	tg.Comment = strings.Repeat("c", 100000)
	out, err := tagsWrite(t, file, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(offsets(out), before) || len(out) < len(file)+100000 {
		t.Errorf("chunk offsets %v, want %v", offsets(out), before)
	}
	top, top2 := tagsWriteMP4Top(t, file), tagsWriteMP4Top(t, out)
	if !bytes.Equal(file[top["mdat"][0]:top["mdat"][1]], out[top2["mdat"][0]:top2["mdat"][1]]) {
		t.Error("media data changed")
	}
	if b := tagsMust(tagsRead(t, out, nil)); b.Comment != tg.Comment {
		t.Error("comment not written")
	}
}

// TestTagsWriteMP4Refused refuses files it cannot write safely.
func TestTagsWriteMP4Refused(t *testing.T) {
	fast, tm4a := tagsFile(t, "fast.m4a"), tagsFile(t, "t.m4a")
	// A 32-bit chunk offset that would pass 4 GiB.
	far := slices.Clone(fast)
	top := tagsWriteMP4Top(t, far)
	first := true
	tagsMP4Offsets(far[top["moov"][0]:top["moov"][1]], func(v int64) int64 {
		if first {
			first = false
			return 1<<32 - 10
		}
		return v
	})
	// moov holding mvex: fragmented.
	mvex := tagsMP4Splice(t, tm4a, []string{"moov"}, func(b []byte) []byte {
		return append(b, mp4Box("mvex", mp4Box("trex", make([]byte, 24)))...)
	})
	// A freeform item with no name: read only in part.
	noName := tagsMP4AddItems(t, mp4Box("----", mp4Box("mean", make([]byte, 4), []byte("com.x")), mp4Data(1, []byte("v"))))
	// No udta, and the last box of moov sized to its end.
	toEnd := tagsMP4Splice(t, tm4a, []string{"moov"}, func(b []byte) []byte {
		i := bytes.Index(b, []byte("udta")) - 4
		b = b[:i]
		j := bytes.Index(b, []byte("trak")) - 4
		binary.BigEndian.PutUint32(b[j:], 0)
		return b
	})
	big := &Tags{Title: "x", Comment: strings.Repeat("c", 100000)}
	for _, c := range []struct {
		name string
		file []byte
		want error
	}{
		{"stco", far, ErrWriteUnsupported},
		{"mvex", mvex, ErrWriteUnsupported},
		{"no name", noName, ErrFormat},
		{"to end", toEnd, ErrWriteUnsupported},
	} {
		if _, err := tagsRead(t, c.file, nil); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if _, err := tagsWrite(t, c.file, big, nil); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

// TestTagsWriteMP4Moov64 grows a moov box with a 64-bit size.
func TestTagsWriteMP4Moov64(t *testing.T) {
	file := tagsFile(t, "t.m4a")
	top := tagsWriteMP4Top(t, file)
	m := top["moov"][0]
	moov := file[m:top["moov"][1]]
	wide := slices.Concat(file[:m], []byte("\x00\x00\x00\x01moov"),
		binary.BigEndian.AppendUint64(nil, uint64(len(moov)+8)), moov[8:])
	tg := tagsMust(tagsRead(t, wide, nil))
	tg.Comment = strings.Repeat("c", 100000)
	out, err := tagsWrite(t, wide, tg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out[:m+8], wide[:m+8]) || binary.BigEndian.Uint64(out[m+8:]) != uint64(len(out)-m) {
		t.Fatalf("moov header % x", out[m:m+16])
	}
	if b := tagsMust(tagsRead(t, out, nil)); b.Comment != tg.Comment || b.Title != tg.Title {
		t.Error("tags not written")
	}
}

// TestTagsWriteMP4QuickTimeUdta adds meta before the 32-bit zero that
// ends a QuickTime udta box.
func TestTagsWriteMP4QuickTimeUdta(t *testing.T) {
	other := mp4Box("\xa9xyz", []byte("\x00\x04\x00\x00abcd"))
	file := tagsMP4Splice(t, tagsFile(t, "t.m4a"), []string{"moov", "udta"}, func([]byte) []byte {
		return append(slices.Clone(other), 0, 0, 0, 0)
	})
	out, err := tagsWrite(t, file, &Tags{Title: "x"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := tagsMust(tagsRead(t, out, nil)); b.Title != "x" {
		t.Errorf("title %q", b.Title)
	}
	top := tagsWriteMP4Top(t, out)
	mv := out[top["moov"][0]:top["moov"][1]]
	i := bytes.Index(mv, []byte("udta")) - 4
	udta := mv[i : i+int(binary.BigEndian.Uint32(mv[i:]))]
	if !bytes.HasPrefix(udta[8:], other) || !bytes.HasSuffix(udta, []byte{0, 0, 0, 0}) || string(udta[len(other)+12:len(other)+16]) != "meta" {
		t.Errorf("udta % x", udta[:min(len(udta), 64)])
	}
}

// TestTagsWriteMP4Ints stores integer items in the signed range Read
// decodes, as data type 21.
func TestTagsWriteMP4Ints(t *testing.T) {
	file := tagsFile(t, "t.m4a")
	for _, c := range []struct {
		key, val string
		ok       bool
	}{
		{"cpil", "127", true}, {"cpil", "-128", true}, {"cpil", "128", false}, {"cpil", "200", false},
		{"tmpo", "32767", true}, {"tmpo", "32768", false}, {"tvsn", "2147483648", false},
		{"©mvi", "3", true}, {"©mvc", "-32769", false}, {"plID", "-9223372036854775808", true},
	} {
		out, err := tagsWrite(t, file, &Tags{Fields: []Field{{Key: c.key, Value: c.val}}}, nil)
		if !c.ok {
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("%s=%s: %v", c.key, c.val, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s=%s: %v", c.key, c.val, err)
		}
		if v, _ := tagsMust(tagsRead(t, out, nil)).Get(c.key); v != c.val {
			t.Errorf("%s = %q, want %s", c.key, v, c.val)
		}
		typ, _ := mp4Type(c.key)
		i := bytes.Index(out, []byte(typ))
		if i < 0 || binary.BigEndian.Uint32(out[i+12:]) != 21 || int(binary.BigEndian.Uint32(out[i+4:]))-16 != mp4IntItems[typ] {
			t.Errorf("%s: not an integer item", c.key)
		}
	}
}

// TestTagsWriteMP4FreeExact grows moov by exactly the size of the free
// box after it: the free box goes, moov takes its place and nothing
// after it moves.
func TestTagsWriteMP4FreeExact(t *testing.T) {
	fast := tagsFile(t, "fast.m4a")
	top := tagsWriteMP4Top(t, fast)
	// build is fast with a free box of n bytes after moov.
	build := func(n int64) ([]byte, []byte) {
		shift := n - int64(top["free"][1]-top["free"][0])
		moov := slices.Clone(fast[top["moov"][0]:top["moov"][1]])
		tagsMP4Offsets(moov, func(v int64) int64 { return v + shift })
		file := slices.Concat(fast[:top["moov"][0]], moov, mp4Free(n), fast[top["mdat"][0]:])
		return file, moov
	}
	plan := func(file []byte) (*plan, *Tags) {
		tg, err := Read(bytes.NewReader(file), int64(len(file)), nil)
		if err != nil {
			t.Fatal(err)
		}
		tg.Comment = strings.Repeat("c", 10000)
		pl, err := makePlan(bytes.NewReader(file), int64(len(file)), tg, &WriteOptions{Padding: -1})
		if err != nil {
			t.Fatal(err)
		}
		if len(pl.edits) != 1 {
			t.Fatalf("%d edits", len(pl.edits))
		}
		return pl, tg
	}
	// The growth, with room to spare: the new moov and a free header.
	file, moov := build(1 << 20)
	pl, _ := plan(file)
	grow := int64(len(pl.edits[0].data)) - 8 - int64(len(moov))
	if grow < 8 {
		t.Fatalf("moov grows by %d", grow)
	}
	file, moov = build(grow)
	pl, tg := plan(file)
	e := pl.edits[0]
	if !pl.inPlace() || e.off != int64(top["moov"][0]) || e.n != int64(len(moov))+grow {
		t.Fatalf("in place %v, edit of %d bytes for %d at %d", pl.inPlace(), len(e.data), e.n, e.off)
	}
	out := slices.Clone(file)
	copy(out[e.off:], e.data)
	back, err := Read(bytes.NewReader(out), int64(len(out)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if back.Comment != tg.Comment || back.Title != tg.Title {
		t.Errorf("title %q, comment of %d bytes", back.Title, len(back.Comment))
	}
	bs, err := newState(bytes.NewReader(out), int64(len(out)), nil).boxes(0, int64(len(out)), 16)
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, b := range bs {
		types = append(types, b.typ)
	}
	if strings.Join(types, " ") != "ftyp moov mdat" || bs[2].hdr != e.off+e.n {
		t.Fatalf("boxes %v, mdat at %d", types, bs[2].hdr)
	}
	if !slices.Equal(tagsMP4Offsets(out[bs[1].hdr:bs[1].end], tagsMP4Same), tagsMP4Offsets(moov, tagsMP4Same)) {
		t.Errorf("chunk offsets changed")
	}
	tagsWriteMP4Audio(t, file, out)
}

// TestTagsWriteMP4ControlKey writes back an item whose type has a
// control byte as Read found it, but refuses such a key from a caller.
func TestTagsWriteMP4ControlKey(t *testing.T) {
	file := tagsMP4AddItems(t, mp4Box("\x0fwrt", mp4Data(1, []byte("odd"))))
	for _, pad := range []int{0, -1} { // in place, and a new moov
		tg := tagsMust(tagsRead(t, file, nil))
		if v, _ := tg.Get("\x0fwrt"); v != "odd" {
			t.Fatalf("read %q", v)
		}
		tg.Title = strings.Repeat("t", 300)
		out, err := tagsWrite(t, file, tg, &WriteOptions{Padding: pad})
		if err != nil {
			t.Fatal(err)
		}
		back := tagsMust(tagsRead(t, out, nil))
		if v, _ := back.Get("\x0fwrt"); v != "odd" || back.Title != tg.Title {
			t.Errorf("padding %d: item %q, title %q", pad, v, back.Title)
		}
	}
	_, err := tagsWrite(t, tagsFile(t, "t.m4a"), &Tags{Fields: []Field{{Key: "\x0fwrt", Value: "x"}}}, nil)
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("caller's control key: %v", err)
	}
}

// TestTagsWriteMP4KeptToEnd keeps a last item sized to the end of ilst
// with its real size, so that the items written after it stay apart.
func TestTagsWriteMP4KeptToEnd(t *testing.T) {
	item := mp4Box("\x00rkn", mp4Data(0, []byte{0, 0, 0, 3, 0, 12, 0, 0}))
	binary.BigEndian.PutUint32(item, 0)
	file := tagsMP4AddItems(t, item)
	for _, pad := range []int{0, -1} {
		tg := tagsMust(tagsRead(t, file, nil))
		tg.Title = strings.Repeat("t", 300)
		out, err := tagsWrite(t, file, tg, &WriteOptions{Padding: pad})
		if err != nil {
			t.Fatal(err)
		}
		back := tagsMust(tagsRead(t, out, nil))
		if back.Title != tg.Title || !bytes.Contains(out, append(binary.BigEndian.AppendUint32(nil, uint32(len(item))), "\x00rkn"...)) {
			t.Errorf("padding %d: title %q, item kept %v", pad, back.Title, bytes.Contains(out, []byte("\x00rkn")))
		}
	}
}
