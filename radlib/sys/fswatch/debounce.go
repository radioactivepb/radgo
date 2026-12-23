package fswatch

import (
	"container/list"
	"sync"
	"time"
)

// maxPending is the most paths the debouncer holds at once. Past it the
// longest-held path is delivered early, and a backend that keeps adding
// waits for room, as it waits for a full Events channel.
const maxPending = 1 << 14

// debouncer holds events per path until the path is quiet (Options.Debounce).
type debouncer struct {
	w     *Watcher
	quiet time.Duration
	kick  chan struct{} // wakes run: something to deliver may have changed

	mu     sync.Mutex
	room   *sync.Cond // signalled when held paths are delivered
	byName map[string]*pend
	order  list.List // of *pend, least recently touched first

	added func(name string, at time.Time) // for tests: sees each add
}

// pend is what the debouncer knows about one path during a burst.
type pend struct {
	name string
	el   *list.Element
	last time.Time // when its latest event came

	born   bool // its first event was a Create: it did not exist, as far as we know
	wasDir bool // when not born: whether it was a directory before the burst
	exists bool // after its latest event

	replaced bool   // not born, but removed or renamed away and created again
	endOp    Op     // Remove or Rename, while !exists
	op       Op     // Write and Chmod seen since it was (re)created or since the burst began
	isDir    bool   // latest IsDir
	from     string // From of the Create that made the current (or, once renamed away, the last) file
	fromIgn  bool   // from is ignored
	viaTemp  bool   // the current file was renamed from a path born in this burst
	ignored  bool   // Ignore drops its events
}

func newDebouncer(w *Watcher, quiet time.Duration) *debouncer {
	d := &debouncer{w: w, quiet: quiet, kick: make(chan struct{}, 1), byName: map[string]*pend{}}
	d.room = sync.NewCond(&d.mu)
	return d
}

func (d *debouncer) poke() {
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// wake releases an add waiting for room; Close calls it after closing done.
func (d *debouncer) wake() {
	d.mu.Lock()
	d.room.Broadcast()
	d.mu.Unlock()
}

// add records one event from a backend.
func (d *debouncer) add(ev Event, ignored, fromIgn bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := d.byName[ev.Name]
	if p == nil {
		p = &pend{name: ev.Name}
		p.el = d.order.PushBack(p)
		d.byName[ev.Name] = p
		if d.order.Len() == 1 {
			d.poke()
		}
	} else {
		d.order.MoveToBack(p.el)
	}
	first := p.last.IsZero()
	p.last = time.Now()
	if d.added != nil {
		d.added(ev.Name, p.last)
	}
	p.ignored = ignored
	switch {
	case ev.Op&Create != 0:
		if first {
			p.born = true
		} else if !p.exists && !p.born {
			p.replaced = true
		}
		if !p.exists || first {
			p.op = 0
		}
		p.exists, p.isDir = true, ev.IsDir
		p.from, p.fromIgn, p.viaTemp = ev.From, fromIgn, false
		if src := d.byName[ev.From]; ev.From != "" && src != nil && src.born && !src.exists {
			if src.from != "" && src.from != ev.Name {
				// src was itself renamed here from a path that existed
				// before the burst (a->b->c): the pair is that path's
				// (#569).
				p.from, p.fromIgn = src.from, src.fromIgn
			} else {
				// The "write a temporary file, rename it over the
				// target" save: src was created in this burst and
				// renamed here. (Or a->b->a: a was changed.)
				p.from, p.fromIgn, p.viaTemp = "", false, true
			}
		}
	case ev.Op&(Remove|Rename) != 0:
		if first {
			p.wasDir = ev.IsDir
		}
		p.exists, p.isDir = false, ev.IsDir
		p.endOp = Rename
		if ev.Op&Remove != 0 {
			p.endOp = Remove
		}
		p.op, p.viaTemp = 0, false
		if ev.Op&Remove != 0 {
			p.from, p.fromIgn = "", false
		} // renamed away: keep from, for a Create renamed from here
	default:
		if first {
			p.wasDir = ev.IsDir
			p.exists = true
		}
		p.op |= ev.Op & (Write | Chmod)
		p.isDir = ev.IsDir
	}
	for d.order.Len() > maxPending {
		select {
		case <-d.w.done:
			return
		default:
		}
		d.poke()
		d.room.Wait()
	}
}

// events turns what is known about a path into the events to deliver:
// none, one, or a removal and a creation.
func (p *pend) events() []Event {
	if p.ignored {
		return nil
	}
	if !p.exists {
		if p.born {
			return nil // created and gone again within the burst
		}
		return []Event{{Name: p.name, Op: p.endOp, IsDir: p.isDir}}
	}
	if !p.born && !p.replaced {
		if p.op == 0 {
			return nil
		}
		return []Event{{Name: p.name, Op: p.op, IsDir: p.isDir}}
	}
	from := p.from
	if p.fromIgn {
		from = ""
	}
	create := Event{Name: p.name, Op: Create, IsDir: p.isDir, From: from}
	if p.replaced && (p.wasDir || p.isDir) {
		// A directory replaced, or a change between file and directory:
		// keep both halves, since watches and listings depend on them.
		return []Event{{Name: p.name, Op: p.endOp, IsDir: p.wasDir}, create}
	}
	if p.isDir {
		return []Event{create}
	}
	if p.viaTemp || (p.replaced && from == "") {
		return []Event{{Name: p.name, Op: Write}}
	}
	return []Event{create}
}

// run delivers each path once it has been quiet long enough.
func (d *debouncer) run() {
	defer d.w.wg.Done()
	t := time.NewTimer(time.Hour)
	t.Stop()
	for {
		d.mu.Lock()
		now := time.Now()
		var out []Event
		wait := time.Duration(-1)
		for e := d.order.Front(); e != nil; e = d.order.Front() {
			p := e.Value.(*pend)
			if age := now.Sub(p.last); age < d.quiet && d.order.Len() <= maxPending {
				wait = d.quiet - age
				break
			}
			d.order.Remove(e)
			delete(d.byName, p.name)
			out = append(out, p.events()...)
		}
		d.room.Broadcast()
		d.mu.Unlock()
		for _, ev := range out {
			if !d.w.send(ev) {
				return
			}
		}
		if len(out) > 0 {
			continue // sending took time: look again before waiting
		}
		if wait >= 0 {
			t.Reset(wait)
		}
		select {
		case <-t.C:
		case <-d.kick:
		case <-d.w.done:
			t.Stop()
			return
		}
		t.Stop()
	}
}
