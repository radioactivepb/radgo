//go:build linux || windows || (darwin && arm64)

package remote

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// System is what the helper does differently on each system.
type System struct {
	// Open opens the card.
	Open func(Options) (device.Device, error)
	// Kind says what follows from an error of Open. Nil means Plain.
	Kind func(error) Kind
	// Order carries out an order of the system's own, from FirstSystem on,
	// and adds to the answer. After an error the app either goes on, if it
	// waits for the answer, or takes the card for lost.
	Order func(s *Server, op Op, r *Reader, answer *Body) error
}

// Wanted reports whether this process is to be a helper. A value that inherit
// doesn't give is ignored: somebody may have meant RADUI_GPU_HELPER, and would
// have an app that doesn't start.
func Wanted() bool {
	in, out, _ := strings.Cut(os.Getenv(variable), ",")
	_, err := strconv.ParseUint(in, 10, 64)
	_, err2 := strconv.ParseUint(out, 10, 64)
	return err == nil && err2 == nil
}

// preparer is a card that can ready itself for targets of a format, step by
// step: frames come in between.
type preparer interface {
	PrepareOne(f device.Format, n int) (more bool, err error)
}

// Server is the helper's side.
type Server struct {
	sys      System
	link     *link
	out      *os.File
	sayMu    sync.Mutex
	dev      device.Device
	textures map[uint32]device.Texture
	memories map[uint32]*memory
	programs map[uint32]*serverProgram
	last     device.Ticket
	freed    bool      // a texture, since the last frame
	lost     sync.Once // has been said

	mu     sync.Mutex
	flying []device.Ticket // of frames that the card hasn't drawn, as far as known
	drawn  uint64          // the number of those before
	wanted uint64          // up to which the app wants to be told
	want   chan struct{}   // that has changed
}

// Serve is the helper. It ends the process when the app has ended or has no
// more use for it.
func Serve(sys System) {
	if err := serve(sys); err != nil {
		fmt.Fprintln(os.Stderr, "radgo gpu helper:", err)
		exit(1)
	}
	exit(0)
}

func serve(sys System) error {
	in, out, err := inherited(os.Getenv(variable))
	if err != nil {
		return err
	}
	os.Unsetenv(variable) // a program that a driver starts is no helper
	leaveAlone()
	s := &Server{sys: sys, out: out, textures: map[uint32]device.Texture{}, memories: map[uint32]*memory{}, programs: map[uint32]*serverProgram{}, want: make(chan struct{}, 1)}
	var hello Body
	hello.Text(version())
	s.say(sayHello, hello)
	if s.link, err = accept(); err != nil {
		return err
	}
	defer s.link.close()
	orders := make(queue, 1)
	orders <- nil
	more := make(chan struct{}, 1)
	go func() {
		defer func() {
			close(more)
			// The app is gone or wants no more. Nothing keeps the helper
			// here, not even a driver that hangs.
			time.Sleep(endLimit / 2)
			exit(0)
		}()
		for {
			op, body, err := readMessage(in, maxOrder)
			if err != nil {
				return
			}
			orders <- append(<-orders, order{op, body})
			select {
			case more <- struct{}{}:
			default:
			}
		}
	}()
	go s.watch()
	for range more {
		list := <-orders
		orders <- nil
		for _, o := range list {
			if err := s.do(o); err != nil {
				return err
			}
		}
		if s.freed && s.dev != nil {
			// The next frame may be long in coming.
			s.freed = false
			if d, ok := s.dev.(interface{ Idle() (bool, error) }); ok {
				if _, err := d.Idle(); err != nil {
					s.sayLost(err)
				}
			}
		}
	}
	if s.dev != nil {
		s.dev.Close()
	}
	return nil
}

type order struct {
	op   Op
	body []byte
}

// queue holds the orders that wait, as many as there are: whoever reads them
// has to notice when the app ends, whatever the driver does.
type queue chan []order

