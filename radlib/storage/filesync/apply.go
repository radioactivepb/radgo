package filesync

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	bufferSize  = 1 << 20
	commitSteps = 512
	commitEvery = 2 * time.Second
	// Copies are flushed to disk together, up to this many files, open at
	// the same time, and bytes.
	batchFiles = 128
	batchBytes = 64 << 20
)

// errCrossDevice is wrapped by move when the two paths are on different
// file systems.
var errCrossDevice = errors.New("different file systems")

// errLater is returned by a step that changes only the state and has to wait
// for the next run.
var errLater = errors.New("later")

// errWaits is returned by a step that place is to finish.
var errWaits = errors.New("waits")

// executor carries out a plan.
type executor struct {
	*run
	id    string // of this run, in the names of its temporary files
	n     int    // temporary names given out
	res   *Result
	batch batch
	steps int // since the last commit
	warm  int // the steps before this one have had their files warmed
	last  time.Time
	// waiting are steps whose files are written, but not flushed to disk
	// and not in place yet. See place.
	waiting []*pending
	files   int       // open ones in waiting
	bytes   int64     // in waiting
	since   time.Time // of the first one
	cut     bool      // something was given up because ctx ended
	// patience is how long this run may still wait for files that somebody
	// holds, just to flush them.
	patience time.Duration
	// room is what a disk had left when a file did not fit: a larger one
	// is not tried any more. The key is the side and its volume.
	room   map[volume]int64
	dirs   [2]map[string]bool // folders whose names changed since the last commit; false if we removed them
	held   map[*step]*aside
	clocks [2]struct {
		asked, known bool
		ahead        int64 // of ours, in nanoseconds
	}
	oldDir  [2]string // this run's folder of old versions, once made
	passed  passed    // up to now
	oldMade [2]map[string]bool
}

type volume struct {
	side Side
	id   uint64
}

// pending is a step that waits to be flushed.
type pending struct {
	st *step
	f  *fetched // the copy, or nil for a step that only records files
	// reads are the files that the step copies or records. They have to be
	// on disk too. Their times do not tell: programs set them to what they
	// like, and a slow drive may lag behind by minutes.
	reads []readFile
	err   error
}

type readFile struct {
	side Side
	path string
	node node
}

func (s *Syncer) apply(ctx context.Context, p *Plan) (*Result, error) {
	res := &Result{}
	if s.closed {
		return res, ErrClosed
	}
	if p == nil || p.owner != s || p.gen != s.gen {
		return res, ErrStalePlan
	}
	if p.Stop != nil && !p.AllowDeletes {
		res.Skipped, res.Failed = p.Skipped, p.Failed
		// Only the state changes, and it does not matter if that fails.
		s.st.write(&batch{files: dropped(p)})
		return res, p.Stop
	}
	r, err := s.start(ctx)
	if err != nil {
		return res, err
	}
	defer r.end()
	for i, t := range r.trees {
		if !t.same(p.roots[i], r.rootNode[i]) {
			return res, fmt.Errorf("%w: folder %v is another one now", ErrStalePlan, Side(i))
		}
		if r.marksGone(Side(i), p) {
			return res, fmt.Errorf("%w: folder %v is another one now, or its marker was deleted", ErrStalePlan, Side(i))
		}
	}
	s.gen++
	var id [4]byte
	rand.Read(id[:])
	x := &executor{
		run: r, id: hex.EncodeToString(id[:]), res: res, last: time.Now(),
		dirs:     [2]map[string]bool{{}, {}},
		oldMade:  [2]map[string]bool{{}, {}},
		held:     make(map[*step]*aside),
		patience: 2 * time.Second,
	}
	r.skipped = append(r.skipped, p.Skipped...)
	r.failed = append(r.failed, p.Failed...)
	if !p.Recovery {
		s.stuck = nil // tried again next time
	}
	err = x.all(p)
	res.Skipped, res.Failed = r.skipped, r.failed
	sortProblems(res.Skipped)
	sortProblems(res.Failed)
	if err == nil && len(res.Failed) > 0 {
		err = fmt.Errorf("%w: %d, the first: %w", ErrIncomplete, len(res.Failed), res.Failed[0])
		for _, p := range res.Failed {
			if errors.Is(p.Err, ErrDiskFull) {
				err = fmt.Errorf("%w: %d, one of them: %w", ErrIncomplete, len(res.Failed), p)
				break
			}
		}
	}
	return res, err
}

// dropped returns the state change that comes before all others: it forgets
// p.dropped and writes p.doubted.
func dropped(p *Plan) map[string]*record {
	files := make(map[string]*record, len(p.dropped)+len(p.doubted))
	maps.Copy(files, p.doubted)
	for _, q := range p.dropped {
		files[q] = nil
	}
	return files
}

