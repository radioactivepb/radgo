//go:build linux && (amd64 || arm64)

package present

import (
	"encoding/binary"
	"errors"
	"image"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// fakeTexture remembers whether it was freed.
type fakeTexture struct {
	size   image.Point
	format device.Format
	freed  bool
}

func (t *fakeTexture) Size() image.Point     { return t.size }
func (t *fakeTexture) Format() device.Format { return t.format }
func (t *fakeTexture) Free()                 { t.freed = true }

type fakeCard struct {
	mods     []uint64
	made     []*vulkan.Shared
	implicit bool
	err      error
	files    int // sync_files given out
}

func (*fakeCard) Card() (uint64, uint64)                      { return 11, 12 }
func (c *fakeCard) Modifiers(device.Format) ([]uint64, error) { return c.mods, c.err }
func (c *fakeCard) ImplicitSync() bool                        { return c.implicit }
func (c *fakeCard) SyncFile(device.Ticket) (int, error)       { c.files++; return -1, nil }

func (c *fakeCard) NewShared(f device.Format, w, h int, mods []uint64) (*vulkan.Shared, error) {
	r, wr, err := os.Pipe() // one end of a pipe is always ready to write to
	if err != nil {
		return nil, err
	}
	defer r.Close()
	defer wr.Close()
	fd, err := syscall.Dup(int(wr.Fd()))
	if err != nil {
		return nil, err
	}
	s := &vulkan.Shared{
		Texture: &fakeTexture{size: image.Pt(w, h), format: f}, FD: fd, Modifier: mods[0],
		Planes: []vulkan.Plane{{Offset: 0, Stride: uint32(4 * w)}, {Offset: 4096, Stride: 64}},
	}
	c.made = append(c.made, s)
	return s, nil
}

// fakeTimeline is a timeline without a card.
type fakeTimeline struct {
	mu     sync.Mutex
	at     uint64
	closed bool
	broken bool
}

func (t *fakeTimeline) FD() (int, error) { return syscall.Open(os.DevNull, syscall.O_RDONLY, 0) }
func (t *fakeTimeline) Set(point uint64, file int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if point <= t.at {
		return errors.New("a point that was passed")
	}
	t.at = point
	return nil
}

func (t *fakeTimeline) Wait(point uint64, d time.Duration) (bool, error) {
	for end := time.Now().Add(d); ; time.Sleep(time.Millisecond) {
		t.mu.Lock()
		at, closed := t.at, t.closed || t.broken
		t.mu.Unlock()
		if closed {
			return false, errors.New("closed")
		}
		if at >= point || !time.Now().Before(end) {
			return at >= point, nil
		}
	}
}

func (t *fakeTimeline) Close() { t.mu.Lock(); t.closed = true; t.mu.Unlock() }

// compositor is the other end of a connection. It only takes notes; the
// test sends the events.
type compositor struct {
	t      *testing.T
	d      *wayland.Display
	server *net.UnixConn

	mu   sync.Mutex
	sent []request
}

type request struct {
	id   uint32
	op   uint16
	args []uint32
}

var le = binary.LittleEndian

func newCompositor(t *testing.T) *compositor {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	end := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "")
		defer f.Close()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		return c.(*net.UnixConn)
	}
	c := &compositor{t: t, d: wayland.NewConn(end(fds[0])), server: end(fds[1])}
	read := make(chan struct{})
	go func() {
		defer close(read)
		var buf []byte
		b, oob := make([]byte, 65536), make([]byte, 4096)
		for {
			n, on, _, _, err := c.server.ReadMsgUnix(b, oob)
			if err != nil || n == 0 {
				return
			}
			if ms, err := syscall.ParseSocketControlMessage(oob[:on]); err == nil {
				for _, m := range ms {
					if fds, err := syscall.ParseUnixRights(&m); err == nil {
						for _, fd := range fds {
							syscall.Close(fd)
						}
					}
				}
			}
			buf = append(buf, b[:n]...)
			for len(buf) >= 8 {
				size := int(le.Uint32(buf[4:]) >> 16)
				if len(buf) < size {
					break
				}
				r := request{id: le.Uint32(buf), op: le.Uint16(buf[4:])}
				for i := 8; i < size; i += 4 {
					r.args = append(r.args, le.Uint32(buf[i:]))
				}
				c.mu.Lock()
				c.sent = append(c.sent, r)
				c.mu.Unlock()
				buf = buf[size:]
			}
		}
	}()
	t.Cleanup(func() { c.d.Conn().Close(); c.server.Close(); <-read })
	return c
}

