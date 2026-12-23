package ttyin

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	kernel32                    = win32.NewDLL("kernel32.dll")
	procWaitForMultipleObjects  = kernel32.Proc("WaitForMultipleObjects")
	procPeekConsoleInputW       = kernel32.Proc("PeekConsoleInputW")
	procReadConsoleInputW       = kernel32.Proc("ReadConsoleInputW")
	procGetConsoleMode          = kernel32.Proc("GetConsoleMode")
	procReadConsoleW            = kernel32.Proc("ReadConsoleW")
	procFlushConsoleInputBuffer = kernel32.Proc("FlushConsoleInputBuffer")
)

const (
	waitObject0 = 0
	waitFailed  = 0xFFFFFFFF
	infinite    = 0xFFFFFFFF
	keyEvent    = 0x0001
	vkMenu      = 0x12 // VK_MENU, the Alt key
)

// inputRecord is INPUT_RECORD: an event type and a 16-byte union.
type inputRecord struct {
	eventType uint16
	_         uint16
	event     [16]byte
}

// keyDownWithChar reports whether rec is a key event that types a
// character (KEY_EVENT_RECORD: bKeyDown, wRepeatCount, wVirtualKeyCode,
// wVirtualScanCode, uChar): a key press, or the release of Alt that
// carries an Alt+Numpad character.
func (rec *inputRecord) keyDownWithChar() bool {
	if rec.eventType != keyEvent {
		return false
	}
	down := *(*int32)(unsafe.Pointer(&rec.event[0]))
	vk := *(*uint16)(unsafe.Pointer(&rec.event[6]))
	ch := *(*uint16)(unsafe.Pointer(&rec.event[10]))
	return ch != 0 && (down != 0 || vk == vkMenu)
}

// Reader reads from a console. Read and Close may be called from
// different goroutines; Read must not be called concurrently with itself.
type Reader struct {
	f      *os.File
	h      win32.Handle
	ev     win32.Handle
	closed atomic.Bool
	mu     sync.RWMutex
	left   []byte // UTF-8 read from the console that did not fit in p
	hi     uint16 // a high surrogate waiting for its pair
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

// wake is run by context.AfterFunc, possibly after Read returned: it
// signals only while the event is open.
func (r *Reader) wake() {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.closed.Load() {
		win32.SetEvent(r.ev)
	}
}

// readConsole reads characters with ReadConsoleW itself: os.File.Read
// would keep bytes that do not fit in p where the next wait cannot see
// them, and would turn Ctrl+Z into end of file.
func (r *Reader) readConsole(p []byte) (int, error) {
	for {
		if len(r.left) > 0 {
			n := copy(p, r.left)
			r.left = r.left[n:]
			return n, nil
		}
		var buf [512]uint16
		var n uint32
		if ok, _, err := procReadConsoleW.Call(uintptr(r.h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)), 0); ok == 0 {
			return 0, err
		}
		u := buf[:n]
		if r.hi != 0 {
			u = append([]uint16{r.hi}, u...)
			r.hi = 0
		}
		if k := len(u); k > 0 && u[k-1] >= 0xD800 && u[k-1] < 0xDC00 {
			r.hi, u = u[k-1], u[:k-1]
		}
		r.left = []byte(string(utf16.Decode(u)))
		if n == 0 {
			return 0, nil
		}
	}
}

// Read reads into p once a key that types a character is waiting. It
// returns ctx.Err() when ctx ends first and ErrClosed after Close. Other
// console records (focus, menu, buffer size, key releases) are dropped.
func (r *Reader) Read(ctx context.Context, p []byte) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.left) > 0 && !r.closed.Load() {
		return r.readConsole(p)
	}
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
			if n, err := r.readConsole(p); n > 0 || err != nil {
				return n, err
			}
			continue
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
	win32.SetEvent(r.ev)
	r.mu.Lock()
	defer r.mu.Unlock()
	return win32.CloseHandle(r.ev)
}

// Discard drops input that the console has received and Read has not
// returned. Do not call it while a Read runs.
func (r *Reader) Discard() {
	if r.closed.Load() {
		return
	}
	r.left, r.hi = nil, 0
	procFlushConsoleInputBuffer.Call(uintptr(r.h))
}