func (x *executor) all(p *Plan) error {
	for i, list := range p.temps {
		for _, t := range list {
			x.trees[i].remove(t) // tried again next time if it fails
		}
	}
	for _, st := range p.steps {
		if st.hidden {
			continue
		}
		x.prog.Total++
		if st.Op == Copy || st.Op == Replace {
			x.prog.TotalBytes += st.Size
		}
	}
	x.prog.Stage = Applying

	// The journal of what will be moved aside goes to disk before anything
	// is. Entries of earlier runs stay while they may be of use, see cutOff.
	p.dropped = append(p.dropped, p.spared...)
	x.batch.files = dropped(p)
	// What is gone may have gone in a run that was killed. A power cut must
	// not bring it back once nothing is known of it any more.
	for _, q := range p.dropped {
		x.dirty(A, dirOf(q))
		x.dirty(B, dirOf(q))
	}
	for _, a := range p.over {
		if x.gone(a.side, a.held, a.kind) == nil {
			x.dirty(a.side, dirOf(a.held))
			x.batch.delHeld = append(x.batch.delHeld, a)
		}
	}
	// First, because it makes room.
	if err := x.cleanOld(); err != nil {
		return err
	}
	defer x.closeOld()
	if x.s.opt.KeepOld >= 0 {
		for _, st := range p.steps {
			if !st.hidden && (st.Op == Replace || st.Op == Delete) {
				// On a full disk, only the steps that need it fail.
				if err := x.openOld(st.Side); err != nil && !errors.Is(err, ErrDiskFull) {
					return err
				}
			}
		}
	}
	for _, st := range p.steps {
		if st.hidden || st.Op != Replace && st.Op != Delete && st.Op != Rename {
			continue
		}
		a := &aside{side: st.Side, path: st.Path, kind: kindFile, hash: st.base}
		if st.Op == Rename {
			// No hash: what is renamed is not an old version of anything.
			a.kind = st.src.kind
		}
		a.held = x.name(dirOf(st.Path), "h")
		x.held[st] = a
		x.batch.addHeld = append(x.batch.addHeld, *a)
	}
	x.batch.delMoved, x.batch.addMoved = p.delMoved, p.addMoved
	marker := x.newMarker(p)
	marker.announce()
	if err := x.commit(); err != nil {
		return err
	}
	marker.begin()

	var fatal error
	defer x.discard()
	for i, st := range p.steps {
		if err := x.ctx.Err(); err != nil {
			fatal = fmt.Errorf("filesync: %w", err)
			break
		}
		if x.full(st) {
			if err := x.place(); err != nil {
				return err
			}
		}
		if !ready(st) {
			continue
		}
		if !st.hidden {
			x.prog.Side, x.prog.Path = st.Side, st.Path
			x.report()
		}
		if i >= x.warm && st.reads() {
			x.warmFrom(p.steps, i)
		}
		err := x.do(st)
		if len(x.waiting) > 0 && (isTooManyOpen(err) || errors.Is(err, ErrDiskFull) && err != errNoRoom) {
			// What waits has files open, and may make room: without
			// KeepOld, the versions that it replaces are removed.
			if err := x.place(); err != nil {
				return err
			}
			if ready(st) && x.ctx.Err() == nil {
				err = x.do(st)
			}
		}
		if err == errWaits {
			continue
		}
		if err := x.ended(st, err); err != nil {
			return err
		}
	}
	if fatal == nil {
		if err := x.place(); err != nil {
			return err
		}
		if x.cut {
			fatal = fmt.Errorf("filesync: %w", x.ctx.Err())
		}
	}
	if fatal == nil {
		marker.end()
	}
	// Forget the journal entries whose files are not there.
	for st, a := range x.held {
		// If its folder is gone too, somebody may have renamed that.
		_, err := x.trees[a.side].lstat(a.held)
		if _, derr := x.trees[a.side].lstat(dirOf(a.held)); derr == nil && errors.Is(err, fs.ErrNotExist) {
			x.batch.delHeld = append(x.batch.delHeld, *a)
		}
		delete(x.held, st)
	}
	if err := x.commit(); err != nil {
		return err
	}
	return fatal
}

// ended takes note of how a step went. It returns only errors after which
// nothing more can be done.
func (x *executor) ended(st *step, err error) error {
	switch {
	case err == nil:
		x.finished(st)
	case x.ctx.Err() != nil:
		x.cut = true
		return nil
	case errors.Is(err, errLater):
		return nil
	default:
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrExist) {
			err = fmt.Errorf("%w (%w)", ErrChanged, err)
		}
		if st.Op == Restore && !st.hidden {
			if x.s.stuck == nil {
				x.s.stuck = make(map[heldAt]error)
			}
			x.s.stuck[heldAt{st.Side, st.src.path}] = err
		}
		x.fail(st.Side, st.Path, err)
	}
	x.steps++
	// Not while files are open that wait: commit has to open some too.
	if len(x.waiting) == 0 && (x.steps >= commitSteps || time.Since(x.last) >= commitEvery) {
		return x.commit()
	}
	return nil
}

// reads says whether a step copies a file whose place is known already.
func (st *step) reads() bool {
	return !st.hidden && (st.Op == Copy || st.Op == Replace) && st.after == nil
}

// warmFrom prepares the next files to be copied, those of steps[i] and after.
func (x *executor) warmFrom(steps []*step, i int) {
	var files [2][]string
	for n := 0; i < len(steps) && n < batchFiles; i++ {
		if st := steps[i]; st.reads() {
			from := st.Side.other()
			files[from] = append(files[from], st.Path)
			n++
		}
	}
	x.warm = i
	for side, list := range files {
		if len(list) > 0 {
			x.trees[side].warm(x.ctx, list)
		}
	}
}

// waits says whether a step is one that place finishes.
func (st *step) waits() bool {
	if st.hidden {
		return st.equal != [2]*item{}
	}
	return st.Op == Copy || st.Op == Replace
}

// full reports whether what waits has to be put in place before st: because
// it is enough, or because st may build on it.
func (x *executor) full(st *step) bool {
	if len(x.waiting) == 0 {
		return false
	}
	files := x.s.maxBatch
	if files == 0 {
		files = batchFiles
	}
	if !ready(st) || !st.waits() && !st.hidden {
		return true
	}
	return x.files >= files || x.bytes+st.Size > batchBytes || time.Since(x.since) >= commitEvery
}

// wait puts off the rest of a step until place.
func (x *executor) wait(p *pending) error {
	if len(x.waiting) == 0 {
		x.since = time.Now()
	}
	x.waiting = append(x.waiting, p)
	x.files += len(p.reads)
	if p.f != nil {
		x.files++
		x.bytes += p.f.size
	}
	return errWaits
}

