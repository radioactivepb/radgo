//go:build windows

package window

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Writing a drop's virtual files to disk (winfiles.go). All of it runs on
// the UI thread inside IDropTarget::Drop, as OLE requires.

var procStgCreateDocfile = ole32DnD.Proc("StgCreateDocfile")

// STGM flags (objbase.h): a new compound file, ours alone.
const stgmNewDocfile = 0x1000 /* CREATE */ | 0x2 /* READWRITE */ | 0x10 /* SHARE_EXCLUSIVE */

var errNoContents = errors.New("window: the source gave no file contents")

// saveDrop writes the virtual files of a data object to a new folder of
// the drop folder and returns the text/uri-list of the top-level ones, or
// false, with nothing left behind, when any of them fails.
func (b *winBackend) saveDrop(data uintptr, nodes []dropNode, budget *dropBudget) ([]byte, bool) {
	if b.closed {
		return nil, false
	}
	dir, err := b.drops.next()
	if err != nil {
		return nil, false
	}
	top, err := writeDrop(dir, nodes, func(root *os.Root, n dropNode) error {
		return writeContents(data, dir, root, n, budget)
	})
	if err != nil {
		return nil, false
	}
	if b.closed { // the app closed while the source was being read
		b.drops.remove()
		return nil, false
	}
	list, ok := dropFilesURIList(top)
	return []byte(list), ok
}

// getContents asks for one virtual file's bytes, in any of the three
// ways, and then in each by itself, which some sources need.
func getContents(data uintptr, index int) (*stgMedium, bool) {
	for _, tymed := range []uint32{tymedHGlobal | tymedIStream | tymedIStorage, tymedIStream, tymedIStorage, tymedHGlobal} {
		fe := contentsFormat()
		fe.lindex, fe.tymed = int32(index), tymed
		m := new(stgMedium)
		if hr := comCall(data, dataObjGetData, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(m))); int32(hr) >= 0 {
			return m, true
		}
	}
	return nil, false
}

// writeContents writes the file of node n, a new file at n.path in root,
// which is the folder dir, and marks it as from the Internet.
func writeContents(data uintptr, dir string, root *os.Root, n dropNode, budget *dropBudget) error {
	m, ok := getContents(data, n.index)
	if !ok {
		return errNoContents
	}
	defer procReleaseStgMedium.Call(uintptr(unsafe.Pointer(m)))
	if m.handle == 0 {
		return errNoContents
	}
	path := filepath.Join(dir, n.path)
	var err error
	switch m.tymed {
	case tymedHGlobal:
		err = writeGlobal(root, n, win32.Handle(m.handle), budget)
	case tymedIStream:
		err = writeStream(root, n.path, m.handle, budget)
	case tymedIStorage:
		err = writeStorage(path, dir+".tmp", m.handle, budget)
	default:
		err = errNoContents
	}
	if err == nil {
		// So that Windows and Office still warn about an attachment. Best
		// effort: only NTFS has streams.
		_ = os.WriteFile(path+":Zone.Identifier", []byte(zoneInternet), 0o600)
	}
	return err
}

const newFile = os.O_WRONLY | os.O_CREATE | os.O_EXCL

func writeGlobal(root *os.Root, n dropNode, h win32.Handle, budget *dropBudget) (err error) {
	size := uint64(win32.GlobalSize(h))
	// The block may be longer than the file.
	if n.size >= 0 {
		size = min(size, uint64(n.size))
	}
	if size > uint64(budget.bytes) {
		return errVirtualBounds
	}
	budget.bytes -= int64(size)
	f, err := root.OpenFile(n.path, newFile, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if size == 0 {
		return nil // an empty block cannot be locked
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		return err
	}
	defer win32.GlobalUnlock(h)
	_, err = f.Write(unsafe.Slice((*byte)(p), int(size)))
	return err
}

// seekStart puts a stream back at its start: a data object may hand out
// one stream to every reader, wherever the last one left it.
func seekStart(stream uintptr) {
	// Seek's 64-bit offset (0) goes by value: two stack words on 386, one
	// register elsewhere.
	if unsafe.Sizeof(uintptr(0)) == 4 {
		comCall(stream, streamSeek, 0, 0, streamSeekSet, 0)
	} else {
		comCall(stream, streamSeek, 0, streamSeekSet, 0)
	}
}

// readChunk is one IStream::Read into buf. end is S_FALSE.
func readChunk(stream uintptr, buf []byte) (int, bool, error) {
	var n uint32
	hr := comCall(stream, streamRead, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)))
	if int32(hr) < 0 {
		return 0, false, syscall.Errno(hr)
	}
	if n > uint32(len(buf)) {
		return 0, false, errVirtualBounds
	}
	return int(n), hr != hrOK, nil
}

func writeStream(root *os.Root, name string, stream uintptr, budget *dropBudget) (err error) {
	f, err := root.OpenFile(name, newFile, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	seekStart(stream)
	return budget.copyStream(f, func(buf []byte) (int, bool, error) { return readChunk(stream, buf) })
}

// writeStorage saves a storage (an Outlook message, .msg) as a compound
// file. The storage's own CopyTo writes it, so its size counts against the
// bounds only afterwards; a compound file of this kind cannot pass 2 GiB.
// It is written at tmp first, a short path, since OLE may refuse one over
// MAX_PATH, which a long subject makes.
func writeStorage(path, tmp string, storage uintptr, budget *dropBudget) error {
	// The rename would replace a file, as when NTFS takes two names for
	// one.
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return fs.ErrExist
	}
	name, err := syscall.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	if err := procStgCreateDocfile.Find(); err != nil {
		return err
	}
	defer os.Remove(tmp) // when it was not renamed
	out := new(uintptr)
	if hr, _, _ := procStgCreateDocfile.Call(uintptr(unsafe.Pointer(name)), stgmNewDocfile, 0, uintptr(unsafe.Pointer(out))); int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	hr := comCall(storage, storageCopyTo, 0, 0, 0, *out)
	if int32(hr) >= 0 {
		hr = comCall(*out, storageCommit, 0)
	}
	comCall(*out, storageRelease)
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	fi, err := os.Stat(tmp)
	if err != nil {
		return err
	}
	if err := budget.take(fi.Size()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// processAlive reports whether process pid runs, also when it is another
// user's and tells nothing.
func processAlive(pid int) bool {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, syscall.Errno(win32.ERROR_INVALID_PARAMETER)) // no such process
	}
	defer syscall.CloseHandle(h)
	// One that has ended can still be opened while others hold it.
	r, err := syscall.WaitForSingleObject(h, 0)
	return err != nil || r != syscall.WAIT_OBJECT_0
}
