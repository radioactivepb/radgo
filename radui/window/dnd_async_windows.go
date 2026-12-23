//go:build windows

package window

import (
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Files that a source has yet to fetch (#241). A mail from the new Outlook,
// or a page's element with a DownloadURL in a Chromium browser, offers
// CF_HDROP, but GetData gives it only between StartOperation and
// EndOperation of the source's IDataObjectAsyncCapability, and returns
// when the download is done. The UI thread, and with it the app, can't
// wait that long, so a thread of its own asks, and the app gets its
// DropDrop (or DropLeave) when the files are there. Until then the app
// knows of a drag over the window that was let go (DropEvent.Released).
//
// The source has to be asked before Drop returns: the drag ends for it
// then, and the new Outlook has no file to give after that. A browser that
// was asked in time runs the download inside its drag, which so ends only
// when the file is there. The price is that a source that answers no other
// calls while it downloads holds the UI thread, as OLE lets go of the data
// object after Drop, a call to the source; Chromium answers them.

var (
	procMarshalToStream     = ole32DnD.Proc("CoMarshalInterThreadInterfaceInStream")
	procUnmarshalFromStream = ole32DnD.Proc("CoGetInterfaceAndReleaseStream")
	procCoWait              = ole32DnD.Proc("CoWaitForMultipleHandles")
	procReleaseMarshal      = ole32DnD.Proc("CoReleaseMarshalData")

	iidIAsyncCapability = comGUID{0x3D8B0590, 0xF691, 0x11D2, [8]byte{0x8E, 0xA9, 0x00, 0x60, 0x97, 0xDF, 0x5B, 0xD4}}
)

// IDataObjectAsyncCapability's methods.
const (
	asyncGetAsyncMode   = 4
	asyncStartOperation = 5
	asyncEndOperation   = 7
)

const hrFail = 0x80004005 // E_FAIL

// lateDropHold is how long a drop that waits for its files keeps other
// drags off its window. After that a new drag takes its place, so a
// download that never ends does not end drops for good.
const lateDropHold = 30 * time.Second

// lateDrop is a drop whose files the source is still fetching.
type lateDrop struct {
	since time.Time
	// list and ok are what is dropped: at first what else the source
	// had (a link), then the files. The UI thread reads them once done
	// is set.
	list []byte
	ok   bool
	// asked is set as the source is asked for the files.
	asked, done atomic.Bool
}

// queryInterface asks obj for iid; 0 if it has none.
func queryInterface(obj uintptr, iid *comGUID) uintptr {
	out := new(uintptr)
	if hr := comCall(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(out))); int32(hr) < 0 {
		return 0
	}
	return *out
}

// fetchLate starts to fetch the files of a dropped data object that offers
// CF_HDROP and did not give it, and reports false when the source is not
// an asynchronous one. effect is what the source is told was done with
// them; list and ok are what to drop if they don't come. UI thread, inside
// Drop.
func (t *dropTarget) fetchLate(data uintptr, effect uint32, list []byte, ok bool) bool {
	if !dataHas(data, cfHDrop) || procMarshalToStream.Find() != nil || procUnmarshalFromStream.Find() != nil {
		return false
	}
	async := queryInterface(data, &iidIAsyncCapability)
	if async == 0 {
		return false
	}
	stream := startFetch(data, async)
	// Before the source is asked: until it answers, it may take no other
	// call, and this one waits for it.
	comCall(async, dataObjRelease)
	if stream == 0 {
		return false
	}
	l := &lateDrop{since: time.Now(), list: list, ok: ok}
	t.late = l
	msgWin := t.ww.b.msgWin
	go func() {
		if files, ok := fetchFiles(stream, effect, &l.asked); ok {
			l.list, l.ok = files, true
		}
		l.done.Store(true)
		_ = win32.PostMessage(msgWin, msgLateDrop, 0, 0) // fails once the App is closed
	}()
	l.waitAsked()
	return true
}

// How long Drop waits for the thread to ask the source, and then for the
// question to reach it. The files often come within the second.
const (
	lateDropAsk   = 2 * time.Second
	lateDropReach = 500 * time.Millisecond
)

// waitAsked waits until the source has been asked for its files, or has
// given them. Nothing says when a call has reached another process, so it
// allows some time for that. COM calls to this thread are answered
// meanwhile. UI thread.
func (l *lateDrop) waitAsked() {
	never, err := win32.CreateEvent(true, false)
	if err == nil {
		defer win32.CloseHandle(never)
	}
	index := new(uint32)
	pause := func() {
		const ms = 5
		if err != nil || procCoWait.Find() != nil {
			time.Sleep(ms * time.Millisecond)
			return
		}
		procCoWait.Call(0, ms, 1, uintptr(unsafe.Pointer(&never)), uintptr(unsafe.Pointer(index)))
	}
	wait := func(limit time.Duration, until *atomic.Bool) {
		for end := time.Now().Add(limit); !until.Load() && !l.done.Load() && time.Now().Before(end); {
			pause()
		}
	}
	wait(lateDropAsk, &l.asked)
	wait(lateDropReach, &l.done)
}

// startFetch starts the operation of a data object whose
// IDataObjectAsyncCapability is async and returns the data object marshaled
// for another thread, or 0 when the source is not in asynchronous mode.
func startFetch(data, async uintptr) uintptr {
	mode := new(int32) // BOOL; Chromium's true is -1
	if hr := comCall(async, asyncGetAsyncMode, uintptr(unsafe.Pointer(mode))); int32(hr) < 0 || *mode == 0 {
		return 0
	}
	stream := new(uintptr)
	if hr, _, _ := procMarshalToStream.Call(uintptr(unsafe.Pointer(&iidIDataObject)), data, uintptr(unsafe.Pointer(stream))); int32(hr) < 0 || *stream == 0 {
		return 0
	}
	if hr := comCall(async, asyncStartOperation, 0); int32(hr) < 0 {
		procReleaseMarshal.Call(*stream)
		comCall(*stream, dataObjRelease)
		return 0
	}
	return *stream
}

// fetchFiles gets CF_HDROP from the data object marshaled into stream, as
// a text/uri-list, and ends the source's operation. It sets asked just
// before it asks, and takes as long as the source does. Not on the UI
// thread.
func fetchFiles(stream uintptr, effect uint32, asked *atomic.Bool) ([]byte, bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if comInit() {
		defer comUninit()
	}
	// Without an apartment of ours the thread may still be in another
	// (code of the app's that ran on it before); if it is in none this
	// fails, and lets go of the stream all the same.
	data := new(uintptr)
	if hr, _, _ := procUnmarshalFromStream.Call(stream, uintptr(unsafe.Pointer(&iidIDataObject)), uintptr(unsafe.Pointer(data))); int32(hr) < 0 || *data == 0 {
		return nil, false
	}
	defer comCall(*data, dataObjRelease)
	asked.Store(true)
	list, ok := readFiles(*data)
	if async := queryInterface(*data, &iidIAsyncCapability); async != 0 {
		hr := uintptr(hrOK)
		if !ok {
			hr, effect = hrFail, dropEffectNone
		}
		comCall(async, asyncEndOperation, hr, 0, uintptr(effect))
		comCall(async, dataObjRelease)
	}
	return list, ok
}

// readFiles is the text/uri-list of a data object's files on disk.
func readFiles(data uintptr) ([]byte, bool) {
	return readMedium(data, hglobalFormat(cfHDrop), func(mem []byte) ([]byte, bool) {
		return decodeFormat(winFmt{id: cfHDrop}, mem, ansiString)
	})
}

// lateDropsDone gives the app the drops whose files have come. UI thread.
func (b *winBackend) lateDropsDone() {
	for _, ww := range b.windows {
		t := ww.drop
		if t == nil || t.late == nil || !t.late.done.Load() {
			continue
		}
		l := t.late
		t.late = nil
		ev := DropEvent{Window: ww.w, Kind: DropLeave, X: t.x, Y: t.y}
		if l.ok {
			ev.Kind, ev.Mime, ev.Data = DropDrop, mimeURIList, l.list
		}
		b.app.push(ev)
	}
}

// busy reports whether a drop still waiting for its files keeps a new drag
// off the window. One that has waited too long is given up for it.
func (t *dropTarget) busy() bool {
	if t.late == nil {
		return false
	}
	if time.Since(t.late.since) < lateDropHold {
		return true
	}
	t.late = nil
	t.ww.b.app.push(DropEvent{Window: t.ww.w, Kind: DropLeave, X: t.x, Y: t.y})
	return false
}