// wait returns the last request op to the object id; it waits for it.
func (c *compositor) wait(id uint32, op uint16) request {
	c.t.Helper()
	for range 2000 {
		c.mu.Lock()
		for i := len(c.sent) - 1; i >= 0; i-- {
			if r := c.sent[i]; r.id == id && r.op == op {
				c.mu.Unlock()
				return r
			}
		}
		c.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	c.t.Fatalf("no request %d to %d", op, id)
	return request{}
}

// count returns how often op was sent to the object id.
func (c *compositor) count(id uint32, op uint16) int {
	// What was sent before this has arrived once it has.
	mark := &wayland.Region{}
	c.d.Conn().Register(&mark.Proxy, mark)
	mark.Destroy()
	c.wait(mark.ID(), 0)
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, r := range c.sent {
		if r.id == id && r.op == op {
			n++
		}
	}
	return n
}

func (c *compositor) event(id uint32, op uint16, body []byte, fds ...int) {
	c.t.Helper()
	b := le.AppendUint32(nil, id)
	b = le.AppendUint32(b, uint32(8+len(body))<<16|uint32(op))
	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}
	if _, _, err := c.server.WriteMsgUnix(append(b, body...), oob, nil); err != nil {
		c.t.Fatal(err)
	}
	if err := c.d.Conn().Dispatch(); err != nil {
		c.t.Fatal(err)
	}
}

func array(b []byte) []byte {
	a := append(le.AppendUint32(nil, uint32(len(b))), b...)
	for len(a)%4 != 0 {
		a = append(a, 0)
	}
	return a
}

type format struct {
	code uint32
	mod  uint64
}

type wantTranche struct {
	dev  uint64
	uses []uint16
}

// feedback sends a whole feedback.
func (c *compositor) feedback(ch *Chain, table []format, ts ...wantTranche) {
	c.t.Helper()
	id := ch.feedback.ID()
	var b []byte
	for _, f := range table {
		b = le.AppendUint32(b, f.code)
		b = le.AppendUint32(b, 0)
		b = le.AppendUint64(b, f.mod)
	}
	file, err := os.CreateTemp(c.t.TempDir(), "")
	if err != nil {
		c.t.Fatal(err)
	}
	defer file.Close()
	file.Write(b)
	c.event(id, 1, le.AppendUint32(nil, uint32(len(b))), int(file.Fd()))
	c.event(id, 2, array(le.AppendUint64(nil, 11)))
	for _, t := range ts {
		c.event(id, 4, array(le.AppendUint64(nil, t.dev)))
		c.event(id, 6, le.AppendUint32(nil, 0))
		var list []byte
		for _, u := range t.uses {
			list = le.AppendUint16(list, u)
		}
		c.event(id, 5, array(list))
		c.event(id, 3, nil)
	}
	c.event(id, 0, nil)
}

// fixture is a chain with fakes on all sides.
type fixture struct {
	*compositor
	card    *fakeCard
	chain   *Chain
	surface *wayland.Surface
	nextID  uint32
}

var testTable = []format{{fourccXR24, 100}, {fourccAR24, 101}, {fourccXR24, 102}, {fourccXR24, 103}, {fourccXR24, 999}}

