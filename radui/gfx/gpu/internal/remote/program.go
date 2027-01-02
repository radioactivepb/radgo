//go:build linux || windows || (darwin && arm64)

package remote

import (
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

// clientProgram is a [device.Program] in the helper.
type clientProgram struct {
	device.Making
	d      *Device
	id     uint32 // never 0, and never used again
	format device.Format

	// Guarded by d.mu.
	limit *time.Timer // until the driver has to have made it
	freed bool
}

// maxCode is the most bytes that the code of a program can have.
const maxCode = 16 << 20

var errHangs = errors.New("remote: the driver doesn't get done with the program")

// NewProgram implements [device.Device]. The helper makes programs beside its
// other work. It isn't ended when that takes long: only this program is given
// up then.
func (d *Device) NewProgram(code []byte, f device.Format) (device.Program, error) {
	if d.info.Programs == device.NoPrograms || len(code) == 0 || len(code) > maxCode || !d.info.Has(f) {
		return nil, errors.New("remote: a program that can't be made")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	d.numbers++
	p := &clientProgram{d: d, id: d.numbers, format: f, Making: device.NewMaking()}
	d.programs[p.id] = p
	p.limit = time.AfterFunc(d.lim.program, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		p.finish(errHangs)
	})
	var b Body
	b.U32(p.id, uint32(f))
	b.Text(string(code))
	d.post(opProgram, b)
	return p, nil
}

// finish notes what became of the program. d.mu is held.
func (p *clientProgram) finish(err error) {
	if !p.Made() {
		p.limit.Stop()
		p.Finish(err)
	}
}

func (p *clientProgram) Free() {
	d := p.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if p.freed {
		return
	}
	p.freed = true
	p.finish(errors.New("remote: the program was freed"))
	delete(d.programs, p.id)
	var b Body
	b.U32(p.id)
	d.post(opFreeProgram, b)
}

// programMade gets what became of a program. d.mu is held.
func (d *Device) programMade(r *Reader) {
	p, err := d.programs[r.U32()], r.Err()
	if p != nil { // else it was freed
		p.finish(err)
	}
}

// usable is for device.Frame.Check. d.mu is held.
func (d *Device) usable(p device.Program, f device.Format) bool {
	x, ok := p.(*clientProgram)
	return ok && x.d == d && !x.freed && x.format == f && x.Made() && x.Err() == nil
}

func encodeRun(b *Body, r *device.Run) {
	b.U32(r.Program.(*clientProgram).id, number(r.Target), r.Repeat)
	b.U32(uint32(r.Load))
	b.Int(r.Ration, r.Block, r.Size, len(r.Textures))
	for _, t := range r.Textures {
		b.U32(number(t))
	}
}

func decodeRun(r *Reader, texture func(uint32) device.Texture, program func(uint32) device.Program) device.Run {
	x := device.Run{Program: program(r.U32()), Target: texture(r.U32()), Repeat: r.U32(), Load: device.Load(r.U32()), Ration: r.Int(), Block: r.Int(), Size: r.Int()}
	for range r.count(4) {
		x.Textures = append(x.Textures, texture(r.U32()))
	}
	return x
}

// serverProgram is a program that the helper has.
type serverProgram struct {
	device.Program
	count int // of the last run that was timed, as the app knows it
}

// program carries out opProgram.
func (s *Server) program(r *Reader) error {
	id, f, code := r.U32(), device.Format(r.U32()), r.Text()
	say := func(err error) {
		var b Body
		b.U32(id)
		b.Err(err, nil)
		s.say(sayProgram, b)
	}
	if r.Over || s.programs[id] != nil {
		return fmt.Errorf("a program that makes no sense")
	}
	p, err := s.dev.NewProgram([]byte(code), f)
	if err != nil {
		say(err)
		return nil
	}
	s.programs[id] = &serverProgram{Program: p}
	go func() {
		<-p.Done()
		say(p.Err())
	}()
	return nil
}

// times adds how long programs took, of those that were timed again.
func (s *Server) times(b *Body) {
	at, n := len(*b), uint32(0)
	b.U32(0)
	for id, p := range s.programs {
		t := p.Took()
		if t.Count == p.count {
			continue
		}
		p.count = t.Count
		n++
		b.U32(id, uint32(t.Pixels), uint32(t.Ration), uint32(t.Short), uint32(t.Count))
		b.U64(uint64(t.Time))
	}
	var count Body
	count.U32(n)
	copy((*b)[at:], count)
}

// gotTimes is the app's side of times. d.mu is held.
func (d *Device) gotTimes(r *Reader) {
	for range r.count(28) {
		p := d.programs[r.U32()]
		t := shade.Took{Pixels: int(r.U32()), Ration: int(r.U32()), Short: int(r.U32()), Count: int(r.U32()), Time: time.Duration(r.U64())}
		if p != nil && t.Pixels > 0 && t.Time > 0 {
			p.SetTook(t)
		}
	}
}
