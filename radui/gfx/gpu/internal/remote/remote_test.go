//go:build linux || windows || (darwin && arm64)

package remote

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// fakeVariable has this test program's helpers use a driver of the test's.
const fakeVariable = "RADGO_TEST_FAKE_DRIVER"

func init() {
	if !Wanted() {
		return
	}
	switch os.Getenv(fakeVariable) {
	case "":
		return // package remote_test has one with a real driver
	case "silent":
		time.Sleep(time.Hour)
	case "quits":
		fmt.Fprintln(os.Stderr, "the app only runs once")
		os.Exit(7)
	case "another":
		_, out, err := inherited(os.Getenv(variable))
		if err != nil {
			panic(err)
		}
		var b Body
		b.Text("an older program")
		(&Server{out: out}).say(sayHello, b)
		time.Sleep(time.Hour)
	case "loses":
		in, out, err := inherited(os.Getenv(variable))
		if err != nil {
			panic(err)
		}
		s := &Server{out: out}
		var hello, card Body
		hello.Text(version())
		s.say(sayHello, hello)
		if s.link, err = accept(); err != nil {
			panic(err)
		}
		_, _, _ = readMessage(in, maxOrder)
		card.Err(nil, nil)
		card.Text("fake")
		card.Bool(true)
		card.Int(5000)
		card.Bool(false)
		card.U32(0, 0)
		card = append(card, make([]byte, 32)...)
		s.say(sayAnswer, card)
		s.say(sayLost, nil) // without saying why
		time.Sleep(time.Hour)
	}
	Serve(System{
		Open: func(o Options) (device.Device, error) {
			d := &fake{Options: o}
			return d, d.trouble("open")
		},
		Kind: func(err error) Kind {
			switch {
			case strings.Contains(err.Error(), "away"):
				return Away
			case strings.Contains(err.Error(), "passing"):
				return Passing
			}
			return Plain
		},
		Order: func(s *Server, op Op, r *Reader, answer *Body) error {
			if err := s.Device().(*fake).trouble("order"); err != nil {
				return err
			}
			text := r.Text() + "!"
			if text == "textures!" {
				text = strconv.Itoa(len(s.textures))
			}
			answer.Text(text)
			return nil
		},
	})
}

// fake is a driver that draws with the processor, as far as uploads, copies
// and clearing go. The name of its card is what goes wrong, when: "hang frame
// 3" is in the third frame.
type fake struct {
	Options
	mu    sync.Mutex
	count map[string]int
	err   error
	last  *fakeTicket
}

func (d *fake) trouble(where string) error {
	d.mu.Lock()
	if d.count == nil {
		d.count = map[string]int{}
	}
	d.count[where]++
	n := d.count[where]
	d.mu.Unlock()
	f := strings.Fields(d.Name)
	if len(f) < 3 || f[1] != where || f[2] != strconv.Itoa(n) {
		return nil
	}
	switch f[0] {
	case "crash":
		nowhere := uintptr(8)
		**(**int)(unsafe.Pointer(&nowhere)) = 1
	case "panic":
		go panic("the driver is sorry")
		select {}
	case "exit":
		os.Exit(5)
	case "hang":
		time.Sleep(time.Hour)
	case "slow":
		time.Sleep(300 * time.Millisecond)
		return nil
	case "lose":
		d.mu.Lock()
		defer d.mu.Unlock()
		d.err = errors.New("the card fell out")
		return d.err
	}
	return errors.New(strings.Join(f, " "))
}

type fakeTexture struct {
	size   image.Point
	format device.Format
	pix    []byte
	freed  bool
}

func (t *fakeTexture) Size() image.Point     { return t.size }
func (t *fakeTexture) Format() device.Format { return t.format }
func (t *fakeTexture) Free()                 { t.freed = true }

func (t *fakeTexture) row(x, y, n int) []byte {
	k := t.format.Size()
	return t.pix[(y*t.size.X+x)*k:][:n*k]
}

func (d *fake) Info() device.Info {
	return device.Info{Name: "fake", Software: true, MaxTexture: 5000, Programs: device.SPIRV}
}

