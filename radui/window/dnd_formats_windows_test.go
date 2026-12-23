//go:build windows

package window

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// In-process tests of OLE drag and drop formats (radgo #36, #39): a
// real shell data object, filled the way another app would fill it,
// goes through our drop target's methods, and a drag out's data object
// is read back with the drop target's reader. No mouse and no second
// process, so they run on every Windows runner.

var procCreateStreamOnHGlobal = ole32DnD.Proc("CreateStreamOnHGlobal")

const testMime = "application/x-radui-test"

type dndEnv struct {
	t  *testing.T
	a  *App
	w  *Window
	ww *winWindow
}

func newDnDEnv(t *testing.T) *dndEnv {
	t.Helper()
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(a.Close)
	w, err := a.NewWindow(Options{Title: "dnd formats", Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	e := &dndEnv{t: t, a: a, w: w, ww: w.be.(winWin).ww}
	var ok bool
	e.ui(func() { ok = e.ww.b.ole && e.ww.drop != nil })
	if !ok {
		t.Skip("OLE drag and drop is not available on this thread")
	}
	return e
}

func (e *dndEnv) ui(f func()) { e.w.be.(winWin).call(f) }

// events returns what the app was sent so far.
func (e *dndEnv) events() []DropEvent {
	var out []DropEvent
	end := time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(end) {
		for ev := range e.a.PollTimeout(10 * time.Millisecond) {
			if d, ok := ev.(DropEvent); ok {
				out = append(out, d)
			}
		}
	}
	return out
}

// newDataObject makes an empty shell data object. UI thread.
func newDataObject(t *testing.T) uintptr {
	var obj uintptr
	if hr, _, _ := procSHCreateDataObject.Call(0, 0, 0, 0,
		uintptr(unsafe.Pointer(&iidIDataObject)), uintptr(unsafe.Pointer(&obj))); int32(hr) < 0 || obj == 0 {
		t.Fatalf("SHCreateDataObject: %#x", uint32(hr))
	}
	return obj
}

// setStream puts mem on a data object as an IStream in format cf.
func setStream(obj uintptr, cf uint16, mem []byte) bool {
	return setStreamAt(obj, cf, -1, mem)
}

// setBlockAt is setHGlobal for one item of a format with several.
func setBlockAt(obj uintptr, cf uint16, lindex int32, mem []byte) bool {
	h, err := win32.GlobalAlloc(win32.GMEM_MOVEABLE, uintptr(len(mem)))
	if err != nil {
		return false
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		win32.GlobalFree(h)
		return false
	}
	copy(unsafe.Slice((*byte)(p), len(mem)), mem)
	win32.GlobalUnlock(h)
	fe := hglobalFormat(cf)
	fe.lindex = lindex
	m := stgMedium{tymed: tymedHGlobal, handle: uintptr(h)}
	if hr := comCall(obj, dataObjSetData, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(&m)), 1); int32(hr) < 0 {
		win32.GlobalFree(h)
		return false
	}
	return true
}

// setStreamAt is setStream for one item of a format with several
// (FileContents).
func setStreamAt(obj uintptr, cf uint16, lindex int32, mem []byte) bool {
	h, err := win32.GlobalAlloc(win32.GMEM_MOVEABLE, uintptr(len(mem)))
	if err != nil {
		return false
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		win32.GlobalFree(h)
		return false
	}
	copy(unsafe.Slice((*byte)(p), len(mem)), mem)
	win32.GlobalUnlock(h)
	var stream uintptr
	if hr, _, _ := procCreateStreamOnHGlobal.Call(uintptr(h), 1, uintptr(unsafe.Pointer(&stream))); int32(hr) < 0 {
		win32.GlobalFree(h)
		return false
	}
	fe := hglobalFormat(cf)
	fe.tymed = tymedIStream
	fe.lindex = lindex
	m := stgMedium{tymed: tymedIStream, handle: stream}
	if hr := comCall(obj, dataObjSetData, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(&m)), 1); int32(hr) < 0 {
		comCall(stream, 2) // Release
		return false
	}
	return true
}

