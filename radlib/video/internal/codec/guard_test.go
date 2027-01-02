//go:build linux && (amd64 || arm64) && !purego

package codec

import (
	"fmt"
	"math/bits"
	"math/rand"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Guard pages: every buffer ends at a page that can't be accessed, or starts
// after one, and the rest of its mapping holds canaries.

const (
	guardPages = 48
	canary     = 0xa5c3
)

type mapping struct {
	mem  []uint16 // between the two guard pages
	used []uint16 // what the kernel may touch
	from int
}

var pristine []uint16

func newMapping() *mapping {
	page := syscall.Getpagesize()
	b, err := syscall.Mmap(-1, 0, (guardPages+2)*page, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		panic(err)
	}
	for _, g := range [][]byte{b[:page], b[(guardPages+1)*page:]} {
		if err := syscall.Mprotect(g, syscall.PROT_NONE); err != nil {
			panic(err)
		}
	}
	n := guardPages * page / 2
	if pristine == nil {
		pristine = make([]uint16, n)
		for i := range pristine {
			pristine[i] = canary
		}
	}
	return &mapping{mem: unsafe.Slice((*uint16)(unsafe.Pointer(&b[page])), n)}
}

// place puts s at the start of the mapping, or margin samples before its end.
func (m *mapping) place(s []uint16, atEnd bool, margin int) []uint16 {
	copy(m.mem, pristine)
	m.from = 0
	if atEnd {
		m.from = len(m.mem) - len(s) - margin
	}
	m.used = m.mem[m.from : m.from+len(s) : m.from+len(s)]
	copy(m.used, s)
	return m.used
}

// intact reports whether all canaries are there.
func (m *mapping) intact() bool {
	return slices.Equal(m.mem[:m.from], pristine[:m.from]) &&
		slices.Equal(m.mem[m.from+len(m.used):], pristine[:len(m.mem)-m.from-len(m.used)])
}

var maps = sync.OnceValue(func() (m [5]*mapping) {
	for i := range m {
		m[i] = newMapping()
	}
	return
})

// faults runs f and returns the fault it ends with, nil if none.
func faults(f func()) (fault any) {
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(interface{ Addr() uintptr }); ok {
				fault = fmt.Sprintf("fault at %#x: %v", e.Addr(), r)
				return
			}
			panic(r)
		}
	}()
	f()
	return nil
}

// kernelCase is a call of a kernel: its buffers with exactly the samples that
// the Go version touches. The first is the destination.
type kernelCase struct {
	name string
	bufs [][]uint16
	asm  func(b [][]uint16)
	gen  func(b [][]uint16)
}

// run calls the kernel on guarded buffers. margin is how many samples follow
// the sources (and dstMargin the destination) before the guard page.
func (c *kernelCase) run(atEnd bool, dstMargin, margin int) error {
	want := make([][]uint16, len(c.bufs))
	for i, b := range c.bufs {
		want[i] = slices.Clone(b)
	}
	c.gen(want)
	m := maps()
	got := make([][]uint16, len(c.bufs))
	for i, b := range c.bufs {
		k := margin
		if i == 0 {
			k = dstMargin
		}
		got[i] = m[i].place(b, atEnd, k)
	}
	if f := faults(func() { c.asm(got) }); f != nil {
		return fmt.Errorf("%s, at end %v, margins %d %d: %v", c.name, atEnd, dstMargin, margin, f)
	}
	for i := range got {
		if !m[i].intact() {
			return fmt.Errorf("%s, at end %v: canary of buffer %d changed", c.name, atEnd, i)
		}
		if !slices.Equal(got[i], want[i]) {
			return fmt.Errorf("%s, at end %v: buffer %d differs from the Go version", c.name, atEnd, i)
		}
	}
	return nil
}

// check runs a case at both ends with the margin that callers promise, and
// returns the smallest margin of the sources that does not fault.
func (c *kernelCase) check(t testing.TB) int {
	for _, err := range []error{c.run(false, 0, 0), c.run(true, 0, ReadMargin)} {
		if err != nil {
			t.Error(err)
			return -1
		}
	}
	for k := 0; ; k++ {
		if c.run(true, 0, k) == nil {
			return k
		}
	}
}