// say sends a message to the app. If that is gone, the goroutine that reads
// finds out.
func (s *Server) say(op Op, body Body) {
	b := appendMessage(nil, op, body)
	s.sayMu.Lock()
	defer s.sayMu.Unlock()
	_, _ = s.out.Write(b)
}

func (s *Server) answer(err error, rest Body) {
	var b Body
	b.Err(err, nil)
	if err == nil {
		b = append(b, rest...)
	}
	s.say(sayAnswer, b)
}

// Device returns the open card.
func (s *Server) Device() device.Device { return s.dev }

// Last returns the ticket of the last frame.
func (s *Server) Last() device.Ticket { return s.last }

// Texture returns the texture with a number that the app gave it, or nil.
func (s *Server) Texture(n uint32) device.Texture { return s.textures[n] }

// SetTexture gives a texture a number that the app has chosen. The app frees
// it.
func (s *Server) SetTexture(n uint32, t device.Texture) { s.textures[n] = t }

// do carries out an order. An error is one of the app's, not of the driver.
func (s *Server) do(o order) error {
	r := &Reader{b: o.body}
	if s.dev == nil && o.op != opOpen {
		return errors.New("an order before the card is open")
	}
	switch o.op {
	case opOpen:
		s.open(r)
	case opMemory:
		id, n, token := r.U32(), r.U64(), r.U64()
		h, err := s.link.take(token)
		if err != nil {
			return err
		}
		m, err := openMemory(h, int(n))
		if err != nil {
			return err
		}
		s.memories[id] = m
	case opForget:
		id := r.U32()
		m := s.memories[id]
		if m == nil {
			return errors.New("no such memory")
		}
		delete(s.memories, id)
		if d, ok := s.dev.(device.Importer); ok {
			d.Forget(m.bytes())
		}
		m.close()
	case opTexture:
		id, format, w, h, target := r.U32(), device.Format(r.U32()), r.Int(), r.Int(), r.Bool()
		t, err := s.dev.NewTexture(format, w, h, target)
		if err == nil {
			s.textures[id] = t
		}
		s.answer(err, nil)
	case opFree:
		id := r.U32()
		if t := s.textures[id]; t != nil {
			t.Free()
			delete(s.textures, id)
			s.freed = true
		}
	case opProgram:
		if err := s.program(r); err != nil {
			return err
		}
	case opFreeProgram:
		id := r.U32()
		if p := s.programs[id]; p != nil {
			p.Free()
			delete(s.programs, id)
			s.freed = true
		}
	case opFrame:
		t, err := s.frame(r)
		var b Body
		if err == nil {
			s.freed = false
			s.last = t
			n, _ := s.look(t)
			b.U64(n)
			s.times(&b)
		}
		s.answer(err, b)
	case opRead:
		t, m, area := s.textures[r.U32()], s.memories[r.U32()], r.Rect()
		if t == nil || m == nil {
			return errors.New("a read of nothing")
		}
		s.answer(s.dev.Read(t, area, m.bytes(), area.Dx()*t.Format().Size()), nil)
	case opPrepare:
		f, n := device.Format(r.U32()), r.Int()
		d, ok := s.dev.(preparer)
		more, err := false, error(nil)
		if ok {
			more, err = d.PrepareOne(f, n)
		}
		var b Body
		b.Bool(more)
		s.answer(err, b)
	case opTell:
		n := r.U64()
		s.mu.Lock()
		s.wanted = max(s.wanted, n)
		s.mu.Unlock()
		select {
		case s.want <- struct{}{}:
		default:
		}
	default:
		if o.op < FirstSystem || s.sys.Order == nil {
			return fmt.Errorf("what does %d mean", o.op)
		}
		var b Body
		err := s.sys.Order(s, o.op, r, &b)
		s.answer(err, b)
	}
	if r.Over {
		return fmt.Errorf("order %d says too little", o.op)
	}
	if s.dev != nil {
		// The app has the error of its order, but only this says that all
		// others will fail too.
		if err := s.dev.Err(); err != nil {
			s.sayLost(err)
		}
	}
	return nil
}

