//go:build windows

package window

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Virtual files (radgo #65), without a mouse or a second process. The
// source is a data object made here, so that it can do what a shell data
// object cannot: give storages, fail, and not list FileContents.

var (
	procCreateILockBytes      = ole32DnD.Proc("CreateILockBytesOnHGlobal")
	procStgCreateOnILockBytes = ole32DnD.Proc("StgCreateDocfileOnILockBytes")
	procStgOpenStorage        = ole32DnD.Proc("StgOpenStorage")
)

const (
	hrEFail     = 0x80004005
	hrENotImpl  = 0x80004001
	hrDVEFormat = 0x80040064
)

// fakeFile is what a fakeSource gives as one file's contents.
type fakeFile struct {
	tymed uint32 // tymedHGlobal, tymedIStream or tymedIStorage
	data  []byte // a storage holds it in a stream named "body"
	fail  bool
}

// fakeSource is an IDataObject with a file group and contents. Like
// classic Outlook, it neither lists nor answers QueryGetData for
// FileContents.
type fakeSource struct {
	group []byte
	files map[int]fakeFile
	// answers makes QueryGetData say yes for FileContents, as browsers
	// and mail apps other than classic Outlook do.
	answers bool
	// blocks are other formats, in global memory. A nil one is listed
	// and then not given.
	blocks map[uint16][]byte
}

var (
	fakeOnce    sync.Once
	fakeVtbl    [12]uintptr
	fakeSources = map[uintptr]*fakeSource{}
)

// object makes the COM object of s. It lives as long as the process. UI
// thread.
func (s *fakeSource) object(t *testing.T) uintptr {
	fakeOnce.Do(func() {
		notImpl2 := syscall.NewCallback(func(_, _ uintptr) uintptr { return hrENotImpl })
		notImpl3 := syscall.NewCallback(func(_, _, _ uintptr) uintptr { return hrENotImpl })
		notImpl4 := syscall.NewCallback(func(_, _, _, _ uintptr) uintptr { return hrENotImpl })
		notImpl5 := syscall.NewCallback(func(_, _, _, _, _ uintptr) uintptr { return hrENotImpl })
		one := syscall.NewCallback(func(_ uintptr) uintptr { return 1 })
		fakeVtbl = [12]uintptr{
			syscall.NewCallback(func(_, _, ppv uintptr) uintptr {
				*win32.FromLParam[uintptr](ppv) = 0
				return hrNoInterface
			}),
			one, one, // AddRef, Release
			syscall.NewCallback(fakeGetData),
			notImpl3, // GetDataHere
			syscall.NewCallback(func(this, fe uintptr) uintptr {
				f := win32.FromLParam[formatEtc](fe)
				if _, ok := fakeSources[this].blocks[f.cfFormat]; ok {
					return hrOK
				}
				if f.cfFormat == registerFormat(fmtFileGroup) && fakeSources[this].group != nil ||
					f.cfFormat == registerFormat(fmtFileContents) && fakeSources[this].answers {
					return hrOK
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
	})
	p, _, _ := procCoTaskMemAlloc.Call(unsafe.Sizeof(uintptr(0)))
	if p == 0 {
		t.Fatal("CoTaskMemAlloc failed")
	}
	*win32.FromLParam[uintptr](p) = uintptr(unsafe.Pointer(&fakeVtbl[0]))
	fakeSources[p] = s
	return p
}

func fakeGetData(this, pfe, pm uintptr) uintptr {
	s := fakeSources[this]
	fe := win32.FromLParam[formatEtc](pfe)
	m := win32.FromLParam[stgMedium](pm)
	*m = stgMedium{}
	block := func(data []byte) (win32.Handle, bool) {
		h, err := win32.GlobalAlloc(win32.GMEM_MOVEABLE, uintptr(max(len(data), 1)))
		if err != nil {
			return 0, false
		}
		p, err := win32.GlobalLock(h)
		if err != nil {
			return 0, false
		}
		copy(unsafe.Slice((*byte)(p), len(data)), data)
		win32.GlobalUnlock(h)
		return h, true
	}
	if mem := s.blocks[fe.cfFormat]; mem != nil {
		h, ok := block(mem)
		if !ok {
			return hrEFail
		}
		m.tymed, m.handle = tymedHGlobal, uintptr(h)
		return hrOK
	}
	switch fe.cfFormat {
	case registerFormat(fmtFileGroup):
		h, ok := block(s.group)
		if !ok {
			return hrEFail
		}
		m.tymed, m.handle = tymedHGlobal, uintptr(h)
		return hrOK
	case registerFormat(fmtFileContents):
		f, ok := s.files[int(fe.lindex)]
		if !ok || f.fail {
			return hrEFail
		}
		if fe.tymed&f.tymed == 0 {
			return hrDVEFormat
		}
		m.tymed = f.tymed
		switch f.tymed {
		case tymedHGlobal:
			h, ok := block(f.data)
			if !ok {
				return hrEFail
			}
			m.handle = uintptr(h)
		case tymedIStream:
			h, ok := block(f.data)
			if !ok {
				return hrEFail
			}
			var stream uintptr
			if hr, _, _ := procCreateStreamOnHGlobal.Call(uintptr(h), 1, uintptr(unsafe.Pointer(&stream))); int32(hr) < 0 {
				return hrEFail
			}
			// CreateStreamOnHGlobal takes the block's size, which
			// Windows may round up.
			size := []uintptr{uintptr(len(f.data))}
			if unsafe.Sizeof(uintptr(0)) == 4 {
				size = append(size, 0)
			}
			comCall(stream, 6, size...) // IStream::SetSize
			m.handle = stream
		case tymedIStorage:
			stg, ok := newStorage(f.data)
			if !ok {
				return hrEFail
			}
			m.handle = stg
		}
		return hrOK
	}
	return hrDVEFormat
}

// newStorage makes a compound file in memory with one stream, "body".
func newStorage(data []byte) (uintptr, bool) {
	var lockBytes, stg, stream uintptr
	if hr, _, _ := procCreateILockBytes.Call(0, 1, uintptr(unsafe.Pointer(&lockBytes))); int32(hr) < 0 {
		return 0, false
	}
	defer comCall(lockBytes, 2)
	const mode = stgmNewDocfile
	if hr, _, _ := procStgCreateOnILockBytes.Call(lockBytes, mode, 0, uintptr(unsafe.Pointer(&stg))); int32(hr) < 0 {
		return 0, false
	}
	name, _ := syscall.UTF16PtrFromString("body")
	// IStorage::CreateStream, IStream::Write.
	if hr := comCall(stg, 3, uintptr(unsafe.Pointer(name)), mode, 0, 0, uintptr(unsafe.Pointer(&stream))); int32(hr) < 0 {
		return 0, false
	}
	var n uint32
	comCall(stream, 4, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&n)))
	comCall(stream, 2)
	return stg, int(n) == len(data)
}

// readStorage is the "body" stream of the compound file at path.
func readStorage(path string) ([]byte, bool) {
	p, _ := syscall.UTF16PtrFromString(path)
	name, _ := syscall.UTF16PtrFromString("body")
	var stg, stream uintptr
	const readExclusive = 0x10 // STGM_READ | STGM_SHARE_EXCLUSIVE
	if hr, _, _ := procStgOpenStorage.Call(uintptr(unsafe.Pointer(p)), 0, readExclusive, 0, 0, uintptr(unsafe.Pointer(&stg))); int32(hr) < 0 {
		return nil, false
	}
	defer comCall(stg, storageRelease)
	// IStorage::OpenStream
	if hr := comCall(stg, 4, uintptr(unsafe.Pointer(name)), 0, readExclusive, 0, uintptr(unsafe.Pointer(&stream))); int32(hr) < 0 {
		return nil, false
	}
	defer comCall(stream, 2)
	return readStream(stream)
}

// dropFake drags s over the window and drops it as text/uri-list. It
// returns the types offered and the drop or leave that ended it, nil
// when the drag was never offered.
func (e *dndEnv) dropFake(s *fakeSource) (mimes []string, end *DropEvent) {
	return e.dropFakeAs(s, mimeURIList)
}

// dropFakeAs is dropFake for an app that takes the type take.
func (e *dndEnv) dropFakeAs(s *fakeSource, take string) (mimes []string, end *DropEvent) {
	var data uintptr
	var x, y int32
	e.ui(func() {
		e.ww.b.dropHelperTried = true // the shell's helper is not under test
		data = s.object(e.t)
		p := win32.ClientToScreen(e.ww.hwnd, win32.Point{X: 10, Y: 10})
		x, y = p.X, p.Y
		eff := uint32(dropEffectCopy | dropEffectMove)
		targetEnter(e.ww.drop.obj, data, 0, x, y, uintptr(unsafe.Pointer(&eff)))
	})
	for _, ev := range e.events() {
		if ev.Kind == DropEnter {
			mimes = ev.Mimes
		}
	}
	e.ui(func() {
		e.ww.acceptDrop(take)
		eff := uint32(dropEffectCopy | dropEffectMove)
		targetDrop(e.ww.drop.obj, data, 0, x, y, uintptr(unsafe.Pointer(&eff)))
		if eff&dropEffectMove != 0 {
			e.t.Error("a move was reported")
		}
	})
	for _, ev := range e.events() {
		if ev.Kind == DropDrop || ev.Kind == DropLeave {
			end = &ev
		}
	}
	return mimes, end
}

// left is what the drop folder holds.
func (e *dndEnv) left() []string {
	var names []string
	e.ui(func() {
		if root := e.ww.b.drops.root; root != "" {
			m, _ := filepath.Glob(filepath.Join(root, "*"))
			names = m
		}
	})
	return names
}

func TestWindowsDropVirtualFiles(t *testing.T) {
	e := newDnDEnv(t)
	long := strings.Repeat("s", 190) + ".msg" // a path over MAX_PATH
	g := group("a.txt", "docs/", `docs\b.bin`, `docs\sub\c.txt`, "mail.msg", "a.txt", "con.log", long)
	// a.txt's global memory is longer than the file.
	d := g[4:]
	binary.LittleEndian.PutUint32(d, fdFileSize)
	binary.LittleEndian.PutUint32(d[fileDescSizeHi+4:], 3)
	big := bytes.Repeat([]byte("0123456789abcdef"), 3*streamChunk/16+1)
	src := &fakeSource{group: g, files: map[int]fakeFile{
		0: {tymed: tymedHGlobal, data: []byte("abcJUNK")},
		2: {tymed: tymedIStream, data: big},
		3: {tymed: tymedIStream, data: []byte{}},
		4: {tymed: tymedIStorage, data: []byte("a message")},
		5: {tymed: tymedIStream, data: []byte("second a")},
		6: {tymed: tymedHGlobal, data: []byte("device name")},
		7: {tymed: tymedIStorage, data: []byte("a long subject")},
	}, blocks: map[uint16][]byte{cfHDrop: nil}} // as zip folders
	mimes, end := e.dropFake(src)
	if !slices.Contains(mimes, mimeURIList) {
		t.Fatalf("offered %q", mimes)
	}
	if end == nil || end.Kind != DropDrop || end.Mime != mimeURIList {
		t.Fatalf("dropped %+v", end)
	}
	paths := uriListPaths(string(end.Data))
	var names []string
	for _, p := range paths {
		names = append(names, filepath.Base(p))
	}
	if want := []string{"a.txt", "docs", "mail.msg", "a (2).txt", "_con.log", long}; !slices.Equal(names, want) {
		t.Fatalf("listed %q, want %q", names, want)
	}
	dir := filepath.Dir(paths[0])
	for name, want := range map[string][]byte{
		"a.txt":          []byte("abc"),
		"a (2).txt":      []byte("second a"),
		"docs/b.bin":     big,
		"docs/sub/c.txt": {},
		"_con.log":       []byte("device name"),
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		// A global block may be rounded up when no size is given.
		if err != nil || !bytes.HasPrefix(got, want) || name != "_con.log" && len(got) != len(want) {
			t.Errorf("%s: %d bytes %v, want %d", name, len(got), err, len(want))
		}
		if z, err := os.ReadFile(filepath.Join(dir, name) + ":Zone.Identifier"); err != nil {
			t.Logf("%s: no zone stream (not NTFS?): %v", name, err)
		} else if string(z) != zoneInternet {
			t.Errorf("%s: zone %q", name, z)
		}
	}
	if got, ok := readStorage(filepath.Join(dir, "mail.msg")); !ok || string(got) != "a message" {
		t.Errorf("mail.msg: %q %v", got, ok)
	}
	if fi, err := os.Stat(filepath.Join(dir, long)); err != nil || fi.Size() == 0 {
		t.Errorf("the message with a long name: %v", err)
	}
	if l := e.left(); !slices.Equal(l, []string{dir}) {
		t.Errorf("the drop folder holds %q, want only %q", l, dir)
	}

	// Closing the App removes them.
	var root string
	e.ui(func() { root = e.ww.b.drops.root })
	e.a.Close()
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("%s is left after Close: %v", root, err)
	}
}

func TestWindowsDropVirtualFailures(t *testing.T) {
	e := newDnDEnv(t)
	ok := fakeFile{tymed: tymedIStream, data: []byte("fine")}
	for _, name := range []string{`..\escape.txt`, `C:\x`, `\x`} {
		mimes, end := e.dropFake(&fakeSource{group: group("a", name), files: map[int]fakeFile{0: ok, 1: ok}})
		if len(mimes) != 0 || end != nil {
			t.Errorf("%q: offered %q, ended %+v", name, mimes, end)
		}
	}
	mimes, end := e.dropFake(&fakeSource{group: group("first", "second"), files: map[int]fakeFile{0: ok, 1: {fail: true}}})
	if len(mimes) == 0 || end == nil || end.Kind != DropLeave {
		t.Errorf("the second file fails: offered %q, ended %+v", mimes, end)
	}
	if l := e.left(); len(l) != 0 {
		t.Errorf("left behind: %q", l)
	}
	// Too large, each way the bytes can come.
	for _, tymed := range []uint32{tymedHGlobal, tymedIStream, tymedIStorage} {
		src := &fakeSource{group: group("big"), files: map[int]fakeFile{0: {tymed: tymed, data: make([]byte, 100)}}}
		var taken bool
		e.ui(func() {
			nodes, planned := planDrop(src.group)
			if !planned {
				t.Fatal("no plan")
			}
			_, taken = e.ww.b.saveDrop(src.object(t), nodes, &dropBudget{bytes: 99, reads: 10})
		})
		if l := e.left(); taken || len(l) != 0 {
			t.Errorf("tymed %d over the bound: taken %v, left %q", tymed, taken, l)
		}
	}
}

// TestWindowsDropVirtualPicture drops one picture that has no link: its
// picture types stay first, and it is a file too.
func TestWindowsDropVirtualPicture(t *testing.T) {
	e := newDnDEnv(t)
	pngData := testPNG(t)
	src := &fakeSource{group: group("p.png"), answers: true,
		files: map[int]fakeFile{0: {tymed: tymedIStream, data: pngData}}}
	mimes, end := e.dropFake(src)
	if !slices.Equal(mimes, []string{MimePNG, mimeURIList}) {
		t.Errorf("offered %q", mimes)
	}
	if end == nil || end.Kind != DropDrop {
		t.Fatalf("ended %+v", end)
	}
	if paths := uriListPaths(string(end.Data)); len(paths) != 1 {
		t.Errorf("listed %q", end.Data)
	} else if got, err := os.ReadFile(paths[0]); err != nil || !bytes.Equal(got, pngData) {
		t.Errorf("the file differs: %v", err)
	}
}

// TestWindowsDropOwnImage drops an image drag of this App on its own
// window: the file made for other apps is not offered, and goes (#119).
func TestWindowsDropOwnImage(t *testing.T) {
	e := newDnDEnv(t)
	pngData := testPNG(t)
	for _, own := range []bool{true, false} {
		var dir, path string
		e.ui(func() {
			var ok bool
			if dir, path, ok = e.ww.b.writeImage("image.png", pngData); !ok {
				return
			}
			if own {
				e.ww.b.running = &winDrag{ww: e.ww, dir: dir}
			}
		})
		if path == "" {
			t.Fatal("no file")
		}
		take, wantMimes := mimeURIList, []string{mimeURIList, MimePNG}
		if own {
			take, wantMimes = MimePNG, wantMimes[1:]
		}
		mimes, end := e.dropFakeAs(&fakeSource{blocks: map[uint16][]byte{
			cfHDrop:                buildDropFiles([]string{path}),
			registerFormat(fmtPNG): pngData,
		}}, take)
		e.ui(func() { e.ww.b.running = nil })
		_, err := os.Stat(dir)
		if !slices.Equal(mimes, wantMimes) || end == nil || end.Kind != DropDrop || end.Mime != take {
			t.Errorf("own %v: offered %q, ended %+v", own, mimes, end)
		}
		if os.IsNotExist(err) != own {
			t.Errorf("own %v: the file's folder after the drop: %v", own, err)
		}
	}
}

// TestProcessAlive: this process, one that ended, and one that ended and is
// still held open.
func TestProcessAlive(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Error("this process does not count as alive")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
	if processAlive(pid) {
		t.Error("alive after its end, while a handle to it is open")
	}
	syscall.CloseHandle(h)
	if processAlive(pid) {
		t.Error("alive after its end")
	}
}
