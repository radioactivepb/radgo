package shade

// An effect's loops can suddenly run a thousand times more often than in the
// frame before, when a uniform changes. A graphics card has no way to stop
// halfway: it would be at work on that frame for seconds, or the driver would
// give up all that the app has on the card. So on a card each pixel has a
// ration of work. The turns of the loops are taken off it, and when it is used
// up, all loops end, and the pixel stays as it was. Loops in loops can take that
// much once more for each that is around them, until they notice.
//
// How much a turn is gets worked out here, in the units of [MaxCost], more or
// less. Loops that are always short count for what is around them, so that
// they cost nothing extra.

// Work is how much an effect has to do for a pixel.
type Work struct {
	Least int // what every pixel takes at least
	Base  int // what the ration doesn't count
	Most  int // with all that it counts; a ration above that is no limit
	// Counted says that some of it is counted.
	Counted bool
}

// Enough is a ration without a limit.
const Enough = 1<<31 - 1

const (
	turnWork  = 6       // of a loop itself, in each turn
	shortLoop = 256     // work of a loop that isn't counted
	muchWork  = 1 << 28 // where adding up ends
	// A program that never takes more isn't counted at all. A large window full
	// of it is some tenths of a second for the slowest of cards.
	harmless = 1 << 14
)

// Work returns how much the effect has to do.
func (p *Program) Work() Work { return p.work }

// Limit sets the ration of each pixel in the numbers that [Program.Block] has
// returned.
func Limit(block []uint32, ration int) { block[rationAt] = uint32(int32(ration)) }

// Ration returns what Limit has set.
func Ration(block []uint32) int { return int(int32(block[rationAt])) }

const rationAt = 2 // in row 0

// amount is the work of a part of an effect.
type amount struct {
	least, base, most int
	taken             int  // off the ration at most
	ends              bool // what comes after it may not be reached
}

func (a *amount) add(b amount) {
	if !a.ends {
		a.least += b.least
	}
	a.base = min(a.base+b.base, muchWork)
	a.most = min(a.most+b.most, muchWork)
	a.taken = min(a.taken+b.taken, muchWork)
	a.ends = a.ends || b.ends
}

func steady(n int) amount { return amount{least: n, base: n, most: n} }

// rationing finds out how much work there is, and sets Loop.Ration.
type rationing struct {
	counted []*Loop
	funcs   map[*Func]amount
	derives derives
}

func (p *Program) ration() {
	r := &rationing{funcs: map[*Func]amount{}, derives: derives{}}
	for _, f := range p.Funcs {
		r.derives[f] = r.derives.block(f.Body)
		a := r.block(f.Body, 1)
		a.ends = false // only the function does
		r.funcs[f] = a
	}
	var a amount
	for _, v := range p.Globals {
		if fixedValue(v) == nil {
			a.add(r.expr(v.Init))
		}
	}
	a.add(r.funcs[p.Main])
	p.work.Least, p.work.Base, p.work.Most = max(a.least, 1), a.base, a.most
	if a.most <= harmless {
		for _, l := range r.counted {
			l.Ration = 0
		}
		r.counted = nil
	}
	if p.work.Counted = len(r.counted) > 0; !p.work.Counted {
		p.work.Base = p.work.Most
	} else {
		p.work.Most = max(a.most, a.taken+1) // with that much no pixel is short
	}
}

func (r *rationing) expr(e Expr) (a amount) {
	each(e, func(e Expr) bool {
		switch e := e.(type) {
		case *Index:
			a.add(steady(2))
		case *Unary, *Convert, *Equal, *Diagonal, *Choose:
			a.add(steady(e.Type().size))
		case *Binary:
			a.add(steady(max(e.X.Type().size, e.Y.Type().size)))
		case *Mul:
			a.add(steady(2 * max(e.X.Type().size, e.Y.Type().size)))
		case *Call:
			a.add(steady(callWork(e)))
		case *Apply:
			a.add(r.funcs[e.F])
		}
		return true
	})
	return a
}

func callWork(e *Call) int {
	n := e.T.size
	switch e.Op {
	case oTexture:
		return 16
	case oFetch:
		return 8
	case oSin, oCos, oTan, oAsin, oAcos, oAtan, oAtan2, oPow:
		return 8 * n
	case oExp, oExp2, oLog, oLog2, oMod, oSmooth, oMix:
		return 4 * n
	case oDot, oLength, oNormalize, oCross:
		return 3 * e.Args[0].Type().size
	}
	return n
}

// block is for statements in loops that run so many turns together.
func (r *rationing) block(b []Stmt, turns int) (a amount) {
	for _, s := range b {
		a.add(r.stmt(s, turns))
	}
	return a
}

func (r *rationing) stmt(s Stmt, turns int) (a amount) {
	switch s := s.(type) {
	case *Declare:
		a = r.expr(s.Init)
	case *Assign:
		a = r.expr(s.To)
		a.add(r.expr(s.X))
	case *If:
		a = r.expr(s.Cond)
		x, y := r.block(s.Then, turns), r.block(s.Else, turns)
		a.add(amount{min(x.least, y.least), max(x.base, y.base), max(x.most, y.most), max(x.taken, y.taken), x.ends || y.ends})
	case *Loop:
		a = r.loop(s, turns)
	case *Break, *Continue:
		a.ends = true
	case *Return:
		a = r.expr(s.X)
		a.ends = true
	case *Perform:
		for _, x := range s.Args {
			a.add(r.expr(x))
		}
		a.add(r.funcs[s.F])
	}
	return a
}

func (r *rationing) loop(l *Loop, turns int) amount {
	turns = min(turns*max(l.Max, 1), muchWork)
	turn := steady(turnWork)
	turn.add(r.block(l.Head, turns))
	turn.add(r.expr(l.Cond))
	first := turn.least
	turn.add(r.block(l.Body, turns))
	returns := returnsAnywhere(l.Body)
	turn.add(r.block(l.Next, turns))
	all := func(n int) int { return int(min(int64(n)*int64(max(l.Max, 1)), muchWork)) }
	a := amount{least: first, base: all(turn.base), most: all(turn.most), taken: all(turn.taken), ends: returns}
	if l.Even {
		a.least = l.Max * turn.least
	}
	// Where neighbours are compared, they have to stay together, and
	// Direct3D doesn't take longer loops of that kind at all.
	together := turns <= maxUnrolled && (r.derives.block(l.Head) || r.derives.expr(l.Cond) || r.derives.block(l.Body) || r.derives.block(l.Next))
	if a.most <= shortLoop || together {
		return a
	}
	l.Ration = turn.base
	r.counted = append(r.counted, l)
	a.base = turn.base // of the turn in which it is used up
	// The one that finds out that the loop is over counts as a whole one.
	a.taken = min(all(turn.taken+turn.base)+turn.base, muchWork)
	return a
}