func testPNG(t *testing.T) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.Set(1, 1, color.NRGBA{R: 200, G: 10, B: 30, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestWindowsDropFormats drags a data object with text, files, HTML,
// PNG, RTF, a MIME-named format, a stream and a private format over a
// window: DropEnter lists every MIME type, files first, and a drop of
// each gives its data back.
func TestWindowsDropFormats(t *testing.T) {
	e := newDnDEnv(t)
	pngData := testPNG(t)
	html := []byte("<b>bold</b> & more")
	rtf := []byte(`{\rtf1\ansi x}`)
	var data uintptr
	var x, y int32
	e.ui(func() {
		data = newDataObject(t)
		set := func(name string, id uint16, mem []byte) {
			if id == 0 {
				id = registerFormat(name)
			}
			if !setHGlobal(data, id, mem) {
				t.Errorf("SetData %q %d failed", name, id)
			}
		}
		set("", cfUnicodeText, utf16Bytes("hello"))
		set("", cfHDrop, buildDropFiles([]string{`C:\dir\a b.txt`}))
		set(fmtHTML, 0, cfHTMLEncode(html))
		set(fmtPNG, 0, pngData)
		set(fmtRTF, 0, append(bytes.Clone(rtf), 0))
		set(testMime, 0, []byte("abc"))
		set("Radui Private Format", 0, []byte("private"))
		if !setStream(data, registerFormat("text/x-radui-stream"), []byte("from a stream")) {
			t.Log("the shell data object took no IStream; stream reads stay untested here")
		}
		p := win32.ClientToScreen(e.ww.hwnd, win32.Point{X: 10, Y: 10})
		x, y = p.X, p.Y
	})
	defer e.ui(func() { comCall(data, dataObjRelease) })

	enter := func() []string {
		var eff uint32
		e.ui(func() {
			eff = dropEffectCopy | dropEffectMove
			targetEnter(e.ww.drop.obj, data, 0, x, y, uintptr(unsafe.Pointer(&eff)))
		})
		for _, ev := range e.events() {
			if ev.Kind == DropEnter {
				return ev.Mimes
			}
		}
		t.Fatal("no DropEnter")
		return nil
	}
	mimes := enter()
	t.Logf("offered: %q", mimes)
	want := []string{MimeURIList, MimeText, MimeHTML, MimePNG, mimeRTF, testMime}
	for _, m := range want {
		if !slices.Contains(mimes, m) {
			t.Errorf("DropEnter Mimes %q lack %q", mimes, m)
		}
	}
	if len(mimes) == 0 || mimes[0] != MimeURIList {
		t.Errorf("Mimes %q do not start with files", mimes)
	}
	for _, m := range mimes {
		if !mimeShaped(m) {
			t.Errorf("Mimes has a non-MIME name %q", m)
		}
	}
	e.ui(func() { targetLeave(e.ww.drop.obj) })
	e.events()

	cases := map[string][]byte{
		MimeText:    []byte("hello"),
		MimeURIList: []byte("file:///C:/dir/a%20b.txt\r\n"),
		MimeHTML:    html,
		MimePNG:     pngData,
		mimeRTF:     rtf,
		testMime:    []byte("abc"),
	}
	if slices.Contains(mimes, "text/x-radui-stream") {
		cases["text/x-radui-stream"] = []byte("from a stream")
	}
	for m, wantData := range cases {
		enter()
		var eff uint32
		e.ui(func() {
			e.ww.acceptDrop(m)
			eff = dropEffectCopy
			targetDrop(e.ww.drop.obj, data, 0, x, y, uintptr(unsafe.Pointer(&eff)))
		})
		var got *DropEvent
		for _, ev := range e.events() {
			if ev.Kind == DropDrop {
				got = &ev
			}
		}
		switch {
		case got == nil:
			t.Errorf("%s: no DropDrop (effect %d)", m, eff)
		case got.Mime != m:
			t.Errorf("%s: dropped as %q", m, got.Mime)
		case !bytes.Equal(got.Data, wantData) && !(m == testMime && bytes.HasPrefix(got.Data, wantData)):
			// A binary type keeps the whole block, which Windows may round up.
			t.Errorf("%s: data %q, want %q", m, got.Data, wantData)
		}
	}
}

// TestWindowsDropBrowserPicture drops pictures the way Edge and Chrome
// drag them: the link, text and HTML as formats, the picture only as a
// virtual file in a stream (#65).
func TestWindowsDropBrowserPicture(t *testing.T) {
	e := newDnDEnv(t)
	pngData := testPNG(t)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 9, 4)), nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		group []byte
		file  []byte
		block bool     // the file in global memory, not a stream
		disk  []string // the files it is on disk too, as from Explorer
		mimes []string
		take  string
		want  []byte // nil: a PNG 9 pixels wide
	}{
		{"png", buildFileGroup(0x8000, 0, 0, "picture.png"), pngData, false, nil, []string{MimePNG}, MimePNG, pngData},
		{"jpeg", buildFileGroup(0x8000, 0, 0, "photo.jpg"), jpg.Bytes(), false, nil, []string{"image/jpeg", MimePNG}, "image/jpeg", jpg.Bytes()},
		{"jpeg as png", buildFileGroup(0x8000, 0, 0, "photo.jpg"), jpg.Bytes(), false, nil, []string{"image/jpeg", MimePNG}, MimePNG, nil},
		{"html beside it", buildFileGroup(0x8000, 0, 0, "picture.png"), pngData, false, nil, []string{MimePNG}, MimeHTML, []byte("<img>")},
		{"two files", buildFileGroup(0x8000, 0, 0, "a.png", "b.png"), pngData, false, nil, nil, MimeHTML, []byte("<img>")},
		{"in global memory", buildFileGroup(fdFileSize, 0, uint64(len(pngData)), "picture.png"), pngData, true, nil, []string{MimePNG}, MimePNG, pngData},
		{"not a picture", buildFileGroup(0x8000, 0, 0, "a.pdf"), pngData, false, nil, nil, MimeHTML, []byte("<img>")},
		{"file on disk", buildFileGroup(0x8000, 0, 0, "photo.jpg"), jpg.Bytes(), false, []string{`C:\dir\photo.jpg`}, nil, MimeHTML, []byte("<img>")},
	} {
		t.Run(c.name, func(t *testing.T) {
			var data uintptr
			var x, y int32
			var eff uint32
			set := true
			e.ui(func() {
				data = newDataObject(t)
				set = setHGlobal(data, registerFormat(fmtURLW), utf16Bytes("https://example.com/picture.png")) &&
					setHGlobal(data, cfUnicodeText, utf16Bytes("https://example.com/picture.png")) &&
					setHGlobal(data, registerFormat(fmtHTML), cfHTMLEncode([]byte("<img>"))) &&
					setHGlobal(data, registerFormat(fmtFileGroup), c.group)
				if c.block {
					set = set && setBlockAt(data, registerFormat(fmtFileContents), 0, c.file)
				} else {
					set = set && setStreamAt(data, registerFormat(fmtFileContents), 0, c.file)
				}
				if c.disk != nil {
					set = set && setHGlobal(data, cfHDrop, buildDropFiles(c.disk))
				}
				p := win32.ClientToScreen(e.ww.hwnd, win32.Point{X: 10, Y: 10})
				x, y = p.X, p.Y
				eff = dropEffectCopy
				targetEnter(e.ww.drop.obj, data, 0, x, y, uintptr(unsafe.Pointer(&eff)))
			})
			defer e.ui(func() { comCall(data, dataObjRelease) })
			if !set {
				t.Fatal("the shell data object did not take the formats")
			}
			want := append([]string{MimeURIList, MimeText, MimeHTML}, c.mimes...)
			entered := false
			for _, ev := range e.events() {
				if ev.Kind != DropEnter {
					continue
				}
				entered = true
				if !slices.Equal(ev.Mimes, want) {
					t.Errorf("offered %q, want %q", ev.Mimes, want)
				}
			}
			if !entered {
				t.Error("no DropEnter")
			}
			e.ui(func() {
				e.ww.acceptDrop(c.take)
				eff = dropEffectCopy
				targetDrop(e.ww.drop.obj, data, 0, x, y, uintptr(unsafe.Pointer(&eff)))
			})
			var got *DropEvent
			for _, ev := range e.events() {
				if ev.Kind == DropDrop {
					got = &ev
				}
			}
			if got == nil || got.Mime != c.take {
				t.Fatalf("dropped %+v, want %s", got, c.take)
			}
			if c.want == nil {
				if cfg, err := png.DecodeConfig(bytes.NewReader(got.Data)); err != nil || cfg.Width != 9 {
					t.Errorf("not a PNG 9 pixels wide: %v %v", cfg.Width, err)
				}
			} else if !bytes.Equal(got.Data, c.want) {
				t.Errorf("%d bytes %.40q, want %d", len(got.Data), got.Data, len(c.want))
			}
		})
	}
}

