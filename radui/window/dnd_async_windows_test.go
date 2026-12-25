//go:build windows

package window

import (
	"runtime"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// sourceThread stands in for the program a drag comes from: a COM
// apartment of its own, which runs funcs and answers calls.
type sourceThread chan func()

func newSourceThread(t *testing.T) sourceThread {
	s := make(sourceThread)
	ready := make(chan bool)
	stop, gone := make(chan struct{}), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(gone)
		ok := comInit()
		ready <- ok
		if !ok {
			return
		}
		defer comUninit()
		for {
			pumpMessages()
			select {
			case f := <-s:
				f()
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	if !<-ready {
		t.Skip("no COM apartment")
	}
	t.Cleanup(func() { close(stop); <-gone })
	return s
}

func pumpMessages() {
	var m win32.Msg
	for win32.PeekMessage(&m, 0, 0, 0, win32.PM_REMOVE) {
		win32.DispatchMessage(&m)
	}
}

func (s sourceThread) do(f func()) {
	done := make(chan struct{})
	s <- func() { defer close(done); f() }
	<-done
}

// asyncSource is a data object as Chromium's for a file it has yet to
// download: it says CF_HDROP and gives it only between StartOperation and
// EndOperation, once the download is done.
type asyncSource struct {
	sync   bool // GetAsyncMode says no
	link   []byte
	files  []byte        // the CF_HDROP; nil when the download fails
	loaded chan struct{} // closed when the download is done
	deaf   bool          // it answers no other call while it downloads

	mu      sync.Mutex
	started int
	asked   int // GetData calls that waited
	ended   []asyncEnd
	refs    int
}

type asyncEnd struct{ hr, effect uint32 }

func (s *asyncSource) state() (started, asked int, ended []asyncEnd) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started, s.asked, slices.Clone(s.ended)
}

var (
	asyncOnce      sync.Once
	asyncDataVtbl  [12]uintptr
	asyncVtbl      [8]uintptr
	asyncMu        sync.Mutex
	asyncObjects   = map[uintptr]*asyncSource{} // both interfaces' addresses
	asyncInterface = map[uintptr][2]uintptr{}   // to the data object and its IDataObjectAsyncCapability
)

func asyncOf(this uintptr) (*asyncSource, [2]uintptr) {
	asyncMu.Lock()
	defer asyncMu.Unlock()
	return asyncObjects[this], asyncInterface[this]
}

// object makes the COM object of s, which lives as long as the process.
func (s *asyncSource) object(t *testing.T) uintptr {
	asyncOnce.Do(func() {
		notImpl2 := syscall.NewCallback(func(_, _ uintptr) uintptr { return hrENotImpl })
		notImpl3 := syscall.NewCallback(func(_, _, _ uintptr) uintptr { return hrENotImpl })
		notImpl4 := syscall.NewCallback(func(_, _, _, _ uintptr) uintptr { return hrENotImpl })
		notImpl5 := syscall.NewCallback(func(_, _, _, _, _ uintptr) uintptr { return hrENotImpl })
		ref := func(this uintptr, d int) uintptr {
			s, _ := asyncOf(this)
			s.mu.Lock()
			defer s.mu.Unlock()
			s.refs += d
			return uintptr(max(s.refs, 1))
		}
		query := syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
			_, objs := asyncOf(this)
			out := win32.FromLParam[uintptr](ppv)
			switch *win32.FromLParam[comGUID](riid) {
			case iidIUnknown, iidIDataObject:
				*out = objs[0]
			case iidIAsyncCapability:
				*out = objs[1]
			default:
				*out = 0
				return hrNoInterface
			}
			ref(this, 1)
			return hrOK
		})
		addRef := syscall.NewCallback(func(this uintptr) uintptr { return ref(this, 1) })
		release := syscall.NewCallback(func(this uintptr) uintptr { return ref(this, -1) })
		asyncDataVtbl = [12]uintptr{query, addRef, release,
			syscall.NewCallback(asyncGetData),
			notImpl3, // GetDataHere
			syscall.NewCallback(func(this, fe uintptr) uintptr {
				s, _ := asyncOf(this)
				switch win32.FromLParam[formatEtc](fe).cfFormat {
				case cfHDrop:
					return hrOK
				case registerFormat(fmtURLW):
					if s.link != nil {
						return hrOK
					}
				}
				return hrDVEFormat
			}),
			notImpl3, // GetCanonicalFormatEtc
			notImpl4, // SetData
			notImpl3, // EnumFormatEtc
			notImpl5, // DAdvise
			notImpl2, // DUnadvise
			notImpl2, // EnumDAdvise
		}
		asyncVtbl = [8]uintptr{query, addRef, release,
			notImpl2, // SetAsyncMode
			syscall.NewCallback(func(this, on uintptr) uintptr {
				s, _ := asyncOf(this)
				*win32.FromLParam[int32](on) = -1
				if s.sync {
					*win32.FromLParam[int32](on) = 0
				}
				return hrOK
			}),
			syscall.NewCallback(func(this, _ uintptr) uintptr {
				s, _ := asyncOf(this)
				s.mu.Lock()
				defer s.mu.Unlock()
				s.started++
				return hrOK
			}),
			notImpl2, // InOperation
			syscall.NewCallback(func(this, hr, _, effect uintptr) uintptr {
				s, _ := asyncOf(this)
				s.mu.Lock()
				defer s.mu.Unlock()
				s.ended = append(s.ended, asyncEnd{uint32(hr), uint32(effect)})
				return hrOK
			}),
		}
	})
	var objs [2]uintptr
	for i, vtbl := range []*uintptr{&asyncDataVtbl[0], &asyncVtbl[0]} {
		p, _, _ := procCoTaskMemAlloc.Call(unsafe.Sizeof(uintptr(0)))
		if p == 0 {
			t.Error("CoTaskMemAlloc failed")
			return 0
		}
		*win32.FromLParam[uintptr](p) = uintptr(unsafe.Pointer(vtbl))
		objs[i] = p
	}
	asyncMu.Lock()
	defer asyncMu.Unlock()
	for _, p := range objs {
		asyncObjects[p], asyncInterface[p] = s, objs
	}
	return objs[0]
}