// place finishes the steps that wait. A file gets its name only once its
// content is on disk: else a power cut could leave a damaged file under the
// name, which would pass for an edit. Flushing many files together takes
// little longer than flushing one.
func (x *executor) place() error {
	list := x.waiting
	x.waiting, x.files, x.bytes = nil, 0, 0
	x.flush(list)
	var again []*pending
	for i, p := range list {
		if x.ctx.Err() != nil {
			x.cut = true
			x.waiting = list[i:]
			x.discard()
			return nil
		}
		if p.f != nil && errors.Is(p.err, ErrDiskFull) && len(list) > 1 {
			again = append(again, p)
			continue
		}
		if err := x.finish(p); err != nil {
			x.waiting = list[i+1:]
			return err
		}
	}
	// Some file systems, mostly those of file servers, say only on a flush
	// that the disk is full, and about every file of the batch, also if all
	// but one have room. So these are copied again one by one, the smallest
	// first.
	sort.SliceStable(again, func(i, j int) bool { return again[i].f.size < again[j].f.size })
	for _, p := range again {
		if x.ctx.Err() != nil {
			x.cut = true
			return nil
		}
		x.count(-p.f.size)
		n, err := x.load(p.st)
		if err != nil {
			n = &pending{st: p.st, err: err}
		} else {
			x.flush([]*pending{n})
		}
		if err := x.finish(n); err != nil {
			return err
		}
	}
	return nil
}

// finish does what is left of a step after the flush.
func (x *executor) finish(p *pending) error {
	err := p.err
	switch {
	case p.f == nil:
	case err != nil:
		x.count(-p.f.size) // the copy is gone
	case p.st.Op == Replace:
		err = x.replaceWith(p.st, p.f)
	default:
		err = x.copied(p.st, p.f)
	}
	return x.ended(p.st, err)
}

// flush makes the files of the steps durable and closes them.
func (x *executor) flush(list []*pending) {
	var copies [2][]*pending
	for _, p := range list {
		if p.f != nil {
			copies[p.f.to] = append(copies[p.f.to], p)
		}
	}
	for side, ps := range copies {
		if len(ps) == 0 {
			continue
		}
		files := make([]io.Closer, len(ps))
		for i, p := range ps {
			files[i] = p.f.out
		}
		for i, err := range x.trees[side].flush(files) {
			p := ps[i]
			if p.err = err; err == nil {
				p.f.node, p.err = p.f.out.done()
			} else {
				p.f.out.Close()
			}
			if p.err == nil {
				continue
			}
			x.trees[side].remove(p.f.tmp)
			if len(list) == 1 {
				x.noRoom(p.f.to, p.f.tmp, p.f.size, p.err)
			}
		}
	}
	x.flushReads(list)
}

// read is one of the files that a step has read.
type read struct {
	p *pending
	n readFile
}

// flushReads is flush for what the steps read. The files are open only for
// that, because on some systems a program cannot replace its own file while
// somebody has it open.
func (x *executor) flushReads(list []*pending) {
	var todo []read
	for _, p := range list {
		if p.err == nil {
			for _, n := range p.reads {
				todo = append(todo, read{p, n})
			}
		}
	}
	todo = x.flushSome(todo)
	// On Windows a file cannot be opened in the moment in which its program
	// replaces it.
	for _, wait := range []time.Duration{5 * time.Millisecond, 20 * time.Millisecond, 80 * time.Millisecond} {
		if len(todo) == 0 || x.patience < wait || x.ctx.Err() != nil {
			break
		}
		time.Sleep(wait)
		x.patience -= wait
		todo = x.flushSome(todo)
	}
	if x.s.onUnsure != nil {
		for _, p := range list {
			if p.f != nil && p.f.src.unsure {
				x.s.onUnsure()
			}
		}
	}
}

// flushSome makes one attempt at flushing files and notes for each whether
// it is sure to be on disk. It returns those that somebody holds only now.
func (x *executor) flushSome(todo []read) (busy []read) {
	var files [2][]io.Closer
	var reads [2][]read
	flush := func(side Side) {
		if len(files[side]) == 0 {
			return
		}
		for i, err := range x.trees[side].flush(files[side]) {
			files[side][i].Close()
			switch p := reads[side][i].p; {
			case p.f != nil:
				p.f.src.unsure = err != nil
			default:
				for _, r := range p.st.files {
					r.side[side].unsure = err != nil
				}
			}
			if isBusy(err, true) {
				busy = append(busy, reads[side][i])
			}
		}
		files[side], reads[side] = nil, nil
	}
	for _, r := range todo {
		p, n := r.p, r.n
		if p.err != nil {
			continue
		}
		f, err := x.openRead(p, n)
		if isTooManyOpen(err) {
			flush(A)
			flush(B)
			f, err = x.openRead(p, n)
		}
		switch {
		case err == nil:
			files[n.side], reads[n.side] = append(files[n.side], f), append(reads[n.side], r)
			if len(files[n.side]) >= maxFlush {
				flush(n.side)
			}
		case p.f == nil:
			p.err = errLater
		default:
			// If it is gone, or changes all the time, that is the
			// user's doing. A deletion then counts.
			p.f.src.unsure = !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, ErrChanged)
			if isBusy(err, false) {
				busy = append(busy, r)
			}
		}
	}
	flush(A)
	flush(B)
	return busy
}

// openRead opens a file that a step has read.
func (x *executor) openRead(p *pending, n readFile) (source, error) {
	t := x.trees[n.side]
	f, err := t.open(n.path, n.node)
	if p.f == nil || !errors.Is(err, ErrChanged) {
		return f, err
	}
	// Saved again since it was copied. The new version counts as well: what
	// matters is that there is a file.
	now, err := t.lstat(n.path)
	if err != nil {
		return nil, err
	}
	if now.kind != kindFile {
		return nil, ErrChanged
	}
	return t.open(n.path, now)
}