func (d *fake) NewTexture(f device.Format, w, h int, _ bool) (device.Texture, error) {
	if err := d.trouble("texture"); err != nil {
		return nil, err
	}
	return &fakeTexture{size: image.Pt(w, h), format: f, pix: make([]byte, w*h*f.Size())}, nil
}

// fakeProgram gives all pixels of its target the first byte of its code.
type fakeProgram struct {
	device.Making
	code []byte
}

func (p *fakeProgram) Free() {}

func (d *fake) NewProgram(code []byte, _ device.Format) (device.Program, error) {
	p := &fakeProgram{code: code, Making: device.NewMaking()}
	go func() { p.Finish(d.trouble("program")) }()
	return p, nil
}

func (d *fake) NewFrame() (*device.Frame, error) { return &device.Frame{}, d.Err() }

func (d *fake) Ready(any, func()) (bool, error) { return true, nil }

func (d *fake) Submit(f *device.Frame) (device.Ticket, error) {
	if err := d.trouble("frame"); err != nil {
		return nil, err
	}
	upload := func(u device.Upload) {
		t := u.Texture.(*fakeTexture)
		if t.freed {
			panic("a texture that is freed")
		}
		n := u.Rect.Dx() * t.format.Size()
		for y := range u.Rect.Dy() {
			copy(t.row(u.Rect.Min.X, u.Rect.Min.Y+y, u.Rect.Dx()), f.Texels.Bytes()[u.Offset+y*n:])
		}
	}
	for _, u := range f.Early {
		upload(u)
	}
	for _, o := range f.Ops {
		switch {
		case o.Pass != nil:
			t := o.Pass.Target.(*fakeTexture)
			for i := range t.pix {
				t.pix[i] = byte(255 * o.Pass.Color[i%4])
			}
		case o.Run != nil:
			p, t := o.Run.Program.(*fakeProgram), o.Run.Target.(*fakeTexture)
			for i := range t.pix {
				t.pix[i] = p.code[0]
			}
			if p.Begin(t.size, o.Run.Ration) {
				p.Timed(3*time.Millisecond, 10)
			}
		case o.Copy.Dst != nil:
			c := o.Copy
			for y := range c.Rect.Dy() {
				copy(c.Dst.(*fakeTexture).row(c.At.X, c.At.Y+y, c.Rect.Dx()), c.Src.(*fakeTexture).row(c.Rect.Min.X, c.Rect.Min.Y+y, c.Rect.Dx()))
			}
		default:
			upload(o.Upload)
		}
	}
	return d.draw(), nil
}

func (d *fake) Drop(*device.Frame) {}

func (d *fake) Read(t device.Texture, r image.Rectangle, pix []byte, stride int) error {
	for y := range r.Dy() {
		copy(pix[y*stride:], t.(*fakeTexture).row(r.Min.X, r.Min.Y+y, r.Dx()))
	}
	return d.trouble("read")
}

func (d *fake) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

func (d *fake) Idle() (bool, error) { return true, d.trouble("idle") }

func (d *fake) Close() { _ = d.trouble("close") }

// fakeTicket is a frame that the fake card draws, after the one before.
type fakeTicket struct{ drawn chan struct{} }

func (d *fake) draw() device.Ticket {
	t, before := &fakeTicket{make(chan struct{})}, d.last
	d.last = t
	go func() {
		if before != nil {
			<-before.drawn
		}
		_ = d.trouble("draw")
		close(t.drawn)
	}()
	return t
}

func (t *fakeTicket) Done() bool {
	select {
	case <-t.drawn:
		return true
	default:
		return false
	}
}

func (t *fakeTicket) Wait(timeout time.Duration) bool {
	select {
	case <-t.drawn:
	case <-time.After(timeout):
	}
	return t.Done()
}

// openFake opens a device whose driver fails as the name says.
func openFake(t testing.TB, name string) *Device {
	t.Helper()
	t.Setenv(fakeVariable, "1")
	d, err := Open(Options{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.Close()
		if !d.proc.wait(10 * time.Second) {
			t.Error("the helper goes on")
		}
	})
	return d
}

// quickly has the watch for a hung helper be short.
func quickly(t *testing.T) {
	old := cardLimits
	cardLimits.quiet, cardLimits.drawing = 400*time.Millisecond, 400*time.Millisecond
	cardLimits.open = time.Second
	t.Cleanup(func() { cardLimits = old })
}