func asyncGetData(this, pfe, pm uintptr) uintptr {
	s, _ := asyncOf(this)
	m := win32.FromLParam[stgMedium](pm)
	*m = stgMedium{}
	var mem []byte
	switch win32.FromLParam[formatEtc](pfe).cfFormat {
	case registerFormat(fmtURLW):
		mem = s.link
	case cfHDrop:
		s.mu.Lock()
		on := s.started > len(s.ended)
		if on {
			s.asked++
		}
		s.mu.Unlock()
		if on {
			// Chromium answers other calls while it downloads.
			for done := false; !done; {
				if !s.deaf {
					pumpMessages()
				}
				select {
				case <-s.loaded:
					done = true
				case <-time.After(2 * time.Millisecond):
				}
			}
			mem = s.files
		}
	}
	if mem == nil {
		return hrDVEFormat
	}
	h, err := win32.GlobalAlloc(win32.GMEM_MOVEABLE, uintptr(len(mem)))
	if err != nil {
		return hrEFail
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		return hrEFail
	}
	copy(unsafe.Slice((*byte)(p), len(mem)), mem)
	win32.GlobalUnlock(h)
	m.tymed, m.handle = tymedHGlobal, uintptr(h)
	return hrOK
}

// asyncDrag drags data objects of another thread over a window.
type asyncDrag struct {
	*dndEnv
	src      sourceThread
	released func() // runs between Drop and the release of the data object
}