// discard gives up the steps that wait.
func (x *executor) discard() {
	for _, p := range x.waiting {
		// After flush the file is closed, and closing it again does no
		// harm.
		if p.f != nil && p.err == nil {
			p.f.out.Close()
			x.trees[p.f.to].remove(p.f.tmp)
		}
	}
	x.waiting = nil
}

// noRoom takes note if err means that a file did not fit on its disk, of
// which size bytes did.
func (x *executor) noRoom(side Side, p string, size int64, err error) {
	if !errors.Is(err, ErrDiskFull) {
		return
	}
	if len(x.waiting) > 0 {
		return // it is tried again once that is done
	}
	v := volume{side, x.trees[side].volume(dirOf(p))}
	if x.room == nil {
		x.room = make(map[volume]int64)
	}
	if old, ok := x.room[v]; !ok || size < old {
		x.room[v] = size
	}
}

// freed takes note that size bytes were freed next to p.
func (x *executor) freed(side Side, p string, size int64) {
	if len(x.room) == 0 {
		return
	}
	v := volume{side, x.trees[side].volume(dirOf(p))}
	if room, ok := x.room[v]; ok {
		x.room[v] = room + size
	}
}

// errNoRoom is for a file that is not even tried.
var errNoRoom = fmt.Errorf("%w: the file is larger than what is left", ErrDiskFull)

// fits returns an error for a file that is larger than what did not fit
// before. Without this, each large file would be copied until the disk is
// full.
func (x *executor) fits(side Side, dir string, size int64) error {
	if len(x.room) == 0 {
		return nil
	}
	if room, ok := x.room[volume{side, x.trees[side].volume(dir)}]; ok && size > room {
		return errNoRoom
	}
	return nil
}

func ready(st *step) bool {
	for _, n := range st.needs {
		if !n.done {
			return false
		}
	}
	return true
}

// finished notes that a step is done.
func (x *executor) finished(st *step) {
	st.done = true
	for p, r := range st.files {
		x.remember(p, r)
	}
	if st.Op == Restore && st.restore != nil && !st.hidden {
		x.batch.delHeld = append(x.batch.delHeld, *st.restore)
	}
	if st.kept != nil {
		x.batch.delKept = append(x.batch.delKept, *st.kept)
	}
	x.batch.delMoved = append(x.batch.delMoved, st.family.took()...)
	if !st.hidden {
		x.prog.Side, x.prog.Path = st.Side, st.Path
		x.res.Done = append(x.res.Done, st.Action)
		x.prog.Done++
		x.report()
	}
}

// recorded returns the record of p as it is by now, or nil.
func (x *executor) recorded(p string) (*record, error) {
	if r, ok := x.batch.files[p]; ok {
		return r, nil
	}
	return x.s.st.get(p)
}

// doubt makes the next run read the file p on side. If that fails, the
// next run may find the file to be as it was, and Apply then refuses again.
func (x *executor) doubt(side Side, p string) {
	if r, err := x.recorded(p); err == nil && r != nil && r.kind == kindFile {
		n := *r
		n.side[side].doubt()
		x.remember(p, &n)
	}
}

func (x *executor) remember(p string, r *record) {
	if r != nil && r.kind == kindFile {
		x.settle(A, &r.side[A])
		x.settle(B, &r.side[B])
	}
	if x.batch.files == nil {
		x.batch.files = make(map[string]*record)
	}
	x.batch.files[p] = r
}

// settle marks a stamp as settled if a later change to the file is sure to
// give it other times: a change sets both of them to the time at which it is
// made, so one of them must be well before the content was read. That is by
// the clock of the file's own file system: the one of a file server may be
// off by any amount.
func (x *executor) settle(side Side, st *stamp) {
	if st.seen <= 0 || st.mtime == noTime {
		return
	}
	if st.unsure {
		return // the next run looks at it again; see refresh
	}
	ahead, known := x.clock(side)
	if !known {
		return
	}
	last := st.mtime
	if st.ctime != 0 {
		last = min(last, st.ctime)
	}
	if last < st.seen+ahead-int64(oldEnough) {
		st.seen = 0
	}
	// Without a change time, a copy of a file from a side whose clock is
	// ahead would have to be read again and again until that time comes.
	// That a change is made just then is not worth it.
	if st.ctime == 0 && st.mtime > x.s.now().UnixNano()+ahead+int64(oldEnough) {
		st.seen = 0
	}
}

// clock returns how far the clock of a side's file system is ahead of ours.
func (x *executor) clock(side Side) (ahead int64, known bool) {
	c := &x.clocks[side]
	if !c.asked {
		c.asked = true
		if t, err := x.trees[side].clock(x.name("", "t")); err == nil {
			c.known, c.ahead = true, t-x.s.now().UnixNano()
		}
	}
	return c.ahead, c.known
}

// dirty notes that names in a folder changed, so that it is synced to disk
// before the state says so.
func (x *executor) dirty(side Side, dir string) { x.dirs[side][dir] = true }

// commit writes the state. First everything it describes must be on disk:
// a file that the state knows and that a power cut took back would look
// like one the user deleted.
func (x *executor) commit() error {
	x.steps, x.last = 0, time.Now()
	for i, dirs := range x.dirs {
		for len(dirs) > 0 {
			var list, missing []string
			for d, there := range dirs {
				if there {
					list = append(list, d)
				} else {
					missing = append(missing, d)
				}
			}
			sort.Strings(list)
			for k, err := range x.trees[i].syncDirs(list) {
				if err == nil {
					continue
				}
				if !x.noFolder(Side(i), list[k]) {
					return fmt.Errorf("filesync: %w", err)
				}
				missing = append(missing, list[k])
			}
			clear(dirs)
			for _, d := range missing {
				x.unsay(d)
				// That it is gone must last, too.
				if d != "" {
					dirs[dirOf(d)] = true
				}
			}
		}
	}
	if x.s.beforeCommit != nil {
		if err := x.s.beforeCommit(); err != nil {
			return err
		}
	}
	if len(x.batch.addKept) > 0 {
		x.batch.clock = &x.passed // what their age is counted from
	}
	err := x.s.st.write(&x.batch)
	x.batch = batch{}
	return err
}

