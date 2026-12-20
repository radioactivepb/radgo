//go:build linux

package a11y

import (
	"context"
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// Invalid UTF-8 in a name or a text must not reach the bus: dbus-daemon
// disconnects a sender of invalid UTF-8, which takes the app off the
// accessibility bus for good (bug hunt 2, B1).
func TestInvalidUTF8StaysOnBus(t *testing.T) {
	privateBus(t)
	t.Setenv("RADUI_A11Y", "1")
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		} else {
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	a, err := Open(context.Background(), &Options{AppName: "test app"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")
	a.Update(7, sampleTree("OK", "caf\xe9 \xe6\x97x", 2))
	<-cl.sig // the window is added

	field := nodePath(7, 3)
	if got := cl.call(app, field, ifText, "GetText", "ii", int32(0), int32(-1))[0]; got != "caf\uFFFD \uFFFD\uFFFDx" {
		t.Errorf("GetText = %q", got)
	}
	// Offsets still count one character per invalid byte.
	if got := cl.prop(app, field, ifText, "CharacterCount"); got != int32(8) {
		t.Errorf("CharacterCount = %v", got)
	}
	if got := cl.call(app, field, ifText, "GetText", "ii", int32(5), int32(8))[0]; got != "\uFFFD\uFFFDx" {
		t.Errorf("GetText(5, 8) = %q", got)
	}
	// Names go out in replies and in PropertyChange signals; a NUL is
	// not allowed in a D-Bus string either.
	next := sampleTree("b\xffd\x00", "caf\xe9 \xe6\x97xy", 2)
	a.Update(7, next)
	deadline := time.After(5 * time.Second)
	for names, inserts := 0, 0; names == 0 || inserts == 0; {
		select {
		case m := <-cl.sig:
			vs, _ := m.Values()
			switch {
			case m.Member == "PropertyChange" && vs[0] == "accessible-name":
				names++
				if v := vs[3]; v != "b\uFFFDd\uFFFD" {
					t.Errorf("name signal %q", v)
				}
			case m.Member == "TextChanged":
				inserts++
				if vs[0] != "insert" || vs[1] != int32(8) || vs[2] != int32(1) || vs[3] != "y" {
					t.Errorf("TextChanged %v", vs)
				}
			}
		case <-deadline:
			t.Fatal("no name or text signal")
		}
	}
	if got := cl.prop(app, nodePath(7, 2), ifAcc, "Name"); got != "b\uFFFDd\uFFFD" {
		t.Errorf("Name = %q", got)
	}
	// Still connected.
	if got := cl.prop(app, rootPath, ifAcc, "Name"); got != "test app" {
		t.Errorf("app Name = %v", got)
	}
}

func TestValidUTF8(t *testing.T) {
	for in, want := range map[string]string{
		"":              "",
		"héllo":         "héllo",
		"caf\xe9":       "caf\uFFFD",
		"\xe6\x97":      "\uFFFD\uFFFD",
		"a\x00b":        "a\uFFFDb",
		"\uFFFD\xff":    "\uFFFD\uFFFD",
		"\xed\xa0\x80z": "\uFFFD\uFFFD\uFFFDz", // a surrogate
	} {
		got := validUTF8(in)
		if got != want {
			t.Errorf("validUTF8(%q) = %q, want %q", in, got, want)
		}
		if utf8.RuneCountInString(got) != utf8.RuneCountInString(in) {
			t.Errorf("validUTF8(%q) changed the character count", in)
		}
	}
	// cleanValue copies and never changes its argument.
	tree := []any{"ok", []any{"x\xff", dbus.Variant{Sig: "s", Value: "\xfe"}}, []string{"a", "\x00"}, map[string]any{"k\xff": "v"}}
	got, changed := cleanValue(tree)
	if !changed || tree[1].([]any)[0] != "x\xff" || tree[2].([]string)[1] != "\x00" {
		t.Fatalf("cleanValue changed its argument: %q", tree)
	}
	g := got.([]any)
	if g[1].([]any)[0] != "x\uFFFD" || g[1].([]any)[1].(dbus.Variant).Value != "\uFFFD" || g[2].([]string)[1] != "\uFFFD" || g[3].(map[string]any)["k\uFFFD"] != "v" {
		t.Errorf("cleanValue = %q", got)
	}
}

// textChange splits on character boundaries of both texts, also in
// invalid UTF-8, and finds the same change as a diff of the characters.
func TestTextChange(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	parts := []string{"a", "b", "é", "è", "日", "本", "\xe6", "\x97", "\xa5", "\xff", "😀", "\n"}
	gen := func() string {
		var b strings.Builder
		for range rng.Intn(8) {
			b.WriteString(parts[rng.Intn(len(parts))])
		}
		return b.String()
	}
	for range 20000 {
		ov, nv := gen(), gen()
		if rng.Intn(3) == 0 {
			nv = ov[:rng.Intn(len(ov)+1)] + gen() + ov[rng.Intn(len(ov)+1):]
		}
		if rng.Intn(8) == 0 {
			// Long shared ends, which textChange compares a block at a
			// time first.
			pre := strings.Repeat("é日a", rng.Intn(3000))
			suf := strings.Repeat("b😀", rng.Intn(3000))
			ov, nv = pre+ov+suf, pre+nv+suf
		}
		at, del, ins := textChange(ov, nv)
		// Rebuild both texts from the parts.
		bp := bytesAt(ov, at)
		if bp+len(del) > len(ov) {
			t.Fatalf("textChange(%q, %q) = %d %q %q: out of range", ov, nv, at, del, ins)
		}
		prefix, suffix := ov[:bp], ov[bp+len(del):]
		if prefix+del+suffix != ov || prefix+ins+suffix != nv {
			t.Fatalf("textChange(%q, %q) = %d %q %q: parts do not rebuild the texts", ov, nv, at, del, ins)
		}
		// Each part holds whole characters in both texts.
		for _, c := range []struct{ whole, a, b, c string }{{ov, prefix, del, suffix}, {nv, prefix, ins, suffix}} {
			if utf8.RuneCountInString(c.whole) != utf8.RuneCountInString(c.a)+utf8.RuneCountInString(c.b)+utf8.RuneCountInString(c.c) {
				t.Fatalf("textChange(%q, %q) = %d %q %q: splits a character", ov, nv, at, del, ins)
			}
		}
		if at != utf8.RuneCountInString(prefix) {
			t.Fatalf("textChange(%q, %q): at %d, prefix %q", ov, nv, at, prefix)
		}
		// For valid text, as small as a diff of the characters.
		if utf8.ValidString(ov) && utf8.ValidString(nv) {
			or, nr := []rune(ov), []rune(nv)
			p := 0
			for p < len(or) && p < len(nr) && or[p] == nr[p] {
				p++
			}
			s := 0
			for s < len(or)-p && s < len(nr)-p && or[len(or)-1-s] == nr[len(nr)-1-s] {
				s++
			}
			if at != p || del != string(or[p:len(or)-s]) || ins != string(nr[p:len(nr)-s]) {
				t.Fatalf("textChange(%q, %q) = %d %q %q, want %d %q %q", ov, nv, at, del, ins, p, string(or[p:len(or)-s]), string(nr[p:len(nr)-s]))
			}
		}
	}
}

// eventText cuts long text at a character boundary, so a TextChanged
// signal stays far below D-Bus's 128 MB message limit.
func TestEventText(t *testing.T) {
	if eventText("abc") != "abc" {
		t.Fatal("short text cut")
	}
	s := strings.Repeat("a", maxEventText-1) + "日本"
	got := eventText(s)
	if len(got) != maxEventText-1 || !utf8.ValidString(got) {
		t.Fatalf("cut to %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}

// lineOf's binary search gives what a scan of the lines gives.
func TestLineOfSearch(t *testing.T) {
	scan := func(lines []TextLine, b int) int {
		k := len(lines) - 1
		for i, ln := range lines {
			if b < ln.Start {
				if i == 0 {
					return 0 // before the first line: the first line
				}
				break
			}
			if b < ln.End {
				return i
			}
			k = i
			if b == ln.End && (i+1 == len(lines) || lines[i+1].Start > b) {
				return i
			}
		}
		return max(k, 0)
	}
	rng := rand.New(rand.NewSource(2))
	for range 5000 {
		var lines []TextLine
		pos := rng.Intn(3)
		for range rng.Intn(6) {
			ln := TextLine{Start: pos, End: pos + rng.Intn(4)}
			pos = ln.End + rng.Intn(2) // a soft wrap, or a line break
			lines = append(lines, ln)
		}
		for b := -1; b <= pos+2; b++ {
			if got, want := lineOf(lines, b), scan(lines, b); got != want {
				t.Fatalf("lineOf(%v, %d) = %d, want %d", lines, b, got, want)
			}
		}
	}
}

// GetRangeExtents walks the range once: a whole big text, (0, -1),
// answers in time linear in its length (bug hunt 2, B2; before, each
// character scanned the text from its start, which for this text took
// hours under the adapter's lock).
func TestRangeExtentsBigText(t *testing.T) {
	const lines, per = 1024, 1024
	var b strings.Builder
	tx := &Text{}
	for l := range lines {
		ln := TextLine{Start: b.Len(), Bounds: gfx.Rect{Y: float64(l * 10), W: per, H: 10}}
		ln.X = make([]float64, 0, per+1)
		for i := range per {
			b.WriteByte('x')
			ln.X = append(ln.X, float64(i))
		}
		ln.X = append(ln.X, per)
		ln.End = b.Len()
		tx.Lines = append(tx.Lines, ln)
		b.WriteByte('\n')
	}
	tx.Value = b.String()
	tree := sampleTree("OK", "", 0)
	tree.Nodes[3].Text = tx
	a := &Adapter{windows: map[uint32]*window{}}
	tg := target{win: 1, w: &window{tree: tree}, n: tree.Nodes[3]}
	_, out, _, ok := a.answer(tg, ifText, "GetRangeExtents", []any{int32(0), int32(-1), uint32(0)})
	if !ok {
		t.Fatal("not answered")
	}
	x, y, w, h := a.rel(tg, gfx.Rect{W: per, H: lines * 10}, 0)
	want := []any{x, y, w, h}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("GetRangeExtents = %v, want %v", out, want)
		}
	}
}

// The one-pass walk gives the box a per-character lookup gives, with
// multi-byte and invalid characters.
func TestRangeExtentsMultibyte(t *testing.T) {
	s := "aé日\xe6\x97x😀\nbc"
	var xs []float64
	for i := range 13 {
		xs = append(xs, float64(i*3))
	}
	tx := &Text{Value: s, Lines: []TextLine{
		{Start: 0, End: 13, Bounds: gfx.Rect{X: 0, Y: 0, W: 40, H: 10}, X: xs},
		{Start: 14, End: 16, Bounds: gfx.Rect{X: 0, Y: 10, W: 20, H: 10}, X: []float64{0, 5, 10}},
	}}
	tree := sampleTree("OK", "", 0)
	tree.Nodes[3].Text = tx
	a := &Adapter{windows: map[uint32]*window{}}
	tg := target{win: 1, w: &window{tree: tree}, n: tree.Nodes[3]}
	n := utf8.RuneCountInString(s)
	for st := range n + 1 {
		for en := st; en <= n; en++ {
			r := charBox(tx, bytesAt(s, st))
			for o := st + 1; o < en; o++ {
				c := charBox(tx, bytesAt(s, o))
				x0, y0 := min(r.X, c.X), min(r.Y, c.Y)
				x1, y1 := max(r.X+r.W, c.X+c.W), max(r.Y+r.H, c.Y+c.H)
				r = gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
			}
			x, y, w, h := a.rel(tg, r, 0)
			_, out, _, _ := a.answer(tg, ifText, "GetRangeExtents", []any{int32(st), int32(en), uint32(0)})
			if out[0] != x || out[1] != y || out[2] != w || out[3] != h {
				t.Errorf("GetRangeExtents(%d, %d) = %v, want %v", st, en, out, []int32{x, y, w, h})
			}
		}
	}
}

// A long line whose X covers only the part in view (TextLine.XStart,
// radui-go issue #115) still reads as one whole line over AT-SPI, from
// any offset in it, in view or not; characters in view have their own
// boxes and points, and those out of view are pinned to the view's
// edges.
func TestClippedLongLine(t *testing.T) {
	const long, from, in = 100000, 50000, 100 // line length, first byte in view, bytes in view
	s := "short\n" + strings.Repeat("x", long) + "\nend"
	ls := len("short\n")
	xs := make([]float64, in+1)
	for i := range xs {
		xs[i] = 10 + float64(i*5)
	}
	tx := &Text{Value: s, Lines: []TextLine{
		{Start: 0, End: 5, Bounds: gfx.Rect{X: 10, Y: 0, W: 25, H: 10}, X: []float64{10, 15, 20, 25, 30, 35}},
		{Start: ls, End: ls + long, XStart: ls + from, X: xs, Bounds: gfx.Rect{X: 10, Y: 10, W: in * 5, H: 10}},
		{Start: ls + long + 1, End: len(s), Bounds: gfx.Rect{X: 10, Y: 20, W: 15, H: 10}, X: []float64{10, 15, 20, 25}},
	}}
	tree := sampleTree("OK", "", 0)
	tree.Nodes[3].Text = tx
	a := &Adapter{windows: map[uint32]*window{}}
	tg := target{win: 1, w: &window{tree: tree}, n: tree.Nodes[3]}
	line := strings.Repeat("x", long) + "\n"
	for _, off := range []int{ls, ls + 10, ls + from, ls + from + 50, ls + from + in + 10, ls + long - 1} {
		// GetStringAtOffset's granularity 3 and GetTextAtOffset's
		// boundary 5 are both "line".
		for m, g := range map[string]uint32{"GetStringAtOffset": 3, "GetTextAtOffset": 5} {
			_, out, _, _ := a.answer(tg, ifText, m, []any{int32(off), g})
			if out[0] != line || out[1] != int32(ls) || out[2] != int32(ls+long+1) {
				t.Fatalf("%s(%d, line) = %d..%d, want the whole line %d..%d", m, off, out[1], out[2], ls, ls+long+1)
			}
		}
	}
	_, out, _, _ := a.answer(tg, ifText, "GetTextAfterOffset", []any{int32(2), uint32(5)})
	if out[0] != line {
		t.Fatalf("line after the first: %d..%d", out[1], out[2])
	}
	_, out, _, _ = a.answer(tg, ifText, "GetTextBeforeOffset", []any{int32(ls + long + 2), uint32(5)})
	if out[0] != line {
		t.Fatalf("line before the last: %d..%d", out[1], out[2])
	}
	for _, c := range []struct {
		b    int
		want gfx.Rect
	}{
		{ls + from, gfx.Rect{X: 10, Y: 10, W: 5, H: 10}},
		{ls + from + 3, gfx.Rect{X: 25, Y: 10, W: 5, H: 10}},
		{ls + 5, gfx.Rect{X: 10, Y: 10, W: 0, H: 10}},              // before the view
		{ls + from + in + 7, gfx.Rect{X: 510, Y: 10, W: 0, H: 10}}, // after it
	} {
		if got := charBox(tx, c.b); got != c.want {
			t.Errorf("charBox(%d) = %v, want %v", c.b-ls, got, c.want)
		}
	}
	if got := offsetAt(tx, 27, 15); got != ls+from+3 {
		t.Errorf("offsetAt in view = %d, want %d", got-ls, from+3)
	}
	// The whole line's extents answer, walking only X's part for x.
	_, out, _, ok := a.answer(tg, ifText, "GetRangeExtents", []any{int32(ls), int32(ls + long), uint32(0)})
	if x, y, w, h := a.rel(tg, gfx.Rect{X: 10, Y: 10, W: in * 5, H: 10}, 0); !ok || out[0] != x || out[1] != y || out[2] != w || out[3] != h {
		t.Errorf("GetRangeExtents of the line = %v", out)
	}
}