// proxy is s's data object as the UI thread sees it. The UI thread
// releases it when the test ends.
func (d *asyncDrag) proxy(s *asyncSource) uintptr {
	stream, data := new(uintptr), new(uintptr)
	d.src.do(func() {
		obj := s.object(d.t)
		if hr, _, _ := procMarshalToStream.Call(uintptr(unsafe.Pointer(&iidIDataObject)), obj, uintptr(unsafe.Pointer(stream))); int32(hr) < 0 {
			d.t.Errorf("CoMarshalInterThreadInterfaceInStream: %#x", uint32(hr))
		}
	})
	if *stream == 0 {
		d.t.FailNow()
	}
	d.ui(func() {
		if hr, _, _ := procUnmarshalFromStream.Call(*stream, uintptr(unsafe.Pointer(&iidIDataObject)), uintptr(unsafe.Pointer(data))); int32(hr) < 0 {
			d.t.Errorf("CoGetInterfaceAndReleaseStream: %#x", uint32(hr))
		}
	})
	if *data == 0 {
		d.t.FailNow()
	}
	return *data
}

// drop drags data over the window and drops it as a text/uri-list if the
// window takes it, with Control held (end checks that the app hears so). It
// returns the effect of the drop, or of the drag if it was refused.
func (d *asyncDrag) drop(data uintptr) uint32 {
	eff := new(uint32)
	var x, y int32
	d.ui(func() {
		d.ww.b.dropHelperTried = true // the shell's helper is not under test
		p := win32.ClientToScreen(d.ww.hwnd, win32.Point{X: 10, Y: 10})
		x, y = p.X, p.Y
		*eff = dropEffectCopy
		targetEnter(d.ww.drop.obj, data, mkControl, x, y, uintptr(unsafe.Pointer(eff)))
		d.ww.acceptDrop(mimeURIList)
		*eff = dropEffectCopy
		targetOver(d.ww.drop.obj, mkControl, x, y, uintptr(unsafe.Pointer(eff)))
		if *eff == dropEffectNone {
			targetLeave(d.ww.drop.obj)
			return
		}
		*eff = dropEffectCopy
		start := time.Now()
		targetDrop(d.ww.drop.obj, data, mkControl, x, y, uintptr(unsafe.Pointer(eff)))
		if took := time.Since(start); took > 5*time.Second {
			d.t.Errorf("Drop took %v", took)
		}
		if d.released != nil {
			d.released()
		}
		// As OLE does. The source has to live without it.
		comCall(data, dataObjRelease)
	})
	return *eff
}

// end polls until the drag over the window ends, for at most limit.
func (d *asyncDrag) end(limit time.Duration) *DropEvent {
	for stop := time.Now().Add(limit); time.Now().Before(stop); {
		for ev := range d.a.PollTimeout(10 * time.Millisecond) {
			if e, ok := ev.(DropEvent); ok && (e.Kind == DropDrop || e.Kind == DropLeave) {
				if e.Kind == DropDrop && (e.Mods != ModCtrl || !e.ModsKnown) {
					d.t.Errorf("modifiers %v (known: %v) at the drop, want Control", e.Mods, e.ModsKnown)
				}
				return &e
			}
		}
	}
	return nil
}

func newAsyncDrag(t *testing.T) *asyncDrag {
	return &asyncDrag{dndEnv: newDnDEnv(t), src: newSourceThread(t)}
}

func newAsyncSource() *asyncSource {
	return &asyncSource{files: buildDropFiles([]string{`C:\dir\a mail.eml`}), loaded: make(chan struct{})}
}

const asyncList = "file:///C:/dir/a%20mail.eml\r\n"

// waitEnded waits for the source to be told that the operation ended, and
// to be let go.
func waitEnded(t *testing.T, s *asyncSource, want asyncEnd) {
	t.Helper()
	for stop := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		s.mu.Lock()
		started, ended, refs := s.started, slices.Clone(s.ended), s.refs
		s.mu.Unlock()
		if started == 1 && slices.Equal(ended, []asyncEnd{want}) && refs == 0 {
			return
		}
		if time.Now().After(stop) {
			t.Errorf("StartOperation %d times, EndOperation %+v, %d references left; want once with %+v and none", started, ended, refs, want)
			return
		}
	}
}

