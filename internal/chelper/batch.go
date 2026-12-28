//go:build linux && (amd64 || arm64)

package chelper

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// MaxArgs is the largest number of arguments a call can have.
const MaxArgs = 12

// call is one C call in a batch. The machine code knows this layout.
type call struct {
	fn    Ptr    // the word that holds the function's address
	check uint64 // 1: a negative int32 result ends the batch
	load  uint64 // bit i: args[i] is the address of the value
	out   Ptr    // the word for the result
	args  [MaxArgs]uint64
}

// Func is a C function. Its address is a word in the shared memory, which
// the helper reads at the time of the call.
type Func struct {
	Name string
	word Ptr
	addr *uint64
}

// NewFunc returns a function whose address a call has yet to find; see
// [Result.Into].
func (p *Process) NewFunc(name string) (Func, error) {
	w, addr, err := p.newWord()
	return Func{name, w, addr}, err
}

// FuncAt returns the function whose address is in the 8 bytes at at, for the
// table of functions of a C++ object. at has to be in the shared memory and may
// be used as long as that memory is.
func (p *Process) FuncAt(name string, at Ptr) Func {
	return Func{name, at, (*uint64)(p.mem.at(at))}
}

// Found reports whether the function has an address.
func (f Func) Found() bool { return f.addr != nil && *f.addr != 0 }

// Batch is a list of C calls that the helper makes one after the other,
// with the memory their arguments need. The app waits once per batch, not
// per call.
//
// Mistakes such as calling a function that wasn't found are kept, and
// [Batch.Run] returns the first. One goroutine may use a Batch at a time;
// batches of one process can be used at the same time and run in turn.
type Batch struct {
	// Timeout is how long Run waits for an answer. The helper is ended
	// when it takes longer. Zero is the process's timeout.
	Timeout time.Duration

	p      *Process
	blocks []*Block
	cur    int // block in use
	off    int // first free byte in it
	calls  []call
	names  []string
	fds    []*FD
	err    error
}

// NewBatch returns an empty batch. Free it when it's no longer needed, or
// use it again after Reset.
func (p *Process) NewBatch() *Batch { return &Batch{p: p} }

// Reset forgets the calls and all memory from [New], [Slice] and String,
// so that the batch can be filled again. Descriptors that nobody took are
// closed.
func (b *Batch) Reset() {
	for _, f := range b.fds {
		f.discard()
	}
	b.cur, b.off = 0, 0
	b.calls, b.names, b.fds, b.err = b.calls[:0], b.names[:0], b.fds[:0], nil
}

// Free resets the batch and gives its memory back.
func (b *Batch) Free() {
	b.Reset()
	for _, k := range b.blocks {
		k.Free()
	}
	b.blocks = nil
}

// Held returns the bytes of shared memory that the batch keeps for its
// next use.
func (b *Batch) Held() int {
	n := 0
	for _, k := range b.blocks {
		n += len(k.Data)
	}
	return n
}

func (b *Batch) fail(err error) {
	if b.err == nil {
		b.err = err
	}
}

// alloc returns n zero bytes, aligned to 16. If there's no room it notes
// that and returns ordinary memory, so callers need no check. n is not
// larger than all of the shared memory.
func (b *Batch) alloc(n int) (Ptr, []byte) {
	n16 := (n + 15) &^ 15
	for ; b.cur < len(b.blocks); b.cur, b.off = b.cur+1, 0 {
		if k := b.blocks[b.cur]; n16 <= len(k.Data)-b.off {
			at := b.off
			b.off += n16
			d := k.Data[at : at+n : at+n]
			clear(d)
			return k.Ptr + Ptr(at), d
		}
	}
	size := unit
	if len(b.blocks) > 0 {
		size = 2 * len(b.blocks[len(b.blocks)-1].Data)
	}
	k, err := b.p.mem.alloc(max(size, (n16+unit-1)&^(unit-1)))
	if err != nil {
		b.fail(err)
		return 0, make([]byte, n)
	}
	b.blocks = append(b.blocks, k)
	b.off = n16
	return k.Ptr, k.Data[:n:n]
}

// New returns a zero T in the batch's memory, usually a C struct, and its
// address. It is good until the batch is reset. After Run it holds what
// the C function wrote. T has C's layout if its fields have the C types'
// sizes; it must hold no Go pointers.
func New[T any](b *Batch) (Ptr, *T) {
	p, s := Slice[T](b, 1)
	return p, &s[0]
}

// Slice is [New] for n values in a row. If they can't fit into the shared
// memory at all, the slice is nil and Run returns an error.
func Slice[T any](b *Batch, n int) (Ptr, []T) {
	var t T
	mustBePlain(reflect.TypeFor[T]())
	size := int(unsafe.Sizeof(t))
	if n <= 0 || size == 0 {
		if n < 0 {
			b.fail(fmt.Errorf("chelper: a slice of %d", n))
		}
		return 0, make([]T, max(n, 0))
	}
	if n > b.p.mem.size/size {
		b.fail(fmt.Errorf("%w for %d times %d bytes", ErrNoRoom, n, size))
		return 0, nil
	}
	p, d := b.alloc(n * size)
	return p, unsafe.Slice((*T)(unsafe.Pointer(&d[0])), n)
}