func texture8(t testing.TB, d *Device, w, h int) device.Texture {
	t.Helper()
	x, err := d.NewTexture(device.BGRA8, w, h, true)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// paint has all bytes of a texture be c.
func paint(d *Device, x device.Texture, c byte) (device.Ticket, error) {
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	b := f.Upload(x, image.Rectangle{Max: x.Size()}, false)
	for i := range b {
		b[i] = c
	}
	return d.Submit(f)
}

// What the frames say arrives, in order, and pixels come back.
func TestDraws(t *testing.T) {
	d := openFake(t, "")
	if i := d.Info(); i.Name != "fake" || !i.Software || i.MaxTexture != 5000 || i.DualSource {
		t.Errorf("Info = %+v", i)
	}
	r := rand.New(rand.NewPCG(1, 2))
	const w, h = 300, 200 // more than the streams hold at first
	want := make([]byte, w*h*4)
	a, b := texture8(t, d, w, h), texture8(t, d, w, h)
	for i := range 60 {
		f, err := d.NewFrame()
		if err != nil {
			t.Fatal(err)
		}
		for range 1 + r.IntN(4) {
			x, y := r.IntN(w-50), r.IntN(h-50)
			at := image.Rect(x, y, x+1+r.IntN(50), y+1+r.IntN(50))
			if r.IntN(10) == 0 {
				at = image.Rect(0, 0, w, h)
			}
			p := f.Upload(a, at, false)
			for j := range p {
				p[j] = byte(r.Uint32())
			}
			for y := range at.Dy() {
				copy(want[((at.Min.Y+y)*w+at.Min.X)*4:][:4*at.Dx()], p[4*at.Dx()*y:])
			}
		}
		f.Copy(b, image.Point{}, a, image.Rect(0, 0, w, h))
		if _, err := d.Submit(f); err != nil {
			t.Fatal(err)
		}
		if i%7 == 0 {
			got := make([]byte, len(want))
			if err := d.Read(b, image.Rect(0, 0, w, h), got, 4*w); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("frame %d is wrong", i)
			}
		}
	}
	a.Free()
	b.Free()
	if err := d.Err(); err != nil {
		t.Error(err)
	}
}

