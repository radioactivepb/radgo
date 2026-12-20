//go:build windows

package window

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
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
			if b, ok := readDrop(obj, m); ok {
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
