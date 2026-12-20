package ttyin

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32                   = win32.NewDLL("kernel32.dll")
	procWaitForMultipleObjects = kernel32.Proc("WaitForMultipleObjects")
	procPeekConsoleInputW      = kernel32.Proc("PeekConsoleInputW")
	procReadConsoleInputW      = kernel32.Proc("ReadConsoleInputW")
	procGetConsoleMode         = kernel32.Proc("GetConsoleMode")
)

const (
	waitObject0 = 0
	waitFailed  = 0xFFFFFFFF
	infinite    = 0xFFFFFFFF
	keyEvent    = 0x0001
)

// inputRecord is INPUT_RECORD: an event type and a 16-byte union.
type inputRecord struct {
	eventType uint16
	_         uint16
	event     [16]byte
}

// keyDownWithChar reports whether rec is a key press that types a
// character (KEY_EVENT_RECORD: bKeyDown, wRepeatCount, wVirtualKeyCode,
// wVirtualScanCode, uChar).
func (rec *inputRecord) keyDownWithChar() bool {
	if rec.eventType != keyEvent {
		return false
	}
	down := *(*int32)(unsafe.Pointer(&rec.event[0]))
	ch := *(*uint16)(unsafe.Pointer(&rec.event[10]))
	return down != 0 && ch != 0
}

// Reader reads from a console. Read and Close may be called from
// different goroutines; Read must not be called concurrently with itself.
type Reader struct {
	f      *os.File
	h      win32.Handle
	ev     win32.Handle
	closed atomic.Bool
	mu     sync.RWMutex
}

// New returns a Reader for f, which must be a console input handle.
func New(f *os.File) (*Reader, error) {
	h := win32.Handle(f.Fd())
	var mode uint32
	if r, _, _ := procGetConsoleMode.Call(uintptr(h), uintptr(unsafe.Pointer(&mode))); r == 0 {
		return nil, ErrUnsupported
	}
	ev, err := win32.CreateEvent(true, false)
	if err != nil {
		return nil, err
	}
	return &Reader{f: f, h: h, ev: ev}, nil
}

func (r *Reader) wake() { win32.SetEvent(r.ev) }

// Read reads into p once a key that types a character is waiting. It
// returns ctx.Err() when ctx ends first and ErrClosed after Close. Other
// console records (focus, menu, buffer size, key releases) are dropped.
func (r *Reader) Read(ctx context.Context, p []byte) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for {
		if r.closed.Load() {
			return 0, ErrClosed
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		stop := context.AfterFunc(ctx, r.wake)
		hs := [2]win32.Handle{r.h, r.ev}
		w, _, err := procWaitForMultipleObjects.Call(2, uintptr(unsafe.Pointer(&hs[0])), 0, infinite)
		stop()
		switch w {
		case waitFailed:
			return 0, err
		case waitObject0 + 1:
			win32.ResetEvent(r.ev)
			continue
		}
		var recs [16]inputRecord
		var n uint32
		if ok, _, err := procPeekConsoleInputW.Call(uintptr(r.h), uintptr(unsafe.Pointer(&recs[0])), uintptr(len(recs)), uintptr(unsafe.Pointer(&n))); ok == 0 {
			return 0, err
		}
		skip := 0
		for skip < int(n) && !recs[skip].keyDownWithChar() {
			skip++
		}
		if skip < int(n) {
			if skip > 0 {
				procReadConsoleInputW.Call(uintptr(r.h), uintptr(unsafe.Pointer(&recs[0])), uintptr(skip), uintptr(unsafe.Pointer(&n)))
			}
			return r.f.Read(p)
		}
		if n > 0 {
			procReadConsoleInputW.Call(uintptr(r.h), uintptr(unsafe.Pointer(&recs[0])), uintptr(n), uintptr(unsafe.Pointer(&n)))
		}
	}
}

// Close ends a running Read with ErrClosed and frees the event. It does
// not close the console.
func (r *Reader) Close() error {
	if r.closed.Swap(true) {
		return nil
	}
	r.wake()
	r.mu.Lock()
	defer r.mu.Unlock()
	return win32.CloseHandle(r.ev)
}