// All of a frame survives the way to the helper.
func TestFrameWire(t *testing.T) {
	d := &Device{info: device.Info{MaxTexture: 5000}}
	there := map[uint32]device.Texture{}
	var all []device.Texture
	for range 9 {
		x := d.newTexture(device.BGRA8, image.Pt(500, 400), true)
		all = append(all, x)
		there[x.id] = &fakeTexture{size: x.size, format: x.format}
	}
	r := rand.New(rand.NewPCG(3, 4))
	some := func() device.Texture { return all[r.IntN(len(all))] }
	client, server := &clientProgram{d: d, id: 77}, &fakeProgram{}
	program := func(id uint32) device.Program {
		if id != 77 {
			return nil
		}
		return server
	}
	rect := func() image.Rectangle {
		return image.Rectangle{Min: image.Pt(r.IntN(900)-300, r.IntN(900)-300), Max: image.Pt(r.IntN(900)-300, r.IntN(900)-300)}
	}
	for range 200 {
		f := &frame{f: &device.Frame{}}
		for range r.IntN(4) {
			f.f.Early = append(f.f.Early, device.Upload{Texture: some(), Rect: rect(), Offset: r.IntN(1 << 30)})
		}
		for range r.IntN(9) {
			switch r.IntN(4) {
			case 3:
				x := device.Run{Program: client, Target: some(), Repeat: r.Uint32(), Load: device.Load(r.IntN(3)), Ration: r.IntN(1 << 31), Block: r.IntN(1 << 20), Size: r.IntN(1 << 14)}
				for range r.IntN(5) {
					x.Textures = append(x.Textures, some())
				}
				f.f.Run(x)
			case 0:
				f.f.Ops = append(f.f.Ops, device.Op{Upload: device.Upload{Texture: some(), Rect: rect(), Offset: r.IntN(1 << 30)}})
			case 1:
				f.f.Copy(some(), image.Pt(r.IntN(99)-9, r.IntN(99)), some(), rect())
			case 2:
				p := f.f.Pass(some(), device.Load(r.IntN(3)), [4]float32{r.Float32(), 1, 0, r.Float32()})
				for range r.IntN(5) {
					w := device.Draw{
						Shader: device.Shader(r.IntN(int(device.NumShaders))), Clip: rect(), First: r.IntN(1 << 20), Count: r.IntN(1 << 20),
						Blend: device.Blend{Src: device.Factor(r.IntN(int(device.NumFactors))), Dst: device.Factor(r.IntN(int(device.NumFactors)))},
					}
					for i := range w.Textures {
						if r.IntN(2) == 0 {
							w.Textures[i] = some()
						}
					}
					for i := range w.Args {
						w.Args[i] = r.Uint32()
					}
					p.Draws = append(p.Draws, w)
				}
			}
		}
		var b Body
		f.encode(&b)
		got := &device.Frame{}
		read := &Reader{b: b[4*2*numStreams:]}
		if err := decode(read, got, func(id uint32) device.Texture { return there[id] }, program); err != nil {
			t.Fatal(err)
		}
		// Back to the client's textures, to compare.
		back := func(x device.Texture) device.Texture {
			for id, y := range there {
				if x == y {
					return all[id-1]
				}
			}
			return nil
		}
		for i := range got.Early {
			got.Early[i].Texture = back(got.Early[i].Texture)
		}
		for i := range got.Ops {
			o := &got.Ops[i]
			o.Upload.Texture, o.Copy.Dst, o.Copy.Src = back(o.Upload.Texture), back(o.Copy.Dst), back(o.Copy.Src)
			if o.Run != nil {
				if o.Run.Program != device.Program(server) {
					t.Fatal("another program")
				}
				o.Run.Program, o.Run.Target = client, back(o.Run.Target)
				for k, x := range o.Run.Textures {
					o.Run.Textures[k] = back(x)
				}
			}
			if o.Pass != nil {
				o.Pass.Target = back(o.Pass.Target)
				for j := range o.Pass.Draws {
					for k, x := range o.Pass.Draws[j].Textures {
						o.Pass.Draws[j].Textures[k] = back(x)
					}
				}
			}
		}
		if len(got.Early) != len(f.f.Early) || len(got.Early) > 0 && !reflect.DeepEqual(got.Early, f.f.Early) ||
			len(got.Ops) != len(f.f.Ops) || len(got.Ops) > 0 && !reflect.DeepEqual(got.Ops, f.f.Ops) {
			t.Fatalf("got  %+v %+v\nwant %+v %+v", got.Early, got.Ops, f.f.Early, f.f.Ops)
		}
		// A message that is cut short is an error, never a crash.
		if n := len(b) - 4*2*numStreams; n > 0 {
			short := &Reader{b: b[4*2*numStreams:][:r.IntN(n)]}
			if err := decode(short, &device.Frame{}, func(id uint32) device.Texture { return there[id] }, program); err == nil {
				t.Fatal("a short frame passed")
			}
		}
	}
}