// Count reads a count that a C function wrote. It reads it once: the
// helper can change it at any time, so checking *n and then using *n
// proves nothing.
func Count(n *uint32, max int) (int, error) {
	c := atomic.LoadUint32(n)
	if uint64(c) > uint64(max) {
		return 0, fmt.Errorf("chelper: a count of %d, more than %d", c, max)
	}
	return int(c), nil
}

// String returns the address of s as a C string.
func (b *Batch) String(s string) Ptr {
	if strings.IndexByte(s, 0) >= 0 {
		b.fail(fmt.Errorf("chelper: %q has a zero byte", s))
	}
	p, d := Slice[byte](b, len(s)+1)
	copy(d, s)
	return p
}

// Bytes returns the address of a copy of d.
func (b *Batch) Bytes(d []byte) Ptr {
	p, c := Slice[byte](b, len(d))
	copy(c, d)
	return p
}

var plain sync.Map // reflect.Type: whether it holds no pointers

// mustBePlain panics if the garbage collector would have to look into t:
// it can't see the shared memory, and the helper can write there.
func mustBePlain(t reflect.Type) {
	ok, seen := plain.Load(t)
	if !seen {
		ok = isPlain(t)
		plain.Store(t, ok)
	}
	if !ok.(bool) {
		panic("chelper: " + t.String() + " holds Go pointers")
	}
}

func isPlain(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Array:
		return isPlain(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !isPlain(t.Field(i).Type) {
				return false
			}
		}
		return true
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int,
		reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// Result is a call's result. It can be read after Run.
type Result struct {
	b *Batch
	i int
	v *uint64
}

// Call adds a call to the batch. Arguments are integers and addresses;
// functions that take floating-point numbers can't be called. Smaller
// integers may be passed as they are, negative ones sign-extended.
func (b *Batch) Call(f Func, args ...uint64) Result {
	if !f.Found() {
		b.fail(fmt.Errorf("chelper: no C function %s", f.Name))
	}
	if len(args) > MaxArgs {
		b.fail(fmt.Errorf("chelper: %s: %d arguments", f.Name, len(args)))
		args = args[:MaxArgs]
	}
	p, v := New[uint64](b)
	c := call{fn: f.word, out: p}
	copy(c.args[:], args)
	b.calls, b.names = append(b.calls, c), append(b.names, f.Name)
	return Result{b, len(b.calls) - 1, v}
}

// Check makes a negative int32 result an error: the calls after it aren't
// made and Run returns a [*CallError]. Vulkan's errors are of that kind.
func (r Result) Check() Result {
	r.b.calls[r.i].check = 1
	return r
}

// Load makes argument i the 8 bytes at address p when the call is made,
// so a call can use what an earlier one in the same batch has made.
func (r Result) Load(i int, p Ptr) Result {
	c := &r.b.calls[r.i]
	c.args[i], c.load = uint64(p), c.load|1<<i
	return r
}

// Into makes the result the address of f, which can be called in batches
// that are filled after this one has run.
func (r Result) Into(f Func) Result {
	r.b.calls[r.i].out = f.word
	return r
}

// Ptr returns the address of the result, for Load.
func (r Result) Ptr() Ptr { return r.b.calls[r.i].out }

// Uint64 returns the result.
func (r Result) Uint64() uint64 { return *r.v }

// Int32 returns the result of a function that returns a C int.
func (r Result) Int32() int32 { return int32(*r.v) }

// CallError says which call of a batch returned an error.
type CallError struct {
	Func   string
	Result int32
}

func (e *CallError) Error() string { return fmt.Sprintf("%s returned %d", e.Func, e.Result) }

// Run makes the calls and waits until they are done. The batch is then
// empty, but its memory stays until Reset, so results can be read and more
// calls added.
//
// Any error but a [*CallError] means that no call or that not all of them
// may have been made. If it is [ErrEnded], the process is gone.
func (b *Batch) Run() error {
	n := len(b.calls)
	defer func() { b.calls, b.names = b.calls[:0], b.names[:0] }()
	if err := b.p.Err(); err != nil {
		return err
	}
	if b.err != nil || n == 0 {
		return b.err
	}
	const header = 16
	const entry = int(unsafe.Sizeof(call{}))
	at, d := Slice[byte](b, header+entry*n)
	if b.err != nil {
		return b.err
	}
	*(*uint64)(unsafe.Pointer(&d[0])) = uint64(n)
	copy(unsafe.Slice((*call)(unsafe.Pointer(&d[header])), n), b.calls)
	timeout := b.Timeout
	if timeout <= 0 {
		timeout = b.p.timeout
	}
	done, err := b.p.run(at, timeout, b.fds)
	if err != nil {
		return err
	}
	if done == uint64(n) {
		return nil
	}
	if done > uint64(n) || b.calls[done].check == 0 {
		return b.p.end(errNonsense)
	}
	r := (*uint64)(b.p.mem.at(b.calls[done].out))
	return &CallError{b.names[done], int32(*r)}
}

// at returns a pointer for an address that this package made.
func (m *memory) at(p Ptr) unsafe.Pointer { return unsafe.Pointer(&m.data[p-m.base]) }

const maxMemory = min(1<<40, math.MaxInt)
