package wincom

import "sync"

// objTable holds the Go state of the live objects that NewObject made,
// by address, with their reference counts. It calls no Windows function,
// so its counting is tested everywhere.
type objTable struct {
	mu   sync.Mutex
	objs map[uintptr]*objEntry
}

type objEntry struct {
	refs  uint32
	itf   *Interface
	state any
}

// add records a new object with one reference.
func (t *objTable) add(addr uintptr, itf *Interface, state any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.objs == nil {
		t.objs = map[uintptr]*objEntry{}
	}
	t.objs[addr] = &objEntry{refs: 1, itf: itf, state: state}
}

// addRef counts a reference and returns the new count, or 0 for an
// address that is not a live object.
func (t *objTable) addRef(addr uintptr) uint32 {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.objs[addr]
	if e == nil {
		return 0
	}
	e.refs++
	return e.refs
}

// release drops a reference and returns the new count; free is true when
// it reached 0 and the object was forgotten (its memory is the caller's
// to free). A release of an unknown address returns 0, false.
func (t *objTable) release(addr uintptr) (refs uint32, free bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.objs[addr]
	if e == nil {
		return 0, false
	}
	e.refs--
	if e.refs == 0 {
		delete(t.objs, addr)
		return 0, true
	}
	return e.refs, false
}

// lookup returns the entry of a live object.
func (t *objTable) lookup(addr uintptr) *objEntry {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.objs[addr]
}

// len counts the live objects.
func (t *objTable) len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.objs)
}

// Interface is a COM interface that Go objects implement: its IID and the
// methods after IUnknown's three, in vtable order. Each method is a Go
// function that syscall.NewCallback accepts, taking the object's address
// first: func(this uintptr, args ...uintptr) uintptr, returning an
// HRESULT. Declare an Interface once, as a package-level variable: its
// vtable is made at first use and kept for the life of the process,
// because Windows allows only about 2000 callbacks in a process.
type Interface struct {
	IID     GUID
	Methods []any
	// NotAgile leaves IAgileObject out of what the objects answer, for
	// methods that must run in the apartment that made the object, so COM
	// does not call them from another.
	NotAgile bool

	once sync.Once
	vtbl []uintptr
	err  error
}