// Whatever the driver does, wherever: the app learns of it soon, with the
// reason, and nothing waits for ever.
func TestDriverTrouble(t *testing.T) {
	quickly(t)
	why := map[string]string{
		"crash": "invalid memory address", "panic": "panic: the driver is sorry", "exit": "exit status 5", "hang": "it hadn't answered for", "lose": "the card fell out",
	}
	for _, where := range []string{"texture 2", "frame 3", "draw 3", "read 1", "order 1"} {
		for how, text := range why {
			t.Run(how+" "+where, func(t *testing.T) {
				if how == "hang" && where == "draw 3" {
					text = "the card hadn't drawn anything for"
				}
				if how == "lose" && where == "read 1" {
					t.Skip("a read that fails takes nothing along")
				}
				failed.Store(false)
				d := openFake(t, how+" "+where)
				woken := make(chan struct{}, 1)
				begin := time.Now()
				err := func() error {
					x, err := d.NewTexture(device.BGRA8, 100, 100, true)
					if err != nil {
						return err
					}
					for i := range 3 {
						k, err := paint(d, x, byte(i))
						if err != nil {
							return err
						}
						if _, err := d.Drawn(k, 1, func() { woken <- struct{}{} }); err != nil {
							return err
						}
						k.Wait(10 * time.Second)
					}
					if strings.HasPrefix(where, "frame") || strings.HasPrefix(where, "draw") {
						<-d.Lost()
						return d.Err()
					}
					if err := d.Read(x, image.Rect(0, 0, 10, 10), make([]byte, 400), 40); err != nil {
						return err
					}
					var b Body
					b.Text("hello")
					if _, err := d.call(FirstSystem, b); err != nil {
						return err
					}
					_, err = d.NewTexture(device.BGRA8, 100, 100, true)
					return err
				}()
				if took := time.Since(begin); took > 3*time.Second {
					t.Errorf("it took %v", took)
				}
				// A fault on Windows, on a processor with large registers
				// (AMX), can end the helper with this instead (golang/go#81238).
				if how == "crash" && runtime.GOOS == "windows" && err != nil && strings.Contains(err.Error(), "exception dispatched below goroutine stack bottom") {
					text = "exception dispatched below goroutine stack bottom"
				}
				if err == nil || !strings.Contains(err.Error(), text) {
					t.Errorf("%v, want %q", err, text)
				}
				if ended := errors.Is(err, ErrEnded); ended != (how != "lose") {
					t.Errorf("%v is ErrEnded: %v", err, ended)
				}
				if how == "lose" { // that comes after the answer
					select {
					case <-d.Lost():
					case <-time.After(5 * time.Second):
					}
				}
				select {
				case <-d.Lost():
				default:
					t.Error("the device isn't lost")
				}
				if Failed() != (how != "lose") {
					t.Errorf("Failed says %v", Failed())
				}
				if _, again := d.NewFrame(); again == nil || again.Error() != err.Error() {
					t.Errorf("a new frame: %v", again)
				}
				if _, again := d.NewTexture(device.R8, 1, 1, false); again == nil || again.Error() != err.Error() {
					t.Errorf("a new texture: %v", again)
				}
				if strings.HasPrefix(where, "frame") || strings.HasPrefix(where, "draw") {
					select {
					case <-woken:
					case <-time.After(5 * time.Second):
						t.Error("who waited for the frame wasn't woken")
					}
				}
			})
		}
	}
}

// Only the value that an app gives its helper makes a process one.
func TestWanted(t *testing.T) {
	for value, want := range map[string]bool{"": false, "off": false, "0": false, "3": false, "3,": false, "a,b": false, "3,4": true, "624,632": true} {
		t.Setenv(variable, value)
		if got := Wanted(); got != want {
			t.Errorf("%q: %v", value, got)
		}
	}
}

// Errors after which the driver goes on don't end the helper.
func TestErrorsGoOn(t *testing.T) {
	d := openFake(t, "fail texture 2")
	x := texture8(t, d, 10, 10)
	if _, err := d.NewTexture(device.BGRA8, 10, 10, true); err == nil || !strings.Contains(err.Error(), "fail texture 2") || d.Err() != nil {
		t.Errorf("%v, and the device: %v", err, d.Err())
	}
	texture8(t, d, 10, 10)
	if _, err := d.NewTexture(device.BGRA8, 5001, 1, false); err == nil {
		t.Error("a texture that is too large")
	}
	// Mistakes are found in the app.
	f, err := d.NewFrame()
	if err != nil {
		t.Fatal(err)
	}
	f.Upload(x, image.Rect(5, 5, 11, 6), false)
	if _, err := d.Submit(f); err == nil || d.Err() != nil {
		t.Errorf("an upload beside the texture: %v, and the device: %v", err, d.Err())
	}
	if _, err := d.Submit(f); err == nil {
		t.Error("a frame twice")
	}
	x.Free()
	x.Free()
	if _, err := paint(d, x, 1); err == nil || d.Err() != nil {
		t.Errorf("a freed texture: %v, and the device: %v", err, d.Err())
	}
}