// before changes the fixture before the chain starts.
func newFixture(t *testing.T, explicit, translucent bool, before ...func(*fixture, *Display)) *fixture {
	t.Helper()
	c := newCompositor(t)
	f := &fixture{compositor: c, card: &fakeCard{mods: []uint64{100, 101, 102, 103}, implicit: true}, surface: &wayland.Surface{}, nextID: 0xff000000}
	conn := c.d.Conn()
	conn.Register(&f.surface.Proxy, f.surface)
	d := &Display{conn: conn, dmabuf: &wayland.DmabufManager{}}
	conn.Register(&d.dmabuf.Proxy, d.dmabuf)
	ch := &Chain{d: d, card: f.card, surface: f.surface, usual: usual(translucent), wide: wide(translucent), node: -1, stopFD: -1, canAttach: func(int) error { return nil }}
	if explicit {
		d.sync = &wayland.SyncobjManager{}
		conn.Register(&d.sync.Proxy, d.sync)
		ch.newTimeline = func() (timeline, error) { return &fakeTimeline{}, nil }
		ch.waitAny = func(ls []timeline, points []uint64, d time.Duration) (bool, error) {
			for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Millisecond) {
				for i, l := range ls {
					if done, err := l.Wait(points[i], 0); done || err != nil {
						return done, err
					}
				}
			}
			return false, nil
		}
	}
	for _, b := range before {
		b(f, d)
	}
	if err := ch.start(); err != nil {
		t.Fatal(err)
	}
	f.chain = ch
	t.Cleanup(ch.Close)
	return f
}

// create answers the request for a buffer.
func (f *fixture) create() {
	f.t.Helper()
	m := f.chain.making
	if m == nil {
		f.t.Fatal("no buffer was asked for")
	}
	f.wait(m.params.ID(), 2)
	f.event(m.params.ID(), 0, le.AppendUint32(nil, f.nextID))
	f.nextID++
}