func (s *Server) sayLost(err error) {
	s.lost.Do(func() {
		var b Body
		b.Err(err, nil)
		s.say(sayLost, b)
	})
}

func (s *Server) open(r *Reader) {
	o := Options{Software: r.Bool()}
	if r.Bool() {
		o.Log = func(line string) {
			var b Body
			b.Text(cut(line))
			s.say(sayLog, b)
		}
	}
	o.Name, o.Had = r.Text(), r.Bool()
	d, err := s.sys.Open(o)
	var b Body
	b.Err(err, s.sys.Kind)
	if err == nil {
		s.dev = d
		i := d.Info()
		b.Text(cut(i.Name))
		b.Bool(i.Software)
		b.Int(i.MaxTexture)
		b.Bool(i.DualSource)
		b.U32(i.Missing, uint32(i.Programs))
		b = append(b, i.Card[:]...)
	}
	s.say(sayAnswer, b)
}

// frame has the driver draw a frame.
func (s *Server) frame(r *Reader) (device.Ticket, error) {
	f, err := s.dev.NewFrame()
	if err != nil {
		return nil, err
	}
	if err := s.fill(r, f); err != nil {
		s.dev.Drop(f)
		return nil, err
	}
	t, err := s.dev.Submit(f)
	if d, ok := s.dev.(interface {
		Taken(device.Ticket, time.Duration) error
	}); ok && err == nil {
		err = d.Taken(t, 0) // Metal only then has the frame. The app decides how long is too long
	}
	return t, err
}

func (s *Server) fill(r *Reader, f *device.Frame) error {
	for i, to := range streams(f) {
		id, n := r.U32(), int(r.U32())
		var mem []byte
		if id != 0 {
			m := s.memories[id]
			if m == nil || n > len(m.bytes()) {
				return errors.New("remote: a frame from memory that isn't there")
			}
			mem = m.bytes()
		}
		if d, ok := s.dev.(device.Importer); ok {
			if err := d.Import(f, i, mem, n); err != nil {
				return err
			}
		} else if n > 0 {
			_, b := to.Append(n)
			copy(b, mem)
		}
	}
	missing := false
	err := decode(r, f, func(id uint32) device.Texture {
		t := s.textures[id]
		missing = missing || t == nil
		return t
	}, func(id uint32) device.Program {
		if p := s.programs[id]; p != nil {
			return p.Program
		}
		missing = true
		return nil
	})
	if err == nil && missing {
		err = errors.New("remote: a frame with a texture or program that isn't there")
	}
	return err
}

// look returns how many frames the card has drawn. A new one is added to
// those that it looks for. It has said what the error is.
func (s *Server) look(added ...device.Ticket) (drawn uint64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flying = append(s.flying, added...)
	for len(s.flying) > 0 {
		t := s.flying[0]
		if !t.Done() { // first, or it could fail between the looks at errors and at this
			break
		}
		err := s.dev.Err()
		if d, ok := s.dev.(interface {
			Drawn(t device.Ticket, caller any, wake func()) (bool, error)
		}); ok && err == nil {
			_, err = d.Drawn(t, s, nil) // which looks how it went
		}
		if err != nil {
			s.sayLost(err)
			return s.drawn, err
		}
		s.drawn++
		s.flying[0] = nil
		s.flying = s.flying[1:]
	}
	return s.drawn, nil
}

// watch tells the app when the frames are drawn that it asked about. For the
// others it is enough that the answer to a later one says so: a wait for the
// card costs more than all the rest that the helper does for a frame, since
// the runtime looks every 20 µs after a thread that waits in the system.
func (s *Server) watch() {
	for range s.want {
		for {
			s.mu.Lock()
			var t device.Ticket
			if s.drawn < s.wanted && len(s.flying) > 0 {
				t = s.flying[0]
			}
			s.mu.Unlock()
			if t == nil {
				break
			}
			for !t.Wait(time.Second) {
				// The app decides how long is too long.
			}
			n, err := s.look()
			if err != nil {
				return
			}
			var b Body
			b.U64(n)
			s.say(sayDrawn, b)
		}
	}
}