func noise(r *rand.Rand, n, lo, hi int) []uint16 {
	s := make([]uint16, n)
	for i := range s {
		switch v := r.Uint32(); v & 7 {
		case 0:
			s[i] = uint16(lo)
		case 1:
			s[i] = uint16(hi)
		default:
			s[i] = uint16(lo + int(v>>3)%(hi-lo+1))
		}
	}
	return s
}

func filterCase(r *rand.Rand, vertical bool, w, h, ds, ss int) *kernelCase {
	bd := 8 + 2*r.Intn(3)
	f := randomTaps(r)
	rnd, shift, lo, hi := int32(64), uint(7), int32(0), int32(1)<<bd-1
	if r.Intn(2) == 0 {
		rnd, shift, lo, hi = 4-prepBias<<3, 3, -1<<15, 1<<15-1
	}
	c := &kernelCase{name: fmt.Sprintf("FilterH %dx%d ds %d ss %d", w, h, ds, ss)}
	n := (h-1)*ss + w + 7
	if vertical {
		c.name = fmt.Sprintf("FilterV %dx%d ds %d ss %d", w, h, ds, ss)
		n = (h+6)*ss + w
	}
	c.bufs = [][]uint16{noise(r, (h-1)*ds+w, 0, 4095), noise(r, n, 0, 1<<bd-1)}
	c.asm = func(b [][]uint16) { FilterH(b[0], ds, b[1], ss, w, h, f, rnd, shift, lo, hi) }
	c.gen = func(b [][]uint16) { filterHGo(b[0], ds, b[1], ss, w, h, f, rnd, shift, lo, hi) }
	if vertical {
		c.asm = func(b [][]uint16) { FilterV(b[0], ds, b[1], ss, w, h, f, rnd, shift, lo, hi) }
		c.gen = func(b [][]uint16) { filterVGo(b[0], ds, b[1], ss, w, h, f, rnd, shift, lo, hi) }
	}
	return c
}

func weighCase(r *rand.Rand, w, h, ds, as, bs int, inPlace bool) *kernelCase {
	bd := 8 + 2*r.Intn(3)
	hi := int32(1)<<bd - 1
	w0, w1, rnd, shift := int32(1), int32(1), int32(1), uint(1)
	lo, top := 0, int(hi)
	if !inPlace {
		lo, top = -1<<14, 1<<14
		w0 = int32(r.Intn(17))
		w1, shift = 16-w0, 8
		rnd = 1<<(shift-1) + 16*prepBias
	}
	c := &kernelCase{name: fmt.Sprintf("Weigh %dx%d ds %d as %d bs %d in place %v", w, h, ds, as, bs, inPlace)}
	c.bufs = [][]uint16{noise(r, (h-1)*ds+w, 0, top), noise(r, (h-1)*as+w, lo, top), noise(r, (h-1)*bs+w, lo, top)}
	arg := func(b [][]uint16) ([]uint16, int) {
		if inPlace { // as VP9 does
			return b[0], ds
		}
		return b[1], as
	}
	c.asm = func(b [][]uint16) { a, as := arg(b); Weigh(b[0], ds, a, as, b[2], bs, w, h, w0, w1, rnd, shift, hi) }
	c.gen = func(b [][]uint16) { a, as := arg(b); weighGo(b[0], ds, a, as, b[2], bs, w, h, w0, w1, rnd, shift, hi) }
	return c
}