func (f *fixture) next(size image.Point) *Picture {
	f.t.Helper()
	p, err := f.chain.Next(size)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// get returns a picture, a new one if need be.
func (f *fixture) get(size image.Point) *Picture {
	f.t.Helper()
	p := f.next(size)
	if p == nil {
		f.create()
		if p = f.next(size); p == nil {
			f.t.Fatal("no picture after the buffer was made")
		}
	}
	return p
}

// show shows p after damage and returns what was copied.
func (f *fixture) show(p *Picture, damage ...image.Rectangle) []image.Rectangle {
	f.t.Helper()
	var fr device.Frame
	src := &fakeTexture{size: p.Size}
	f.chain.Copy(&fr, p, damage, device.Part{Texture: src, From: image.Rectangle{Max: p.Size}})
	var rs []image.Rectangle
	for _, o := range fr.Ops {
		if o.Copy.Src != src || o.Copy.Dst != p.Texture.Texture || o.Copy.At != o.Copy.Rect.Min {
			f.t.Errorf("copy %+v", o.Copy)
		}
		rs = append(rs, o.Copy.Rect)
	}
	if err := f.chain.Attach(p, nil); err != nil {
		f.t.Fatal(err)
	}
	return rs
}

func (p *Picture) release() {
	l := p.line.(*fakeTimeline)
	l.mu.Lock()
	l.at = p.point
	l.mu.Unlock()
}

func TestChain(t *testing.T) {
	f := newFixture(t, true, false)
	size := image.Pt(100, 50)
	if p := f.next(size); p != nil || f.chain.making != nil {
		t.Fatal("a picture before the compositor said what it takes")
	}
	// Tranches: another card's, one with nothing in common, then ours.
	f.feedback(f.chain, testTable, wantTranche{5, []uint16{0}}, wantTranche{11, []uint16{1, 4, 77}}, wantTranche{12, []uint16{3, 2}}, wantTranche{11, []uint16{0}})
	if want := []uint64{103, 102}; !slices.Equal(f.chain.usual.mods, want) {
		t.Fatalf("layouts %v, want %v", f.chain.usual.mods, want)
	}
	if p := f.next(size); p != nil || f.chain.making == nil {
		t.Fatal("no buffer was asked for")
	}
	params := f.chain.making.params.ID()
	if r := f.wait(params, 2); !slices.Equal(r.args, []uint32{100, 50, fourccXR24, 0}) {
		t.Errorf("create: %v", r.args)
	}
	if r := f.wait(params, 1); !slices.Equal(r.args, []uint32{1, 4096, 64, 0, 103}) {
		t.Errorf("last plane: %v", r.args)
	}
	f.next(size)
	if len(f.card.made) != 1 {
		t.Error("asked twice")
	}

	all := []image.Rectangle{{Max: size}}
	a := f.get(size)
	if rs := f.show(a, image.Rect(1, 1, 2, 2)); !slices.Equal(rs, all) {
		t.Errorf("first copy: %v", rs)
	}
	sync := f.chain.sync.ID()
	if r := f.wait(sync, 1); !slices.Equal(r.args, []uint32{a.remote.ID(), 0, 1}) {
		t.Errorf("acquire point: %v", r.args)
	}
	if r := f.wait(sync, 2); !slices.Equal(r.args, []uint32{a.remote.ID(), 0, 2}) {
		t.Errorf("release point: %v", r.args)
	}
	if r := f.wait(f.surface.ID(), 1); r.args[0] != a.buffer.ID() {
		t.Errorf("attached %d, want %d", r.args[0], a.buffer.ID())
	}
	b := f.get(size)
	r1, r2, r3 := image.Rect(10, 10, 20, 20), image.Rect(15, 15, 30, 30), image.Rect(50, 0, 200, 10)
	f.show(b, r1)
	c := f.get(size)
	f.show(c, r2, r3)
	a.release()
	if p := f.next(size); p != a {
		t.Fatal("the picture that came back isn't used")
	}
	if rs, want := f.show(a, image.Rect(0, 40, 5, 60)), []image.Rectangle{image.Rect(10, 10, 30, 30), image.Rect(50, 0, 100, 10), image.Rect(0, 40, 5, 50)}; !slices.Equal(rs, want) {
		t.Errorf("copied %v, want %v", rs, want)
	}
	if a.point != 4 {
		t.Errorf("point %d", a.point)
	}
	d := f.get(size)
	f.show(d)

	// All four are in use: the connection wakes when one comes back.
	if f.next(size) != nil || f.next(size) != nil || len(f.card.made) != 4 || f.chain.waiting == nil {
		t.Fatal("a fifth picture")
	}
	if woke, _ := f.d.Conn().DispatchTimeout(60 * time.Millisecond); woke {
		t.Error("woke without a reason")
	}
	b.release()
	begin := time.Now()
	f.d.Conn().DispatchTimeout(5 * time.Second)
	if e := time.Since(begin); e > time.Second {
		t.Errorf("woke after %v", e)
	}
	if f.next(size) != b {
		t.Error("not the picture that came back")
	}
	// The one shown last has the least to copy.
	d.release()
	if f.next(size) != d {
		t.Error("not the picture shown last")
	}

	// A new layout, after going full screen: the old ones go when free.
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
	if p := f.next(size); p != nil || len(f.chain.pictures) != 2 || !b.Texture.Texture.(*fakeTexture).freed {
		t.Errorf("%d pictures after the new layout", len(f.chain.pictures))
	}
	f.create()
	if p := f.next(size); p == nil || p.Texture.Modifier != 100 {
		t.Error("no picture of the new layout")
	}
	// Another size: all of them go at once. The compositor has taken this
	// layout, so the new one is there without waiting for its answer.
	big := image.Pt(300, 200)
	f.next(big)
	p := f.next(big.Add(big))
	if p == nil || p.Size != big.Add(big) || p.Texture.Modifier != 100 || len(f.chain.pictures) != 1 || f.chain.making != nil {
		t.Errorf("picture %v, %d pictures", p, len(f.chain.pictures))
	}
	f.wait(f.chain.d.dmabuf.ID(), 1) // so that the next line sees what was sent
	if n := f.count(p.buffer.ID(), 0); n != 0 {
		t.Error("the new buffer was destroyed")
	}
	line := f.get(big.Add(big)).line.(*fakeTimeline)
	f.chain.Close()
	for i, s := range f.card.made {
		if x := s.Texture.(*fakeTexture); !x.freed || s.FD != -1 {
			t.Errorf("picture %d wasn't freed", i)
		}
	}
	if !line.closed {
		t.Error("the timeline is open")
	}
	f.chain.Close()
	if n := f.count(sync, 0); n != 1 {
		t.Errorf("the surface's synchronization was destroyed %d times", n)
	}
	if _, err := f.chain.Next(size); err == nil {
		t.Error("a picture from a closed chain")
	}
}

// With another device the last picture stays on the screen until the next
// frame, which comes at once and as a whole.
func TestRenew(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		f := newFixture(t, explicit, false)
		size := image.Pt(10, 10)
		f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
		p := f.get(size)
		f.show(p)
		q := f.get(size)
		f.show(q)
		f.next(size) // asks for a third
		pb, qb := p.buffer.ID(), q.buffer.ID()
		card := &fakeCard{mods: f.card.mods, implicit: true}
		for range 2 {
			f.chain.Renew(card)
		}
		old := f.card
		for _, s := range old.made {
			if !s.Texture.(*fakeTexture).freed {
				t.Error("the old card has a texture left")
			}
		}
		r := f.next(size)
		if r == nil || len(card.made) != 1 || r.Texture != card.made[0] {
			t.Fatalf("picture %v, %d made by the new card", r, len(card.made))
		}
		f.wait(pb, 0)
		if n := f.count(qb, 0); n > 0 {
			t.Error("the picture on the screen is gone")
		}
		if c := f.show(r, image.Rect(1, 1, 2, 2)); len(c) != 1 || c[0] != (image.Rectangle{Max: size}) {
			t.Errorf("copied %v", c)
		}
		if n := f.count(qb, 0); n > 0 {
			t.Error("the picture is gone before the commit")
		}
		f.next(size)
		f.wait(qb, 0)

		// Once more, with nothing asked of the chain since the last frame.
		p = f.get(size)
		f.show(p)
		id := p.buffer.ID()
		f.chain.Renew(&fakeCard{mods: f.card.mods, implicit: true})
		q = f.get(size)
		f.show(q)
		sb := q.buffer.ID()
		f.chain.Renew(&fakeCard{mods: f.card.mods, implicit: true})
		f.wait(id, 0)
		f.chain.Close()
		f.wait(sb, 0)
	}
}