// TestWindowsDragOutFormats starts a drag out with text, a file, HTML,
// PNG, RTF and a MIME-named type, and reads its data object back the
// way a drop target does: every type comes back.
func TestWindowsDragOutFormats(t *testing.T) {
	e := newDnDEnv(t)
	pngData := testPNG(t)
	data := map[string][]byte{
		MimeText:     []byte("text out"),
		MimeURIList:  []byte("file:///C:/dir/a%20b.txt\r\n"),
		MimeHTML:     []byte("<i>html out</i>"),
		MimePNG:      pngData,
		mimeRTF:      []byte(`{\rtf1 rtf out}`),
		testMime:     []byte("custom out"),
		"not a mime": []byte("ignored"),
	}
	var started bool
	var offered []string
	got := map[string][]byte{}
	var hasDIB bool
	e.ui(func() {
		e.ww.held = []Button{ButtonLeft}
		started = e.ww.startDrag(data)
		e.ww.held = nil
		if !started {
			return
		}
		obj := e.ww.b.drag.data
		offered = dropTypes(offeredFormats(obj))
		for m := range data {
			if b, ok := readDrop(obj, m, virtualFile{}); ok {
				got[m] = b
			}
		}
		hasDIB = dataHas(obj, cfDIBV5)
		e.ww.b.cancelDrag()
	})
	if !started {
		t.Fatal("startDrag refused")
	}
	t.Logf("offered: %q", offered)
	for m, want := range data {
		if m == "not a mime" {
			if _, ok := got[m]; ok || slices.Contains(offered, m) {
				t.Errorf("%q was offered", m)
			}
			continue
		}
		if !slices.Contains(offered, m) {
			t.Errorf("%s not offered", m)
		}
		if !bytes.Equal(got[m], want) && !(m == testMime && bytes.HasPrefix(got[m], want)) {
			t.Errorf("%s read back as %q, want %q", m, got[m], want)
		}
	}
	if !hasDIB {
		t.Error("no CF_DIBV5 for apps that take only bitmaps")
	}

	// Only HTML: still a drag, a copy.
	e.ui(func() {
		e.ww.held = []Button{ButtonLeft}
		started = e.ww.startDrag(map[string][]byte{MimeHTML: []byte("<p>x</p>")})
		e.ww.held = nil
		if started {
			if a := e.ww.b.drag.allowed; a != dropEffectCopy {
				t.Errorf("an HTML-only drag allows %d, want copy", a)
			}
			e.ww.b.cancelDrag()
		}
	})
	if !started {
		t.Error("startDrag refused an HTML-only drag")
	}
}