// TestWindowsDropAsync drops a file that the source has yet to download, as
// a mail from the new Outlook (#241): the window goes on working until it
// is there, takes no other drag meanwhile, and gets the file then.
func TestWindowsDropAsync(t *testing.T) {
	d := newAsyncDrag(t)
	s := newAsyncSource()
	if eff := d.drop(d.proxy(s)); eff != dropEffectCopy {
		t.Fatalf("effect %d, want a copy", eff)
	}
	if ev := d.events(); len(ev) != 2 || ev[0].Kind != DropEnter || ev[1].Kind != DropMove || !ev[1].Released {
		t.Errorf("events %+v, want DropEnter and the release", ev)
	}
	if e := d.end(300 * time.Millisecond); e != nil {
		t.Fatalf("the drag ended before the file was there: %+v", e)
	}
	if _, asked, _ := s.state(); asked != 1 {
		t.Errorf("the source was asked for its files %d times, want once", asked)
	}
	// Another drag.
	other := &fakeSource{blocks: map[uint16][]byte{cfHDrop: buildDropFiles([]string{`C:\other.txt`})}}
	var data uintptr
	d.ui(func() { data = other.object(t) })
	if eff := d.drop(data); eff != dropEffectNone {
		t.Errorf("another drag got effect %d while the first drop waits", eff)
	}
	for _, e := range d.events() {
		t.Errorf("another drag gave %+v while the first drop waits", e)
	}
	close(s.loaded)
	e := d.end(5 * time.Second)
	want := 10 / d.w.Scale() // drop's point is in device pixels
	if e == nil || e.Kind != DropDrop || e.Mime != mimeURIList || string(e.Data) != asyncList || e.X != want || e.Y != want {
		t.Fatalf("got %+v, want the file dropped at %v, %v", e, want, want)
	}
	waitEnded(t, s, asyncEnd{hrOK, dropEffectCopy})
	if eff := d.drop(data); eff != dropEffectCopy {
		t.Errorf("the next drag got effect %d, want a copy", eff)
	}
	if e := d.end(time.Second); e == nil || e.Kind != DropDrop {
		t.Errorf("the next drag gave %+v", e)
	}
}

// TestWindowsDropAsyncDeaf: a source that answers no other call while it
// downloads does not hold up the window, though OLE lets go of the data
// object, a call to the source, after Drop.
func TestWindowsDropAsyncDeaf(t *testing.T) {
	d := newAsyncDrag(t)
	s := newAsyncSource()
	s.deaf = true
	time.AfterFunc(3*time.Second, func() { close(s.loaded) })
	data := d.proxy(s)
	d.released = func() { time.Sleep(200 * time.Millisecond) } // the thread that fetches gets its chance
	start := time.Now()
	d.drop(data)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the drop held the window for %v", took)
	}
	if e := d.end(10 * time.Second); e == nil || e.Kind != DropDrop || string(e.Data) != asyncList {
		t.Errorf("got %+v, want the file", e)
	}
	waitEnded(t, s, asyncEnd{hrOK, dropEffectCopy})
}

// TestWindowsDropAsyncFails: a download that fails ends the drag with
// DropLeave, or drops the link the source offers beside the file.
func TestWindowsDropAsyncFails(t *testing.T) {
	d := newAsyncDrag(t)
	for _, link := range []string{"", "https://example.com/a"} {
		s := newAsyncSource()
		s.files = nil
		if link != "" {
			s.link = utf16Bytes(link)
		}
		close(s.loaded)
		d.drop(d.proxy(s))
		e := d.end(5 * time.Second)
		switch {
		case e == nil:
			t.Errorf("link %q: the drag did not end", link)
		case link == "" && e.Kind != DropLeave:
			t.Errorf("got %+v, want DropLeave", e)
		case link != "" && (e.Kind != DropDrop || string(e.Data) != link+"\r\n"):
			t.Errorf("got %+v, want the link", e)
		}
		waitEnded(t, s, asyncEnd{hrEFail, dropEffectNone})
	}
}