func TestIdle(t *testing.T) {
	f := newFixture(t, true, false)
	size := image.Pt(10, 10)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
	var ps []*Picture
	for range 4 {
		p := f.get(size)
		f.show(p)
		ps = append(ps, p)
	}
	for _, p := range ps {
		p.release()
	}
	for range idleFrames + 10 {
		p := f.get(size)
		f.show(p)
		p.release()
	}
	if n := len(f.chain.pictures); n != 1 {
		t.Errorf("%d pictures when one is enough", n)
	}
}

// A picture that is needed after many frames is used, not given back as an
// idle one before it was ever shown.
func TestNewAfterManyFrames(t *testing.T) {
	f := newFixture(t, true, false)
	size := image.Pt(10, 10)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
	for range 2 * idleFrames {
		p := f.get(size)
		f.show(p)
		p.release()
	}
	f.show(f.get(size)) // the compositor keeps this one
	f.show(f.get(size))
	f.show(f.get(size.Add(size)))
	if n := len(f.card.made); n != 3 {
		t.Errorf("%d pictures made, want 3", n)
	}
}

// A picture that isn't wanted any more is given up while the compositor's
// answer is on its way: the buffer in it is destroyed.
func TestGivenUp(t *testing.T) {
	for _, ok := range []bool{true, false} {
		f := newFixture(t, true, false)
		f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
		f.next(image.Pt(10, 10))
		id := f.chain.making.params.ID()
		f.wait(id, 2)
		f.next(image.Pt(20, 20))
		if n := f.count(id, 0); n != 0 {
			t.Error("destroyed before the answer")
		}
		if ok {
			f.event(id, 0, le.AppendUint32(nil, 0xff000000))
			if n := f.count(0xff000000, 0); n != 1 {
				t.Errorf("the buffer was destroyed %d times", n)
			}
		} else {
			f.event(id, 1, nil)
		}
		if n := f.count(id, 0); n != 1 {
			t.Errorf("the parameters were destroyed %d times", n)
		}
		if len(f.chain.usual.refused) != 0 {
			t.Error("the answer changed the chain")
		}
	}
}