// Errors of Open say what to expect of the next one.
func TestOpenErrors(t *testing.T) {
	quickly(t)
	t.Setenv(fakeVariable, "1")
	for name, kind := range map[string]Kind{"fail open 1": Plain, "away open 1": Away, "passing open 1": Passing} {
		d, err := Open(Options{Name: name})
		var e *Error
		if d != nil || !errors.As(err, &e) || e.Kind != kind || errors.Is(err, ErrStart) {
			t.Errorf("%s: %v (%+v)", name, err, e)
		}
	}
	for _, name := range []string{"crash open 1", "hang open 1"} {
		begin := time.Now()
		if d, err := Open(Options{Name: name}); d != nil || !errors.Is(err, ErrEnded) || errors.Is(err, ErrStart) || time.Since(begin) > 5*time.Second {
			t.Errorf("%s: %v after %v", name, err, time.Since(begin))
		}
	}
}

// Without a helper there is nothing against the driver in the app.
func TestNoStart(t *testing.T) {
	for how, text := range map[string]string{"quits": "the app only runs once", "another": "was changed", "silent": "said nothing"} {
		t.Setenv(fakeVariable, how)
		p, err := start(time.Second)
		if p != nil || err == nil || !strings.Contains(err.Error(), text) {
			t.Errorf("%s: %v", how, err)
		}
	}
	t.Setenv(fakeVariable, "quits")
	failed.Store(false)
	if d, err := Open(Options{}); d != nil || !errors.Is(err, ErrStart) || errors.Is(err, ErrEnded) || Failed() {
		t.Errorf("Open: %v, Failed: %v", err, Failed())
	}
	// A program that isn't the app any more isn't started at all.
	other, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func(o os.FileInfo) { origin = o }(origin)
	origin = other
	if d, err := Open(Options{}); d != nil || !errors.Is(err, ErrStart) || !errors.Is(err, errChanged) {
		t.Errorf("Open: %v", err)
	}
}

// A separate helper is another program, but of the same radgo and Go.
func TestSameVersion(t *testing.T) {
	first, rest, _ := strings.Cut(version(), "\n")
	if rest == "" {
		t.Error("the version doesn't say what the program is made of")
	}
	for _, c := range []struct {
		helper        string
		own, separate bool
	}{
		{first + "\n" + rest, true, true},
		{first + "\nanother program", false, true},
		{first + ".1\n" + rest, false, false},
		{"", false, false},
	} {
		if got := sameVersion(c.helper, false); got != c.own {
			t.Errorf("%q as the app's own program: %v", c.helper, got)
		}
		if got := sameVersion(c.helper, true); got != c.separate {
			t.Errorf("%q as another program: %v", c.helper, got)
		}
	}
	const path = "git.radon.win/radon/radgo"
	dep := func(m debug.Module) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "app", Version: "v9"}, Deps: []*debug.Module{{Path: "x", Version: "v8"}, &m}}
	}
	for want, i := range map[string]*debug.BuildInfo{
		"v1.2.0": dep(debug.Module{Path: path, Version: "v1.2.0"}),
		"v1.2.1": dep(debug.Module{Path: path, Version: "v1.2.0", Replace: &debug.Module{Path: "y", Version: "v1.2.1"}}),
		"v1.2.2": {Main: debug.Module{Path: path, Version: "v1.2.2"}},
		"v1.2.3": {Main: debug.Module{Path: path, Version: "v1.2.3+dirty"}},
		"":       nil,
	} {
		if got := radgo(i); got != want {
			t.Errorf("version %q, want %q", got, want)
		}
	}
}