// TestWindowsDropAsyncFileBeforeLink: the file is dropped, not the link
// beside it.
func TestWindowsDropAsyncFileBeforeLink(t *testing.T) {
	d := newAsyncDrag(t)
	s := newAsyncSource()
	s.link = utf16Bytes("https://example.com/a")
	close(s.loaded)
	d.drop(d.proxy(s))
	if e := d.end(5 * time.Second); e == nil || e.Kind != DropDrop || string(e.Data) != asyncList {
		t.Errorf("got %+v, want the file", e)
	}
	waitEnded(t, s, asyncEnd{hrOK, dropEffectCopy})
}

// TestWindowsDropNotAsync: a source that gives no files and is not
// asynchronous is not waited for.
func TestWindowsDropNotAsync(t *testing.T) {
	d := newAsyncDrag(t)
	s := newAsyncSource()
	s.sync = true
	close(s.loaded)
	if eff := d.drop(d.proxy(s)); eff != dropEffectNone {
		t.Errorf("effect %d, want none", eff)
	}
	if e := d.end(time.Second); e == nil || e.Kind != DropLeave {
		t.Errorf("got %+v, want DropLeave", e)
	}
	if started, _, _ := s.state(); started != 0 {
		t.Error("StartOperation was called")
	}
}

// TestWindowsDropAsyncStuck: after lateDropHold a new drag takes the place
// of a drop whose files have not come, and they are not dropped later.
func TestWindowsDropAsyncStuck(t *testing.T) {
	d := newAsyncDrag(t)
	s := newAsyncSource()
	d.drop(d.proxy(s))
	d.ui(func() { d.ww.drop.late.since = time.Now().Add(-lateDropHold) })
	other := &fakeSource{blocks: map[uint16][]byte{cfHDrop: buildDropFiles([]string{`C:\other.txt`})}}
	var data uintptr
	d.ui(func() { data = other.object(t) })
	if eff := d.drop(data); eff != dropEffectCopy {
		t.Errorf("a new drag got effect %d, want a copy", eff)
	}
	var kinds []DropKind
	for _, e := range d.events() {
		kinds = append(kinds, e.Kind)
	}
	if want := []DropKind{DropEnter, DropMove, DropLeave, DropEnter, DropDrop}; !slices.Equal(kinds, want) {
		t.Errorf("events %v, want %v", kinds, want)
	}
	close(s.loaded)
	waitEnded(t, s, asyncEnd{hrOK, dropEffectCopy})
	if e := d.end(300 * time.Millisecond); e != nil {
		t.Errorf("the old drop still gave %+v", e)
	}
}

// TestWindowsDropAsyncClose closes the window, then the App, while a drop
// waits for its files, and the App before the source was asked for them.
func TestWindowsDropAsyncClose(t *testing.T) {
	for i := range 3 {
		whole, early := i == 1, i == 2
		d := newAsyncDrag(t)
		s := newAsyncSource()
		d.drop(d.proxy(s))
		if early {
			d.a.Close() // before the source is asked
			close(s.loaded)
			waitEnded(t, s, asyncEnd{hrOK, dropEffectCopy})
			continue
		}
		for stop := time.Now().Add(5 * time.Second); time.Now().Before(stop); {
			if _, asked, _ := s.state(); asked > 0 {
				break
			}
			d.a.PollTimeout(5 * time.Millisecond)
		}
		if whole {
			d.a.Close()
		} else {
			d.w.Close()
		}
		close(s.loaded)
		waitEnded(t, s, asyncEnd{hrOK, dropEffectCopy})
		if !whole {
			if e := d.end(200 * time.Millisecond); e != nil && e.Kind == DropDrop {
				t.Errorf("a closed window got %+v", e)
			}
		}
	}
}