// An error in the middle of Next leaves nothing that Close frees again.
func TestLost(t *testing.T) {
	f := newFixture(t, true, false)
	size := image.Pt(10, 10)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
	a := f.get(size)
	f.show(a)
	b := f.get(size)
	f.show(b)
	a.release()
	ids := []uint32{a.buffer.ID(), b.buffer.ID()}
	b.line.(*fakeTimeline).broken = true
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{2}}) // a goes
	if _, err := f.chain.Next(size); err == nil {
		t.Error("no error")
	}
	f.chain.Close()
	for _, id := range ids {
		if n := f.count(id, 0); n != 1 {
			t.Errorf("a buffer was destroyed %d times", n)
		}
	}
	f = newFixture(t, true, false)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
	f.chain.newTimeline = func() (timeline, error) { return nil, syscall.ENOMEM }
	if _, err := f.chain.Next(size); !errors.Is(err, syscall.ENOMEM) {
		t.Errorf("Next = %v", err)
	}
	f.chain.Close()
}

// The connection wakes for each of the pictures, and a resize doesn't wait
// for the goroutine that waits.
func TestWakes(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		f := newFixture(t, explicit, false)
		size := image.Pt(10, 10)
		f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
		var ps []*Picture
		for range maxPictures {
			p := f.get(size)
			f.show(p)
			ps = append(ps, p)
		}
		wakes := func() {
			t.Helper()
			begin := time.Now()
			if _, err := f.d.Conn().DispatchTimeout(5 * time.Second); err != nil || time.Since(begin) > 4*time.Second {
				t.Errorf("didn't wake: %v", err)
			}
		}
		for _, i := range []int{2, 0, 3, 1} {
			if f.next(size) != nil {
				t.Fatal("a picture that is in use")
			}
			if explicit {
				ps[i].release()
				wakes()
			} else {
				// The compositor's card still reads it: a full pipe.
				full := fullPipe(t)
				fd := ps[i].Texture.FD
				ps[i].Texture.FD = full.fd
				f.event(ps[i].buffer.ID(), 0, nil)
				if f.next(size) != nil {
					t.Fatal("a picture that is still read")
				}
				full.empty()
				wakes()
				defer syscall.Close(fd)
			}
			if p := f.next(size); p != ps[i] {
				t.Fatalf("not picture %d", i)
			}
			f.show(ps[i])
		}
		f.next(size)
		begin := time.Now()
		f.next(size.Add(size))
		if d := time.Since(begin); d > 500*time.Millisecond {
			t.Errorf("the resize took %v", d)
		}
	}
}

type pipe struct {
	fd    int
	empty func()
}

func fullPipe(t *testing.T) pipe {
	t.Helper()
	var fds [2]int
	if err := syscall.Pipe2(fds[:], syscall.O_NONBLOCK|syscall.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fds[0]) })
	b := make([]byte, 65536)
	for {
		if _, err := syscall.Write(fds[1], b); err != nil {
			break
		}
	}
	return pipe{fds[1], func() {
		for {
			if n, err := syscall.Read(fds[0], b); n <= 0 || err != nil {
				return
			}
		}
	}}
}

// The compositor goes over to another card.
func TestOtherCard(t *testing.T) {
	f := newFixture(t, true, false)
	size := image.Pt(10, 10)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
	f.show(f.get(size))
	f.feedback(f.chain, testTable, wantTranche{5, []uint16{0}})
	if _, err := f.chain.Next(size); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Next = %v", err)
	}
}

func TestShortTable(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	file.Write(make([]byte, 16))
	fd, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if b := readTable(fd, 1<<16); b != nil {
		t.Error("a table that is longer than its file")
	}
}