func blendCase(r *rand.Rand, w, h, ds, as, bs, ms int, inPlace bool) *kernelCase {
	bd := 8 + 2*r.Intn(3)
	hi := int32(1)<<bd - 1
	lo, top, rnd, shift := 0, int(hi), int32(32), uint(6)
	if !inPlace {
		lo, top, rnd, shift = -1<<14, 1<<14, 512+64*prepBias, 10
	}
	c := &kernelCase{name: fmt.Sprintf("Blend %dx%d ds %d as %d bs %d ms %d in place %v", w, h, ds, as, bs, ms, inPlace)}
	c.bufs = [][]uint16{noise(r, (h-1)*ds+w, 0, top), noise(r, (h-1)*as+w, lo, top), noise(r, (h-1)*bs+w, lo, top), noise(r, (h-1)*ms+w, 0, 64)}
	arg := func(b [][]uint16) ([]uint16, int) {
		if inPlace { // as AV1 does for inter-intra blocks
			return b[0], ds
		}
		return b[1], as
	}
	c.asm = func(b [][]uint16) { a, as := arg(b); Blend(b[0], ds, a, as, b[2], bs, b[3], ms, w, h, rnd, shift, hi) }
	c.gen = func(b [][]uint16) {
		a, as := arg(b)
		blendGo(b[0], ds, a, as, b[2], bs, b[3], ms, w, h, rnd, shift, hi)
	}
	return c
}

// The offsets of cdefDirections of the AV1 decoder.
var cdefSteps = [8][2][2]int{
	{{-1, 1}, {-2, 2}}, {{0, 1}, {-1, 2}}, {{0, 1}, {0, 2}}, {{0, 1}, {1, 2}},
	{{1, 1}, {2, 2}}, {{1, 0}, {2, 1}}, {{1, 0}, {2, 0}}, {{1, 0}, {2, -1}},
}

func cdefCase(r *rand.Rand, w, h, ds, ss, dir int) *kernelCase {
	depth := uint(r.Intn(3)) * 2
	lo := r.Intn(200) << depth
	src := noise(r, (h+3)*ss+w+4, lo, min(lo+1+r.Intn(256)<<depth, 256<<depth-1))
	sides := r.Intn(16) * r.Intn(2)
	for j := range src {
		x, y := j%ss, j/ss
		if sides&1 != 0 && x < 2 || sides&2 != 0 && x >= w+2 || sides&4 != 0 && y < 2 || sides&8 != 0 && y >= h+2 {
			src[j] = CdefOutside
		}
	}
	pri, sec := r.Intn(16)<<depth, []int{0, 1, 2, 4}[r.Intn(4)]<<depth
	damping := 2 + r.Intn(5) + int(depth)
	k := r.Intn(2)
	p := CdefParams{
		Pri: int16(pri), Sec: int16(sec),
		PriShift: int16(max(0, damping-bits.Len(uint(pri))+1)), SecShift: int16(max(0, damping-bits.Len(uint(sec))+1)),
		PriTap0: int16(4 - k), PriTap1: int16(2 + k),
	}
	for i, d := range [3]int{dir, (dir + 2) & 7, (dir + 6) & 7} {
		for k := range 2 {
			p.Off[2*i+k] = int32(cdefSteps[d][k][0]*ss + cdefSteps[d][k][1])
		}
	}
	return &kernelCase{
		name: fmt.Sprintf("Cdef %dx%d ds %d ss %d dir %d %+v", w, h, ds, ss, dir, p),
		bufs: [][]uint16{noise(r, (h-1)*ds+w, 0, 4095), src},
		asm:  func(b [][]uint16) { Cdef(b[0], ds, b[1], 2*ss+2, ss, w, h, &p) },
		gen:  func(b [][]uint16) { cdefGo(b[0], ds, b[1], 2*ss+2, ss, w, h, &p) },
	}
}

func warpCase(r *rand.Rand, filters *[WarpFilterCount][8]int16, ds, ss int) *kernelCase {
	p, hi := warpParams(r, filters)
	return &kernelCase{
		name: fmt.Sprintf("Warp ds %d ss %d %+v", ds, ss, p),
		bufs: [][]uint16{noise(r, 7*ds+8, 0, 4095), noise(r, 14*ss+15, 0, hi)},
		asm:  func(b [][]uint16) { Warp(b[0], ds, b[1], ss, &p) },
		gen:  func(b [][]uint16) { warpGo(b[0], ds, b[1], ss, &p) },
	}
}