// A driver that takes its time isn't one that hangs, and the app doesn't
// wait for it to take a frame.
func TestSlow(t *testing.T) {
	d := openFake(t, "slow frame 2")
	x := texture8(t, d, 10, 10)
	var last device.Ticket
	begin := time.Now()
	for i := range byte(5) {
		var err error
		if last, err = paint(d, x, i); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(begin); took > 150*time.Millisecond {
		t.Errorf("Submit waits: %v", took)
	}
	if err := d.Taken(last, 20*time.Millisecond); !errors.Is(err, device.ErrBusy) {
		t.Errorf("Taken: %v", err)
	}
	if last.Done() || last.Wait(20*time.Millisecond) {
		t.Error("the last frame is done")
	}
	if !last.Wait(10*time.Second) || d.Taken(last, time.Second) != nil || d.Err() != nil {
		t.Errorf("the last frame isn't done: %v", d.Err())
	}
}

// While frames follow each other the app doesn't have to ask what is drawn,
// and it learns of the last one all the same.
func TestDrawnUnasked(t *testing.T) {
	d := openFake(t, "")
	x := texture8(t, d, 10, 10)
	state := func() (sent, drawn, asked uint64) {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.sent, d.drawn, d.asked
	}
	begin := time.Now()
	late := func() {
		if time.Since(begin) > 10*time.Second {
			t.Helper()
			t.Fatal("the app doesn't learn what is drawn")
		}
	}
	// The app does ask when the card is behind.
	for n := 0; n < 20; late() {
		k, err := paint(d, x, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Taken(k, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if _, drawn, asked := state(); drawn > asked {
			n++
		}
	}
	for begin = time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if sent, drawn, _ := state(); sent == drawn {
			break
		}
		late()
	}
}

// When the card is behind, Ready says so and calls back, and NewFrame waits.
func TestBehind(t *testing.T) {
	// Not quickly: its limit is only a little longer than the slow draw, and
	// a busy machine would take the card for a hung one.
	d := openFake(t, "slow draw 1")
	d.mu.Lock()
	d.lim.slot = 50 * time.Millisecond
	d.mu.Unlock()
	x := texture8(t, d, 10, 10)
	woken := make(chan int, 10)
	for i := range maxFlying + extra {
		ok, err := d.Ready("me", func() { woken <- i })
		if ok != (i < maxFlying) || err != nil {
			t.Fatalf("%d: Ready = %v, %v", i, ok, err)
		}
		if _, err := paint(d, x, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.NewFrame(); !errors.Is(err, device.ErrBusy) {
		t.Errorf("NewFrame: %v", err)
	}
	select {
	case <-woken:
	case <-time.After(5 * time.Second):
		t.Fatal("not woken")
	}
	for ok := false; !ok; time.Sleep(time.Millisecond) {
		var err error
		if ok, err = d.Ready("me", nil); err != nil {
			t.Fatal(err)
		}
	}
	f, err := d.NewFrame()
	if err != nil {
		t.Fatal(err)
	}
	d.Drop(f)
	d.Drop(f)
}

// Memory that large frames needed is given back, also when many of them were
// under way at once and small ones follow one by one.
func TestMemoryShrinks(t *testing.T) {
	d := openFake(t, "")
	d.lim.texture = time.Minute // the machine may be busy
	x := texture8(t, d, 2000, 1000)
	var fs []*device.Frame
	for range 4 {
		f, err := d.NewFrame()
		if err != nil {
			t.Fatal(err)
		}
		f.Upload(x, image.Rect(0, 0, 2000, 1000), false)
		fs = append(fs, f)
	}
	for _, f := range fs {
		k, err := d.Submit(f)
		if err != nil {
			t.Fatal(err)
		}
		if f == fs[len(fs)-1] {
			k.Wait(10 * time.Second)
		}
	}
	small := texture8(t, d, 10, 10)
	for range 2 * often {
		k, err := paint(d, small, 1)
		if err != nil {
			t.Fatal(err)
		}
		k.Wait(10 * time.Second)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	held := 0
	for _, f := range d.free {
		held += f.held()
	}
	if len(d.free) != 4 || held > 2*large {
		t.Errorf("%d frames hold %d bytes", len(d.free), held)
	}
}

// So it is when nothing follows a large frame.
func TestMemoryAtRest(t *testing.T) {
	d := openFake(t, "")
	d.mu.Lock()
	d.lim.texture, d.restIn = time.Minute, 50*time.Millisecond
	d.mu.Unlock()
	x := texture8(t, d, 2000, 1000)
	k, err := paint(d, x, 1)
	if err != nil {
		t.Fatal(err)
	}
	k.Wait(10 * time.Second)
	held := func() (n int) {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, f := range d.free {
			n += f.held()
		}
		return n
	}
	for end := time.Now().Add(10 * time.Second); held() > large; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the frame still holds %d bytes", held())
		}
	}
	// It can be used again.
	if k, err = paint(d, x, 2); err != nil {
		t.Fatal(err)
	}
	k.Wait(10 * time.Second)
	pix := make([]byte, 4)
	if err := d.Read(x, image.Rect(1999, 999, 2000, 1000), pix, 4); err != nil || pix[0] != 2 {
		t.Errorf("%v %v", pix, err)
	}
}

// Freed textures are given back without another frame: the driver is asked to.
func TestFreeAtRest(t *testing.T) {
	d := openFake(t, "lose idle 1")
	texture8(t, d, 10, 10).Free()
	for end := time.Now().Add(10 * time.Second); d.Err() == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the driver wasn't asked")
		}
	}
	if err := d.Err(); !strings.Contains(err.Error(), "fell out") {
		t.Error(err)
	}
}

// The helper can end at any time.
func TestKilledAnywhere(t *testing.T) {
	for i := range 40 {
		d := openFake(t, "")
		stop := time.AfterFunc(time.Duration(i)*100*time.Microsecond, d.Kill)
		var err error
		for n := 0; err == nil; n++ {
			var x device.Texture
			if x, err = d.NewTexture(device.BGRA8, 100+n%9, 100, true); err != nil {
				break
			}
			if _, err = paint(d, x, 1); err == nil && n%3 == 0 {
				err = d.Read(x, image.Rect(0, 0, 9, 9), make([]byte, 9*9*4), 9*4)
			}
			x.Free()
		}
		stop.Stop()
		if !errors.Is(err, ErrEnded) {
			t.Fatalf("%d: %v", i, err)
		}
		d.Close()
	}
}

// Closing at any time leaves nothing behind, and frames count as done.
func TestClose(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := range 20 {
		d := openFake(t, "slow draw 1")
		x := texture8(t, d, 100, 100)
		k, err := paint(d, x, 1)
		if err != nil {
			t.Fatal(err)
		}
		held, err := d.NewFrame()
		if err != nil {
			t.Fatal(err)
		}
		held.Upload(x, image.Rect(0, 0, 100, 100), true)
		time.Sleep(time.Duration(i) * time.Millisecond)
		begin := time.Now()
		d.Close()
		// The race detector has every program sleep a second at its end.
		if took := time.Since(begin); took > 1500*time.Millisecond {
			t.Errorf("Close took %v", took)
		}
		if !k.Done() {
			t.Error("a frame isn't done")
		}
		clear(held.Upload(x, image.Rect(0, 0, 100, 100), true)) // the memory is still there
		d.Drop(held)
		x.Free()
	}
	for end := time.Now().Add(10 * time.Second); runtime.NumGoroutine() > before; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			b := make([]byte, 1<<20)
			t.Fatalf("%d goroutines, %d before\n%s", runtime.NumGoroutine(), before, b[:runtime.Stack(b, true)])
		}
	}
}