func TestImplicit(t *testing.T) {
	f := newFixture(t, false, true)
	size := image.Pt(10, 10)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0, 1}})
	p := f.get(size)
	if p.Texture.Modifier != 101 {
		t.Errorf("layout %d for a window that one can see through", p.Texture.Modifier)
	}
	f.show(p)
	f.get(size)
	if len(f.chain.pictures) != 2 {
		t.Error("the picture was used again before its release")
	}
	f.event(p.buffer.ID(), 0, nil)
	if done, err := p.released(); !done || err != nil {
		t.Errorf("released: %v, %v", done, err)
	}
	f.chain.d.sync = nil
	f.card.implicit = false
	if _, err := f.chain.d.NewChain(f.card, f.surface, false); !errors.Is(err, ErrUnsupported) {
		t.Errorf("a driver that needs explicit synchronization: %v", err)
	}
}

func TestRefused(t *testing.T) {
	f := newFixture(t, true, false)
	size := image.Pt(10, 10)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0, 2}})
	f.next(size)
	f.event(f.chain.making.params.ID(), 1, nil)
	if p := f.get(size); p.Texture.Modifier != 102 {
		t.Errorf("layout %d", p.Texture.Modifier)
	}
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0, 2}})
	if !slices.Equal(f.chain.usual.mods, []uint64{102}) {
		t.Errorf("layouts %v", f.chain.usual.mods)
	}
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}}, wantTranche{11, []uint16{0, 3}}, wantTranche{11, []uint16{2}})
	if !slices.Equal(f.chain.usual.mods, []uint64{103}) {
		t.Errorf("layouts %v, want those of the second tranche", f.chain.usual.mods)
	}
	f.next(size.Add(size))
	f.event(f.chain.making.params.ID(), 1, nil)
	if !slices.Equal(f.chain.usual.mods, []uint64{102}) {
		t.Errorf("layouts %v, want those of the last tranche", f.chain.usual.mods)
	}
	f.next(size.Add(size))
	f.event(f.chain.making.params.ID(), 1, nil)
	if _, err := f.chain.Next(size); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Next = %v", err)
	}

	f = newFixture(t, true, false)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{1, 4}})
	if _, err := f.chain.Next(size); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "in common") {
		t.Errorf("Next = %v", err)
	}
}

// The real thing, where there is a card.
func TestTimeline(t *testing.T) {
	node := -1
	for _, name := range []string{"/dev/dri/renderD128", "/dev/dri/renderD129"} {
		if fd, err := syscall.Open(name, syscall.O_RDWR|syscall.O_CLOEXEC, 0); err == nil {
			node = fd
			break
		}
	}
	if node < 0 {
		t.Skip("no card")
	}
	defer syscall.Close(node)
	l, err := newTimeline(node)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fd, err := l.FD()
	if err != nil {
		t.Fatal(err)
	}
	syscall.Close(fd)
	is := func(point uint64, d time.Duration, want bool) {
		t.Helper()
		begin := time.Now()
		got, err := l.Wait(point, d)
		if got != want || err != nil {
			t.Errorf("Wait(%d) = %v, %v", point, got, err)
		}
		if e := time.Since(begin); !got && e < d || e > d+time.Second {
			t.Errorf("Wait(%d) took %v", point, e)
		}
	}
	is(1, 0, false)
	is(1, 20*time.Millisecond, false)
	if err := l.Set(1, -1); err != nil {
		t.Fatal(err)
	}
	is(1, time.Second, true)
	is(2, 0, false)
	go func() { time.Sleep(20 * time.Millisecond); l.Set(3, -1) }()
	is(2, 5*time.Second, true)

	m, err := newTimeline(node)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	any := func(d time.Duration, want bool) {
		t.Helper()
		if got, err := waitAny([]timeline{l, m}, []uint64{4, 1}, d); got != want || err != nil {
			t.Errorf("waitAny = %v, %v", got, err)
		}
	}
	any(20*time.Millisecond, false)
	go func() { time.Sleep(20 * time.Millisecond); m.Set(1, -1) }()
	any(5*time.Second, true)
}