// noFolder reports whether there certainly is no folder at d. A link on the
// way there will do: this decides only what is flushed.
func (x *executor) noFolder(side Side, d string) bool {
	n, err := x.trees[side].lstat(d)
	if err == nil {
		return n.kind != kindDir
	}
	return errors.Is(err, syscall.ENOTDIR) || x.gone(side, d, kindDir) == nil
}

// unsay is for a folder that is not there any more, by our doing or the
// user's: the state gets nothing new about its files. The next run finds
// out how they are.
func (x *executor) unsay(dir string) {
	for p, r := range x.batch.files {
		if r != nil && dirOf(p) == dir {
			delete(x.batch.files, p)
		}
	}
}

// name returns a new name for a temporary file in dir: use "t" for an
// unfinished copy, "h" for something moved aside.
func (x *executor) name(dir, use string) string {
	x.n++
	return join(dir, reserved+x.s.st.pair+"-"+use+x.id+"-"+strconv.Itoa(x.n))
}

func (x *executor) do(st *step) error {
	if st.hidden {
		return x.record(st)
	}
	switch st.Op {
	case Restore:
		return x.restore(st)
	case Rename:
		return x.rename(st)
	case Conflict:
		return x.conflict(st)
	case Mkdir:
		return x.mkdir(st)
	case Copy, Replace:
		p, err := x.load(st)
		if err != nil {
			return err
		}
		return x.wait(p)
	case Delete:
		return x.delete(st)
	case Rmdir:
		return x.rmdir(st)
	}
	return fmt.Errorf("filesync: unknown %v", st.Op)
}

// record prepares a change of the state alone.
func (x *executor) record(st *step) error {
	for p, r := range st.files {
		if r == nil || r.kind == kindDir {
			x.dirty(A, dirOf(p))
			x.dirty(B, dirOf(p))
		}
	}
	if !st.waits() {
		return nil
	}
	w := &pending{st: st}
	for i, it := range st.equal {
		if it == nil {
			continue
		}
		for p := range st.files {
			x.dirty(Side(i), dirOf(p))
			w.reads = append(w.reads, readFile{Side(i), p, it.node})
		}
	}
	return x.wait(w)
}

func (x *executor) mkdir(st *step) error {
	t := x.trees[st.Side]
	x.dirty(st.Side, dirOf(st.Path))
	x.dirty(st.Side.other(), dirOf(st.Path))
	err := t.mkdir(st.Path, st.src.perm.Perm()|0o700)
	if errors.Is(err, fs.ErrExist) {
		// Is it the one we want, or one that this side takes for the same,
		// "Photos" for "photos"? That one belongs to another folder.
		list, lerr := t.list(dirOf(st.Path))
		if lerr != nil {
			return lerr
		}
		name := st.Path[strings.LastIndexByte(st.Path, '/')+1:]
		for _, n := range list {
			if n.name == name && n.kind == kindDir {
				return nil
			}
		}
		if n, lerr := t.lstat(st.Path); lerr == nil && n.kind == kindDir {
			return ErrNameClash
		}
	}
	return err
}