// Several goroutines can use a device at once.
func TestAtOnce(t *testing.T) {
	d := openFake(t, "")
	var wait sync.WaitGroup
	for g := range byte(6) {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for i := range byte(60) {
				x, err := d.NewTexture(device.BGRA8, 40, 30, true)
				if err != nil {
					t.Error(err)
					return
				}
				_, err = paint(d, x, g<<4+i&15)
				for errors.Is(err, device.ErrBusy) { // the machine has other work
					time.Sleep(time.Millisecond)
					_, err = paint(d, x, g<<4+i&15)
				}
				if err != nil {
					t.Error(err)
					return
				}
				got := make([]byte, 40*30*4)
				if err := d.Read(x, image.Rect(0, 0, 40, 30), got, 160); err != nil {
					t.Error(err)
					return
				}
				if slices.ContainsFunc(got, func(b byte) bool { return b != g<<4+i&15 }) {
					t.Error("another's pixels")
				}
				x.Free()
			}
		}()
	}
	wait.Wait()
}

func BenchmarkFrame(b *testing.B) {
	d := openFake(b, "")
	x := texture8(b, d, 64, 64)
	for b.Loop() {
		k, err := paint(d, x, 1)
		if err != nil {
			b.Fatal(err)
		}
		k.Wait(time.Second)
	}
}