func deblockCase(r *rand.Rand, vertical bool, size, stride int) *kernelCase {
	bd := 8 + 2*r.Intn(3)
	if size == 6 {
		bd = 8
	}
	sharpness, level := r.Intn(8), 1+r.Intn(63)
	limit := max(1, level>>(sharpness/4))
	l := NewDeblockLimits(limit, 2*(level+2)+limit, level>>4, bd)
	hi, up := 1<<bd-1, 1<<(bd-8)
	base, step := r.Intn(hi+1), (r.Intn(2*level+4)-level-2)*up
	rough := []int{1, up, 2*up + 1, 3 * up, 8 * up, 40 * up}[r.Intn(6)]
	reach := max(4, size/2)
	pos, n := reach*stride, (2*reach-1)*stride+8
	if vertical {
		if size == 14 { // turned in two halves of 8
			reach = 8
		}
		pos, n = reach, 7*stride+2*reach
	}
	pix := make([]uint16, n)
	for i := range pix {
		v := base + r.Intn(rough)
		if vertical && i%stride >= reach || !vertical && i >= pos {
			v += step
		}
		pix[i] = uint16(max(0, min(hi, v)))
	}
	c := &kernelCase{name: fmt.Sprintf("DeblockH size %d stride %d", size, stride), bufs: [][]uint16{pix}}
	c.asm = func(b [][]uint16) { DeblockH(b[0], pos, stride, size, &l) }
	c.gen = func(b [][]uint16) { deblockGo(b[0], pos, stride, 1, size, 8, &l) }
	if vertical {
		c.name = fmt.Sprintf("DeblockV size %d stride %d", size, stride)
		c.asm = func(b [][]uint16) { DeblockV(b[0], pos, stride, size, &l) }
		c.gen = func(b [][]uint16) { deblockGo(b[0], pos, 1, stride, size, 8, &l) }
	}
	return c
}

// residualCase is one of the ends of an inverse transform.
func residualCase(r *rand.Rand, kind, n, stride int) *kernelCase {
	res := make([]int32, n*n)
	for i := range res {
		res[i] = int32(r.Intn(1<<14) - 1<<13)
	}
	dst := noise(r, (n-1)*stride+n, 0, 255)
	c := &kernelCase{name: fmt.Sprintf("residual %d of %d, stride %d", kind, n, stride)}
	switch kind {
	case 0: // AddSamples
		c.asm = func(b [][]uint16) { AddSamples(b[0], stride, res, n, 5, 255) }
		c.gen = func(b [][]uint16) {
			for i, v := range res {
				p := &b[0][i/n*stride+i%n]
				*p = uint16(max(0, min(255, int32(*p)+(v+16)>>5)))
			}
		}
	case 1: // VP8Residual, which has its own test for what it writes
		coefs := new([16]int16)
		c.asm = func(b [][]uint16) { VP8Residual(b[0], stride, coefs) }
		c.gen = func(b [][]uint16) {}
	default: // PutBytes and AddBytes
		dst = noise(r, (7*stride+8)/2, 0, 1<<16-1)
		c.asm = func(b [][]uint16) {
			if kind == 2 {
				PutBytes(AsBytes(b[0]), stride, (*[64]int32)(res))
			} else {
				AddBytes(AsBytes(b[0]), stride, (*[64]int32)(res))
			}
		}
		c.gen = func(b [][]uint16) {
			for i, v := range res {
				p := &AsBytes(b[0])[i/8*stride+i%8]
				if kind == 3 {
					v += int32(*p)
				}
				*p = uint8(max(0, min(255, v)))
			}
		}
	}
	c.bufs = [][]uint16{dst}
	return c
}