func (x *executor) rmdir(st *step) error {
	if err := x.gone(st.Side.other(), st.Path, kindDir); err != nil {
		return err
	}
	x.dirty(st.Side, dirOf(st.Path))
	t := x.trees[st.Side]
	err := t.rmdir(st.Path)
	if errors.Is(err, ErrNotEmpty) {
		// Perhaps the markers of another pair are all that is left.
		if list, lerr := t.list(st.Path); lerr == nil && !slices.ContainsFunc(list, func(n node) bool { return !isMarkFile(n) }) {
			for _, n := range list {
				t.remove(join(st.Path, n.name))
			}
			err = t.rmdir(st.Path)
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if dirs := x.dirs[st.Side]; dirs[st.Path] {
		// On Windows it may not go before others close it, and cannot be
		// opened until then.
		dirs[st.Path] = false
	}
	return nil
}

// gone returns nil only if the side certainly has nothing of kind k at p:
// this is what a deletion on the other side rests on.
func (x *executor) gone(side Side, p string, k kind) error {
	t := x.trees[side]
	n, err := t.lstat(p)
	if errors.Is(err, fs.ErrNotExist) || err == nil && n.kind != k && (n.kind == kindFile || n.kind == kindDir) {
		return nil
	}
	if err == nil {
		return ErrChanged
	}
	// Perhaps a folder above it is a file now.
	for d := dirOf(p); d != ""; d = dirOf(d) {
		n, derr := t.lstat(d)
		if derr == nil && n.kind == kindFile || errors.Is(derr, fs.ErrNotExist) {
			return nil
		}
		if derr == nil {
			break
		}
	}
	return err
}

// rename changes the spelling of a name.
func (x *executor) rename(st *step) error {
	t := x.trees[st.Side]
	x.dirty(st.Side, dirOf(st.Path))
	err := t.move(st.Path, st.NewPath)
	if errors.Is(err, fs.ErrExist) {
		// To this side both spellings are the same name, so it takes two
		// steps.
		a, aerr := t.lstat(st.Path)
		b, berr := t.lstat(st.NewPath)
		if aerr != nil || berr != nil {
			return ErrChanged
		}
		if !t.same(a, b) {
			if ok, err := x.respells(st.Side, dirOf(st.Path), a, b); err != nil || !ok {
				return ErrChanged
			}
		}
		held := x.held[st].held
		if err = t.move(st.Path, held); err != nil {
			return err
		}
		if err = t.move(held, st.NewPath); err != nil {
			if back := t.move(held, st.Path); back != nil {
				return fmt.Errorf("%w (and %w)", err, back)
			}
		}
	}
	if err != nil {
		return err
	}
	// The change time moved with the name.
	if n, err := t.lstat(st.NewPath); err == nil && st.src.kind == kindFile && n.kind == kindFile &&
		n.size == st.src.size && n.mtime == st.src.mtime {
		st.src.node = n
	}
	return nil
}

func (x *executor) conflict(st *step) error {
	n, err := x.trees[st.Side].lstat(st.Path)
	if err != nil {
		return err
	}
	if n.kind != kindFile {
		return ErrChanged
	}
	name, err := x.toConflictName(st.Side, st.Path, st.Path)
	if err != nil {
		return err
	}
	st.NewPath = name
	// Whatever is there now gets copied, also when it was saved again
	// since the plan.
	n, err = x.trees[st.Side].lstat(name)
	if err != nil {
		return err
	}
	st.src.node, st.src.hash = n, nil
	return nil
}

// toConflictName gives from the name of a conflict copy of p, one that is
// free on both sides and has no record: a record is about a file that is
// gone, and with it the copy could look like one that the other side deleted.
func (x *executor) toConflictName(side Side, from, p string) (string, error) {
	x.dirty(side, dirOf(p))
	for n := 1; ; n++ {
		if err := x.ctx.Err(); err != nil && n > 1000 {
			return "", err
		}
		name := conflictName(p, x.now, n)
		if _, err := x.trees[side.other()].lstat(name); err == nil {
			continue
		}
		if known, err := x.s.st.has(name); err != nil {
			return "", err
		} else if known {
			continue
		}
		err := x.trees[side].move(from, name)
		if !errors.Is(err, fs.ErrExist) {
			return name, err
		}
	}
}

// readHash returns the hash of a file's content, if the file stays the same
// while it is read.
func (r *run) readHash(side Side, p string, want node) (digest, error) {
	var d digest
	f, err := r.trees[side].open(p, want)
	if err != nil {
		return d, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := r.pour(h, f, want.size, nil); err != nil {
		return d, err
	}
	if err := f.unchanged(); err != nil {
		return d, err
	}
	h.Sum(d[:0])
	return d, nil
}

// pour copies exactly size bytes and gives up with ErrChanged when there
// are more or fewer.
func (r *run) pour(w io.Writer, f io.Reader, size int64, count func(int64)) (int64, error) {
	if r.buf == nil {
		r.buf = make([]byte, bufferSize)
	}
	var total int64
	for {
		if err := r.ctx.Err(); err != nil {
			return total, err
		}
		n, err := f.Read(r.buf)
		total += int64(n)
		if total > size {
			return total, ErrChanged
		}
		if n > 0 {
			if _, err := w.Write(r.buf[:n]); err != nil {
				return total, err
			}
			if count != nil {
				count(int64(n))
			} else {
				r.report()
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return total, err
		}
	}
	if total != size {
		return total, ErrChanged
	}
	return total, nil
}

// fetched is a copy under a temporary name.
type fetched struct {
	to   Side
	tmp  string
	size int64
	hash digest
	src  stamp
	out  sink // open until flush
	node node // known after flush
}

// count adds to the number of bytes copied.
func (x *executor) count(n int64) {
	x.res.Bytes += n
	x.prog.Bytes += n
}

// fetch copies the file p on side from into a temporary file in dir on side
// to. The copy is complete when it returns, but not on disk before flush.
func (x *executor) fetch(from Side, p string, src *item, to Side, dir string, perm fs.FileMode, exact bool) (*fetched, error) {
	if err := x.fits(to, dir, src.size); err != nil {
		return nil, err
	}
	seen := x.s.now()
	f, err := x.trees[from].open(p, src.node)
	if err != nil {
		return nil, err
	}
	out := &fetched{to: to, tmp: x.name(dir, "t"), size: src.size}
	defer f.Close()
	w, err := x.trees[to].create(out.tmp, perm, exact)
	if err != nil {
		return nil, err // no word about the disk: perhaps the folder is full
	}
	ok := false
	var copied int64
	defer func() {
		if !ok {
			w.Close()
			x.trees[to].remove(out.tmp)
			x.count(-copied)
		}
	}()
	h := sha256.New()
	if n, err := x.pour(io.MultiWriter(w, h), f, src.size, func(n int64) {
		copied += n
		x.count(n)
		x.report()
	}); err != nil {
		x.noRoom(to, out.tmp, n, err)
		return nil, err
	}
	h.Sum(out.hash[:0])
	if err := w.finish(src.mtime); err != nil {
		return nil, err
	}
	if err := f.unchanged(); err != nil {
		return nil, err
	}
	if src.hash != nil && *src.hash != out.hash {
		x.doubt(from, p)
		return nil, ErrChanged
	}
	out.src = newStamp(src.node, seen)
	out.out = w
	ok = true
	return out, nil
}

// published remembers a file that fetch brought and that is now at p.
func (x *executor) published(p string, to Side, f *fetched) {
	n := f.node
	// Its change time moved with the name. If anything else did, somebody
	// has written to it already: then the stamp must not match, so that
	// the next run reads it.
	if m, err := x.trees[to].lstat(p); err == nil && x.trees[to].same(m, n) && m.size == n.size && m.mtime == n.mtime {
		n = m
	}
	rec := &record{kind: kindFile, hash: f.hash}
	rec.side[to.other()] = f.src
	rec.side[to] = newStamp(n, x.s.now())
	x.dirty(to, dirOf(p))
	x.dirty(to.other(), dirOf(p))
	x.remember(p, rec)
}

// load copies the file of a Copy or Replace. The rest is for place.
func (x *executor) load(st *step) (*pending, error) {
	exact, perm := false, st.src.perm
	if st.Op == Replace {
		if err := x.still(st.Side, st.Path, st.dst); err != nil {
			return nil, err
		}
		if err := x.oldPlace(st.Side, st.Path); err != nil {
			return nil, err
		}
		exact, perm = true, st.dst.perm
	} else if st.after != nil {
		st.Path = st.after.NewPath
	}
	from := st.Side.other()
	f, err := x.fetch(from, st.Path, st.src, st.Side, dirOf(st.Path), perm, exact)
	if err != nil {
		return nil, err
	}
	return &pending{st: st, f: f, reads: []readFile{{from, st.Path, st.src.node}}}, nil
}

func (x *executor) copied(st *step, f *fetched) error {
	if err := x.trees[st.Side].move(f.tmp, st.Path); err != nil {
		x.trees[st.Side].remove(f.tmp)
		return err
	}
	x.published(st.Path, st.Side, f)
	return nil
}

// still checks that a file is as the plan saw it.
func (x *executor) still(side Side, p string, it *item) error {
	n, err := x.trees[side].lstat(p)
	if err != nil {
		return err
	}
	if !n.sameStamp(it.node) {
		return ErrChanged
	}
	return nil
}

func (x *executor) replaceWith(st *step, f *fetched) error {
	t, p, held := x.trees[st.Side], st.Path, x.held[st].held
	if err := x.still(st.Side, p, st.dst); err != nil {
		t.remove(f.tmp)
		return err
	}
	x.dirty(st.Side, dirOf(p))
	// Under the name held, the file is never removed without being read.
	// So the new version gets that name first, and then the two change
	// places.
	if err := t.move(f.tmp, held); err != nil {
		t.remove(f.tmp)
		return err
	}
	err := t.swap(held, p)
	if err != nil {
		if berr := t.move(held, f.tmp); berr != nil {
			return fmt.Errorf("%w (and %w)", err, berr)
		}
		if !errors.Is(err, errors.ErrUnsupported) {
			t.remove(f.tmp)
			return err
		}
		if err := t.move(p, held); err != nil {
			t.remove(f.tmp)
			return err
		}
		if err := t.move(f.tmp, p); err != nil {
			t.remove(f.tmp)
			if berr := x.putBack(st.Side, held, p); berr != nil {
				return fmt.Errorf("%w (and %w)", err, berr)
			}
			return err
		}
	}
	x.published(p, st.Side, f)
	// The new version is in place. What was there before?
	n, err := x.verify(st.Side, held, st.base)
	if err != nil {
		if !errors.Is(err, ErrChanged) {
			x.fail(st.Side, p, err) // the next run looks at it again
			return nil
		}
		name, err := x.toConflictName(st.Side, held, p)
		if err != nil {
			x.fail(st.Side, p, err)
			return nil
		}
		x.res.Done = append(x.res.Done, Action{Op: Conflict, Side: st.Side, Path: p, NewPath: name})
		x.fail(st.Side, name, ErrChanged) // it is still to be copied to the other side
		return nil
	}
	if err := x.keepOld(st.Side, held, p, st.base, n); err != nil {
		x.fail(st.Side, p, err)
	}
	return nil
}

func (x *executor) delete(st *step) error {
	t, p, held := x.trees[st.Side], st.Path, x.held[st].held
	if err := x.gone(st.Side.other(), p, kindFile); err != nil {
		return err
	}
	if err := x.still(st.Side, p, st.dst); err != nil {
		return err
	}
	if err := x.oldPlace(st.Side, p); err != nil {
		return err
	}
	x.dirty(st.Side, dirOf(p))
	if err := t.move(p, held); err != nil {
		return err
	}
	n, err := x.verify(st.Side, held, st.base)
	if err != nil {
		x.doubt(st.Side, p)
		if berr := x.putBack(st.Side, held, p); berr != nil {
			return fmt.Errorf("%w (and %w)", err, berr)
		}
		return err
	}
	// If this fails, the record stays, so that the file is put back and
	// then deleted, not taken for a new one.
	return x.keepOld(st.Side, held, p, st.base, n)
}

// verify returns ErrChanged unless a file that was moved aside has the
// content of the last sync. It returns the file as it was when read.
func (x *executor) verify(side Side, held string, want digest) (node, error) {
	for again := false; ; again = true {
		n, err := x.trees[side].lstat(held)
		if err != nil {
			return n, err
		}
		if n.kind != kindFile {
			return n, ErrChanged
		}
		h, err := x.readHash(side, held, n)
		if errors.Is(err, ErrChanged) && !again {
			// On FUSE, a file that was just moved can have its old change time
			// until it is opened. A file that really changes does so again, or
			// has another content.
			continue
		}
		if err == nil && h != want {
			err = ErrChanged
		}
		return n, err
	}
}

// putBack undoes a move aside. If the name was taken in the meantime, the
// file becomes a conflict copy.
func (x *executor) putBack(side Side, held, p string) error {
	err := x.trees[side].move(held, p)
	if errors.Is(err, fs.ErrExist) {
		_, err = x.toConflictName(side, held, p)
	}
	return err
}

// oldLayout is the name of a run's folder of old versions, in local time.
const oldLayout = "2006-01-02 15.04.05"

// keepOld disposes of a file moved aside whose content is known: the file p
// as it was at the last sync, with the content hash. n is the file as it was
// when it was read, so that a later change shows.
func (x *executor) keepOld(side Side, held, p string, hash digest, n node) error {
	t := x.trees[side]
	if x.s.opt.KeepOld < 0 {
		// Make the new state of the folder durable before the old version
		// is gone for good.
		if err := t.syncDirs([]string{dirOf(held)})[0]; err != nil {
			return err
		}
		if now, err := t.lstat(held); err != nil || !now.sameStamp(n) {
			return ErrChanged
		}
		err := t.remove(held)
		if err == nil {
			x.freed(side, held, n.size)
		}
		return err
	}
	if err := x.oldPlace(side, p); err != nil {
		return err
	}
	to := join(x.oldDir[side], p)
	err := t.move(held, to)
	if errors.Is(err, errCrossDevice) {
		var f *fetched
		if f, err = x.fetch(side, held, &item{node: n}, side, dirOf(to), n.perm, true); err != nil {
			return err
		}
		w := &pending{f: f}
		if x.flush([]*pending{w}); w.err != nil {
			return w.err
		}
		if err = t.move(f.tmp, to); err != nil {
			t.remove(f.tmp)
			return err
		}
		if err = t.syncDirs([]string{dirOf(to)})[0]; err != nil {
			return err
		}
		n = f.node
		err = t.remove(held)
	}
	if err != nil {
		return err
	}
	x.dirty(side, dirOf(to))
	x.batch.addKept = append(x.batch.addKept, kept{side: side, path: to, size: n.size, mtime: n.mtime, when: x.s.now().UnixNano(), hash: hash, born: x.passed.total})
	return nil
}

// oldPlace makes the folders that the old version of p goes to. That comes
// before p is touched, because on a full disk it may not work.
func (x *executor) oldPlace(side Side, p string) error {
	if x.s.opt.KeepOld < 0 {
		return nil
	}
	if err := x.openOld(side); err != nil {
		return err
	}
	return x.ensureDirs(side, dirOf(join(x.oldDir[side], p)))
}

// openOld makes this run's folder of old versions, if it is not there yet.
func (x *executor) openOld(side Side) error {
	if x.oldDir[side] != "" {
		return nil
	}
	fail := func(err error) error {
		return fmt.Errorf("%w in folder %v: %w", ErrKeepOld, side, err)
	}
	if err := x.ensureDir(side, oldName); err != nil {
		return fail(err)
	}
	stamp := x.now.Format(oldLayout)
	for n := 1; ; n++ {
		d := join(oldName, stamp)
		if n > 1 {
			d += " " + strconv.Itoa(n)
		}
		err := x.trees[side].mkdir(d, 0o700)
		if err == nil {
			x.oldDir[side] = d
			x.oldMade[side][d] = true
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return fail(err)
		}
	}
	x.dirty(side, "")
	x.dirty(side, oldName)
	return nil
}

// closeOld removes the folders of oldPlace that nothing was put in.
func (x *executor) closeOld() {
	for i, made := range x.oldMade {
		var dirs []string
		for d := range made {
			dirs = append(dirs, d)
		}
		sort.Slice(dirs, func(a, b int) bool { return len(dirs[a]) > len(dirs[b]) })
		for _, d := range dirs {
			x.trees[i].rmdir(d) // fails while there is something in it
		}
	}
}

func (x *executor) ensureDirs(side Side, dir string) error {
	if dir == "" || x.oldMade[side][dir] {
		return nil
	}
	if err := x.ensureDirs(side, dirOf(dir)); err != nil {
		return err
	}
	return x.ensureDir(side, dir)
}

func (x *executor) ensureDir(side Side, dir string) error {
	t := x.trees[side]
	err := t.mkdir(dir, 0o700)
	if errors.Is(err, fs.ErrExist) {
		n, lerr := t.lstat(dir)
		if lerr != nil {
			return lerr
		}
		if n.kind != kindDir {
			return fmt.Errorf("filesync: %s is not a folder", dir)
		}
		err = nil
	}
	if err == nil {
		x.oldMade[side][dir] = true
		x.dirty(side, dirOf(dir))
	}
	return err
}

// cleanOld removes old versions whose time is up. It removes only files
// that the state says were put there, and that are still as they were.
func (x *executor) cleanOld() error {
	list, err := x.s.st.loadKept()
	if err != nil {
		return err
	}
	keep := x.s.opt.KeepOld
	if keep <= 0 {
		keep = DefaultKeepOld
	}
	before, err := x.s.st.loadPassed()
	if err != nil {
		return err
	}
	x.passed = before
	x.passed.tick(x.s.now().UnixNano(), int64((keep+2)/3))
	if len(list) > 0 && x.passed.worthSaving(before, keep) {
		x.batch.clock = &x.passed
	}
	dirs := [2]map[string]bool{{}, {}}
	for _, k := range list {
		if k.born == unborn {
			k.born = x.passed.total
			x.batch.addKept = append(x.batch.addKept, k)
			continue
		}
		if x.passed.total-k.born < int64(keep) {
			continue
		}
		if !oldPath(k.path) {
			continue
		}
		t := x.trees[k.side]
		n, err := t.lstat(k.path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			continue // perhaps next time
		case n.kind != kindFile || n.size != k.size || n.mtime != k.mtime:
			// Somebody made it theirs. It stays for good.
		default:
			if err := t.remove(k.path); err != nil {
				continue
			}
		}
		x.batch.delKept = append(x.batch.delKept, k)
		for d := dirOf(k.path); d != ""; d = dirOf(d) {
			dirs[k.side][d] = true
		}
	}
	for i, set := range dirs {
		var ds []string
		for d := range set {
			ds = append(ds, d)
		}
		sort.Slice(ds, func(i, j int) bool { return len(ds[i]) > len(ds[j]) })
		for _, d := range ds {
			x.trees[i].rmdir(d) // fails while something is left in it
		}
	}
	return x.commit()
}

// oldPath reports whether p is where keepOld puts files.
func oldPath(p string) bool {
	const head = oldName + "/"
	if len(p) < len(head)+len(oldLayout)+2 || p[:len(head)] != head {
		return false
	}
	_, err := time.Parse(oldLayout, p[len(head):len(head)+len(oldLayout)])
	return err == nil
}