// TestWindowsDropAsksAtThePoint drops at a point no DragOver named, as
// OLE does when the pointer moved and the button went up at once: the
// app is told of the move before the drop (radgo #172).
func TestWindowsDropAsksAtThePoint(t *testing.T) {
	e := newDnDEnv(t)
	var data uintptr
	var from, to win32.Point
	e.ui(func() {
		data = newDataObject(t)
		if !setHGlobal(data, cfUnicodeText, utf16Bytes("hello")) {
			t.Error("SetData failed")
		}
		from = win32.ClientToScreen(e.ww.hwnd, win32.Point{X: 10, Y: 10})
		to = win32.ClientToScreen(e.ww.hwnd, win32.Point{X: 60, Y: 40})
	})
	defer e.ui(func() { comCall(data, dataObjRelease) })
	eff := new(uint32) // on the heap: it goes to the target as a uintptr
	e.ui(func() {
		*eff = dropEffectCopy
		targetEnter(e.ww.drop.obj, data, 0, from.X, from.Y, uintptr(unsafe.Pointer(eff)))
	})
	enter := e.events()
	if len(enter) != 1 || enter[0].Kind != DropEnter {
		t.Fatalf("events %+v, want a DropEnter", enter)
	}
	e.w.AcceptDrop(MimeText)
	e.ui(func() {
		*eff = dropEffectCopy
		targetDrop(e.ww.drop.obj, data, 0, to.X, to.Y, uintptr(unsafe.Pointer(eff)))
	})
	got := e.events()
	if len(got) != 2 || got[0].Kind != DropMove || got[1].Kind != DropDrop {
		t.Fatalf("events %+v, want a DropMove and the DropDrop", got)
	}
	if got[0].X != got[1].X || got[0].Y != got[1].Y || got[0].X == enter[0].X {
		t.Errorf("move at %v,%v and drop at %v,%v, want both at the drop point", got[0].X, got[0].Y, got[1].X, got[1].Y)
	}
	if string(got[1].Data) != "hello" || *eff != dropEffectCopy {
		t.Errorf("data %q, effect %d", got[1].Data, *eff)
	}
}