func TestGuardResidual(t *testing.T) {
	if !HaveTransforms {
		t.Skip("no vector code on this processor")
	}
	r := rand.New(rand.NewSource(1))
	for i := range 4000 {
		kind, n := i&3, 4<<(i>>2&3)
		stride := n + r.Intn(20)
		switch kind {
		case 1:
			n, stride = 4, 4+r.Intn(20)
		case 2, 3:
			n, stride = 8, 8+2*r.Intn(20)
		}
		c := residualCase(r, kind, n, stride)
		for _, end := range []bool{false, true} {
			if err := c.run(end, 0, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func packCase(r *rand.Rand, n int) *kernelCase {
	// The destination has bytes: n of them, at the end or the start.
	return &kernelCase{
		name: fmt.Sprintf("PackBytes %d", n),
		bufs: [][]uint16{noise(r, (n+1)/2, 0, 4095), noise(r, n, 0, 255)},
		asm:  func(b [][]uint16) { d := AsBytes(b[0]); PackBytes(d[len(d)-n:], b[1]) },
		gen:  func(b [][]uint16) { d := AsBytes(b[0]); packBytesGo(d[len(d)-n:], b[1]) },
	}
}

type worst map[string]int

func (m worst) add(t *testing.T, name string, c *kernelCase) {
	m[name] = max(m[name], c.check(t))
	if t.Failed() {
		t.FailNow()
	}
}

func (m worst) log(t *testing.T) {
	for k, v := range m {
		t.Logf("%s %s: reads up to %d samples past what it needs", runtime.GOARCH, k, v)
		if v > ReadMargin {
			t.Errorf("more than ReadMargin")
		}
	}
}

func guardHeights() []int {
	if testing.Short() {
		return []int{1, 2, 5}
	}
	return []int{1, 2, 3, 4, 5, 7, 8, 16, 31, 64}
}

func TestGuardFilter(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	m := worst{}
	widths := []int{80, 96, 100, 117, 127, 128}
	for w := 1; w <= 65; w++ {
		widths = append(widths, w)
	}
	for _, w := range widths {
		for _, h := range guardHeights() {
			for _, extra := range []int{0, 1, 7, 9, 22} {
				m.add(t, "FilterH", filterCase(r, false, w, h, w+extra, w+7+extra))
				m.add(t, "FilterV", filterCase(r, true, w, h, w+extra, w+extra))
			}
		}
	}
	m.log(t)
}

func TestGuardWeighBlend(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	m := worst{}
	for w := 1; w <= 128; w *= 2 { // 1 to 3 go to the Go version
		for _, h := range guardHeights() {
			for _, extra := range []int{0, 1, 16, 21} {
				for _, in := range []bool{false, true} {
					m.add(t, "Weigh", weighCase(r, w, h, w+extra, w, w+extra/2, in))
					m.add(t, "Blend", blendCase(r, w, h, w+extra, w, w+extra/2, w+extra/3, in))
				}
			}
		}
	}
	m.log(t)
}

// TestGuardWeighVP9 has the widths of VP9's blocks at the right edge of a
// frame, which are any multiple of 4: predictInter cuts them there.
func TestGuardWeighVP9(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for w := 4; w <= 64; w += 4 {
		c := weighCase(r, w, 4, 64, 64, 64, true)
		err := c.run(true, 0, ReadMargin)
		if err == nil {
			continue
		}
		k := 0
		for ; faults(func() {
			m := maps()
			got := make([][]uint16, len(c.bufs))
			for i, b := range c.bufs {
				d := ReadMargin
				if i == 0 {
					d = k
				}
				got[i] = m[i].place(b, true, d)
			}
			c.asm(got)
		}) != nil; k++ {
		}
		t.Errorf("width %d: writes %d samples past the block: %v", w, k, err)
	}
}

// TestGuardWarp has no margin: Warp reads only the samples it needs.
func TestGuardWarp(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	filters := warpFilterTable(r)
	for range 3000 {
		c := warpCase(r, filters, 8+r.Intn(20), 15+r.Intn(20))
		for _, end := range []bool{false, true} {
			if err := c.run(end, 0, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestGuardCdef(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	m := worst{}
	for _, size := range [][2]int{{8, 8}, {4, 4}, {4, 8}, {8, 4}} {
		w, h := size[0], size[1]
		for dir := range 8 {
			for ss := w + 4; ss < w+24; ss++ {
				for range 4 {
					m.add(t, fmt.Sprintf("Cdef width %d", w), cdefCase(r, w, h, w+r.Intn(20), ss, dir))
				}
			}
		}
	}
	m.log(t)
}

func TestGuardDeblock(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for range 20000 {
		size := []int{4, 5, 6, 7, 8, 14, 16}[r.Intn(7)]
		c := deblockCase(r, r.Intn(2) == 0, size, 16+r.Intn(40))
		for _, end := range []bool{false, true} {
			if err := c.run(end, 0, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestGuardPack(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	m := worst{}
	for n := 1; n <= 300; n++ {
		m.add(t, "PackBytes", packCase(r, n))
	}
	m.log(t)
}

func FuzzGuard(f *testing.F) {
	for k := range byte(9) {
		f.Add(k, uint16(17), uint16(9), uint8(3), uint8(5), uint8(1), int64(k))
	}
	f.Fuzz(guardOnce)
}

func guardOnce(t *testing.T, kernel byte, w16, h16 uint16, e0, e1, e2 uint8, seed int64) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	r := rand.New(rand.NewSource(seed))
	w, h := 1+int(w16)%130, 1+int(h16)%72
	a, b, c := int(e0)%40, int(e1)%40, int(e2)%40
	var k *kernelCase
	power := 1 << (w % 8)
	margin := ReadMargin
	switch kernel % 9 {
	case 0:
		k = filterCase(r, false, w, h, w+a, w+7+b)
	case 1:
		k = filterCase(r, true, w, h, w+a, w+b)
	case 2:
		k = weighCase(r, power, h, power+a, power+b, power+c, seed&1 != 0)
	case 3:
		k = blendCase(r, power, h, power+a, power+b, power+c, power+a/2, seed&1 != 0)
	case 4:
		k = cdefCase(r, 4+w&1*4, 4+h&1*4, 8+a, 12+b, c&7)
	case 5:
		k = packCase(r, 1+int(w16)%5000)
	case 8:
		k = warpCase(r, warpFilterTable(r), 8+a, 15+b)
		margin = 0
	default:
		k = deblockCase(r, kernel%9 == 6, []int{4, 5, 6, 7, 8, 14, 16}[h%7], 16+a)
	}
	for _, end := range []bool{false, true} {
		if err := k.run(end, 0, margin); err != nil {
			t.Fatal(err)
		}
	}
}

// FuzzBool compares BoolDecoder with the decoder of RFC 6386 section 7.3 bit
// by bit, over data that ends anywhere.
func FuzzBool(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, []byte{128, 1, 255, 0, 7})
	f.Add([]byte{}, []byte{0, 255})
	f.Fuzz(func(t *testing.T, data, probs []byte) {
		if len(probs) == 0 {
			return
		}
		at := 0
		next := func() uint32 {
			if at < len(data) {
				at++
				return uint32(data[at-1])
			}
			at++
			return 0
		}
		value, rng, count := next()<<8|next(), uint32(255), 0
		var b BoolDecoder
		b.Init(slices.Clip(slices.Clone(data)))
		for i := 0; i < 8*len(data)+2000; i++ {
			p := uint32(probs[i%len(probs)])
			split := 1 + (rng-1)*p>>8
			want := 0
			if value >= split<<8 {
				want, rng, value = 1, rng-split, value-split<<8
			} else {
				rng = split
			}
			for rng < 128 {
				// Data that starts with 0xff, which no encoder writes, is over
				// the range. The bit that overflows is lost, as in libvpx.
				value, rng = value<<1&0xffff, rng<<1
				if count++; count == 8 {
					count = 0
					value |= next()
				}
			}
			if got := b.Read(uint8(p)); got != want || b.Range != rng {
				t.Fatalf("read %d: %d, want %d", i, got, want)
			}
		}
	})
}

// TestGuardRandom is FuzzGuard without the fuzzing engine, for GUARD_TIME, as
// under qemu.
func TestGuardRandom(t *testing.T) {
	d, err := time.ParseDuration(os.Getenv("GUARD_TIME"))
	if err != nil {
		t.Skip("GUARD_TIME is not set")
	}
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	n := 0
	for end := time.Now().Add(d); time.Now().Before(end); n++ {
		guardOnce(t, byte(r.Intn(9)), uint16(r.Intn(1<<16)), uint16(r.Intn(1<<16)), uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), r.Int63())
	}
	t.Logf("%s: %d calls", runtime.GOARCH, 2*n)
}