// Parts put textures at other places in a picture: each stale pixel is
// copied once, from where its part has it.
func TestCopyParts(t *testing.T) {
	f := newFixture(t, true, false)
	f.feedback(f.chain, testTable, wantTranche{11, []uint16{3}})
	size := image.Pt(20, 16)
	p := f.get(size)
	// A content of a texture of its own, at (3, 5), and a border around it
	// from a texture as large as the picture.
	at := image.Rect(3, 5, 17, 13)
	content, border := &fakeTexture{size: at.Size()}, &fakeTexture{size: size}
	parts := []device.Part{
		{Texture: content, From: image.Rectangle{Max: at.Size()}, At: at.Min},
		{Texture: border, From: image.Rect(0, 0, 20, 5), At: image.Pt(0, 0)},
		{Texture: border, From: image.Rect(0, 5, 3, 13), At: image.Pt(0, 5)},
		{Texture: border, From: image.Rect(17, 5, 20, 13), At: image.Pt(17, 5)},
		{Texture: border, From: image.Rect(0, 13, 20, 16), At: image.Pt(0, 13)},
	}
	check := func(damage []image.Rectangle, want func(image.Point) bool) {
		t.Helper()
		var fr device.Frame
		f.chain.Copy(&fr, p, damage, parts...)
		got := map[image.Point]int{}
		for _, o := range fr.Ops {
			by := image.Point{}
			if o.Copy.Src == content {
				by = at.Min
			}
			if o.Copy.Dst != p.Texture.Texture || o.Copy.At != o.Copy.Rect.Min.Add(by) {
				t.Errorf("copy %+v", o.Copy)
			}
			r := o.Copy.Rect.Add(by)
			if inside := r.In(at); inside != (o.Copy.Src == content) {
				t.Errorf("%v comes from the wrong texture", r)
			}
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					got[image.Pt(x, y)]++
				}
			}
		}
		for y := range size.Y {
			for x := range size.X {
				q := image.Pt(x, y)
				n := 0
				if want(q) {
					n = 1
				}
				if got[q] != n {
					t.Errorf("damage %v: %v copied %d times, want %d", damage, q, got[q], n)
					return
				}
			}
		}
		if err := f.chain.Attach(p, nil); err != nil {
			t.Fatal(err)
		}
		p.release()
	}
	// A new picture is stale all over.
	check(nil, func(image.Point) bool { return true })
	// Across the corner of the content, and two that overlap.
	for _, damage := range [][]image.Rectangle{
		{image.Rect(1, 2, 7, 9)},
		{image.Rect(10, 10, 19, 15), image.Rect(12, 11, 30, 30)},
		{},
	} {
		var bounds []image.Rectangle
		for _, r := range damage {
			bounds = append(bounds, r.Intersect(image.Rectangle{Max: size}))
		}
		if len(bounds) == 2 {
			bounds = []image.Rectangle{bounds[0].Union(bounds[1])} // they become one
		}
		check(damage, func(q image.Point) bool {
			return slices.ContainsFunc(bounds, func(r image.Rectangle) bool { return q.In(r) })
		})
		if p = f.next(size); p == nil {
			t.Fatal("the picture didn't come back")
		}
	}
}

// A window that is resized before the compositor has answered for its first
// picture has one as soon as there is an answer, though it is for another
// size.
func TestResizeBeforeFirst(t *testing.T) {
	for _, again := range []bool{false, true} {
		f := newFixture(t, true, false)
		f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
		f.next(image.Pt(100, 50))
		asked := f.chain.making.params.ID()
		if f.next(image.Pt(101, 50)) != nil {
			t.Fatal("a picture before the compositor has taken one")
		}
		if again { // the answer is to what the compositor said before
			f.feedback(f.chain, testTable, wantTranche{11, []uint16{0}})
		}
		f.event(asked, 0, le.AppendUint32(nil, f.nextID))
		f.nextID++
		if p := f.next(image.Pt(102, 50)); (p != nil) == again {
			t.Errorf("new feedback %v: picture %v", again, p)
		}
	}
}