// TestWindowsDragOutImage drags an image with nothing else out: it is a
// file too, copy only, and gone when nothing took it (#119).
func TestWindowsDragOutImage(t *testing.T) {
	e := newDnDEnv(t)
	pngData := testPNG(t)
	var list []byte
	var allowed uint32
	var started, listed bool
	start := func(data map[string][]byte) {
		e.ww.held = []Button{ButtonLeft}
		started = e.ww.startDrag(data)
		e.ww.held = nil
		if started {
			obj := e.ww.b.drag.data
			allowed = e.ww.b.drag.allowed
			list, listed = readDrop(obj, mimeURIList, virtualFile{})
		}
	}
	e.ui(func() {
		start(map[string][]byte{MimePNG: pngData, MimeText: []byte("caption")})
		if !started {
			return
		}
		if got, ok := readDrop(e.ww.b.drag.data, MimeText, virtualFile{}); !ok || string(got) != "caption" {
			t.Errorf("text %q %v", got, ok)
		}
	})
	if !started || !listed || allowed != dropEffectCopy {
		t.Fatalf("started %v, a file %v, allowed %d", started, listed, allowed)
	}
	paths := uriListPaths(string(list))
	if len(paths) != 1 || filepath.Base(paths[0]) != "image.png" {
		t.Fatalf("files %q", paths)
	}
	if got, err := os.ReadFile(paths[0]); err != nil || !bytes.Equal(got, pngData) {
		t.Errorf("the file differs from the image: %v", err)
	}
	e.ui(func() { e.ww.b.cancelDrag() })
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Errorf("the file is left after a cancelled drag: %v", err)
	}
	e.ui(func() {
		start(map[string][]byte{MimePNG: pngData, mimeURIList: []byte("https://example.com/a.png")})
		e.ww.b.cancelDrag()
	})
	if !started || string(list) != "https://example.com/a.png\r\n" {
		t.Errorf("a link with an image: %v %q", started, list)
	}
}
