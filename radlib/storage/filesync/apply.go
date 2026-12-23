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
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	bufferSize  = 1 << 20
	commitSteps = 64
	commitEvery = 2 * time.Second
)

// errFull is wrapped by errors that mean that the disk is full.
var errFull = errors.New("disk full")

// errCrossDevice is wrapped by move when the two paths are on different
// file systems.
var errCrossDevice = errors.New("different file systems")

// errLater is returned by a step that changes only the state and has to wait
// for the next run.
var errLater = errors.New("later")

// executor carries out a plan.
type executor struct {
	*run
	id     string // of this run, in the names of its temporary files
	n      int    // temporary names given out
	res    *Result
	batch  batch
	steps  int // since the last commit
	last   time.Time
	dirs   [2]map[string]bool // folders whose names changed since the last commit
	held   map[*step]*aside
	clocks [2]struct {
		asked, known bool
		ahead        int64 // of ours, in nanoseconds
	}
	oldDir  [2]string // this run's folder of old versions, once made
	oldMade [2]map[string]bool
	oldUsed [2]bool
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
	}
	s.gen++
	var id [4]byte
	rand.Read(id[:])
	x := &executor{
		run: r, id: hex.EncodeToString(id[:]), res: res, last: time.Now(),
		dirs:    [2]map[string]bool{{}, {}},
		oldMade: [2]map[string]bool{{}, {}},
		held:    make(map[*step]*aside),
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
	}
	return res, err
}

// dropped returns the state change that forgets p.dropped.
func dropped(p *Plan) map[string]*record {
	files := make(map[string]*record, len(p.dropped))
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
	// is. Entries of earlier runs stay while their files do.
	x.batch.files = dropped(p)
	for _, a := range p.journal {
		if p.found[heldAt{a.side, path.Base(a.held)}] {
			continue // perhaps in a folder that was renamed
		}
		if _, err := x.trees[a.side].lstat(a.held); errors.Is(err, fs.ErrNotExist) {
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
				if err := x.openOld(st.Side); err != nil {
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
	if err := x.commit(); err != nil {
		return err
	}

	var fatal error
	for _, st := range p.steps {
		if err := x.ctx.Err(); err != nil {
			fatal = fmt.Errorf("filesync: %w", err)
			break
		}
		if !ready(st) {
			continue
		}
		if !st.hidden {
			x.prog.Side, x.prog.Path = st.Side, st.Path
			x.report()
		}
		if err := x.do(st); err != nil {
			if cerr := x.ctx.Err(); cerr != nil {
				fatal = fmt.Errorf("filesync: %w", cerr)
				break
			}
			if errors.Is(err, errFull) && st.Op != Restore {
				fatal = fmt.Errorf("filesync: %w", err)
				break
			}
			if errors.Is(err, errLater) {
				continue
			}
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
		} else {
			x.finished(st)
		}
		if x.steps++; x.steps >= commitSteps || time.Since(x.last) >= commitEvery {
			if err := x.commit(); err != nil {
				return err
			}
		}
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
	if !st.hidden {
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
	if st.seen == 0 || st.mtime == noTime {
		return
	}
	c := &x.clocks[side]
	if !c.asked {
		c.asked = true
		if t, err := x.trees[side].clock(x.name("", "t")); err == nil {
			c.known, c.ahead = true, t-x.s.now().UnixNano()
		}
	}
	if !c.known {
		return
	}
	last := st.mtime
	if st.ctime != 0 {
		last = min(last, st.ctime)
	}
	if last < st.seen+c.ahead-int64(oldEnough) {
		st.seen, st.unsure = 0, false
	}
	// Without a change time, a copy of a file from a side whose clock is
	// ahead would have to be read again and again until that time comes.
	// That a change is made just then is not worth it.
	if st.ctime == 0 && st.mtime > x.s.now().UnixNano()+c.ahead+int64(oldEnough) {
		st.seen, st.unsure = 0, false
	}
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
		for d := range dirs {
			if err := x.trees[i].syncDir(d); err != nil {
				if n, lerr := x.trees[i].lstat(d); lerr == nil && n.kind == kindDir {
					return fmt.Errorf("filesync: %w", err)
				}
				// The folder is not there any more, by our doing or the
				// user's. Then say nothing new about its files: the next
				// run finds out how they are.
				for p, r := range x.batch.files {
					if r != nil && dirOf(p) == d {
						delete(x.batch.files, p)
					}
				}
			}
			delete(dirs, d)
		}
	}
	if x.s.beforeCommit != nil {
		if err := x.s.beforeCommit(); err != nil {
			return err
		}
	}
	err := x.s.st.write(&x.batch)
	x.batch = batch{}
	return err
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
	case Copy:
		return x.copy(st)
	case Replace:
		return x.replace(st)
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
		if r != nil && r.kind == kindDir {
			x.dirty(A, dirOf(p))
			x.dirty(B, dirOf(p))
		}
	}
	for i, it := range st.equal {
		if it == nil {
			continue
		}
		for p, r := range st.files {
			x.dirty(Side(i), dirOf(p))
			x.settle(Side(i), &r.side[i])
			if r.side[i].seen == 0 {
				continue
			}
			// Written not long ago, so perhaps not on disk yet.
			f, err := x.trees[i].open(p, it.node)
			if err != nil {
				return errLater
			}
			r.side[i].unsure = f.sync() != nil
			f.Close()
		}
	}
	return nil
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
	err := x.trees[st.Side].rmdir(st.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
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
		if aerr != nil || berr != nil || !t.same(a, b) {
			return ErrChanged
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

// fetched is a finished copy under a temporary name.
type fetched struct {
	tmp  string
	node node
	hash digest
	src  stamp
	// unsure means that the source may not be on disk yet.
	unsure bool
}

// fetch copies the file p on side from into a temporary file in dir on side
// to. The copy is complete and on disk when it returns.
func (x *executor) fetch(from Side, p string, src *item, to Side, dir string, perm fs.FileMode, exact bool) (*fetched, error) {
	seen := x.s.now()
	f, err := x.trees[from].open(p, src.node)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := &fetched{tmp: x.name(dir, "t")}
	w, err := x.trees[to].create(out.tmp, perm, exact)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			w.Close()
			x.trees[to].remove(out.tmp)
		}
	}()
	h := sha256.New()
	if _, err := x.pour(io.MultiWriter(w, h), f, src.size, func(n int64) {
		x.res.Bytes += n
		x.prog.Bytes += n
		x.report()
	}); err != nil {
		return nil, err
	}
	h.Sum(out.hash[:0])
	if out.node, err = w.finish(src.mtime); err != nil {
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
	out.unsure = f.sync() != nil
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
	rec.side[to.other()].unsure = f.unsure
	x.remember(p, rec)
}

func (x *executor) copy(st *step) error {
	if st.after != nil {
		st.Path = st.after.NewPath
	}
	f, err := x.fetch(st.Side.other(), st.Path, st.src, st.Side, dirOf(st.Path), st.src.perm, false)
	if err != nil {
		return err
	}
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

func (x *executor) replace(st *step) error {
	t, p, held := x.trees[st.Side], st.Path, x.held[st].held
	if err := x.still(st.Side, p, st.dst); err != nil {
		return err
	}
	f, err := x.fetch(st.Side.other(), p, st.src, st.Side, dirOf(p), st.dst.perm, true)
	if err != nil {
		return err
	}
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
	err = t.swap(held, p)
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
	n, err := x.trees[side].lstat(held)
	if err != nil {
		return n, err
	}
	if n.kind != kindFile {
		return n, ErrChanged
	}
	h, err := x.readHash(side, held, n)
	if err != nil {
		return n, err
	}
	if h != want {
		return n, ErrChanged
	}
	return n, nil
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
		if err := t.syncDir(dirOf(held)); err != nil {
			return err
		}
		if now, err := t.lstat(held); err != nil || !now.sameStamp(n) {
			return ErrChanged
		}
		return t.remove(held)
	}
	if err := x.openOld(side); err != nil {
		return err
	}
	to := join(x.oldDir[side], p)
	if err := x.ensureDirs(side, dirOf(to)); err != nil {
		return err
	}
	err := t.move(held, to)
	if errors.Is(err, errCrossDevice) {
		var f *fetched
		if f, err = x.fetch(side, held, &item{node: n}, side, dirOf(to), n.perm, true); err != nil {
			return err
		}
		if err = t.move(f.tmp, to); err != nil {
			t.remove(f.tmp)
			return err
		}
		if err = t.syncDir(dirOf(to)); err != nil {
			return err
		}
		n = f.node
		err = t.remove(held)
	}
	if err != nil {
		return err
	}
	x.dirty(side, dirOf(to))
	x.batch.addKept = append(x.batch.addKept, kept{side: side, path: to, size: n.size, mtime: n.mtime, when: x.s.now().UnixNano(), hash: hash})
	x.oldUsed[side] = true
	return nil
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

// closeOld removes the folders of openOld if nothing was put there.
func (x *executor) closeOld() {
	for i, d := range x.oldDir {
		if d != "" && !x.oldUsed[i] {
			x.trees[i].rmdir(d)
			x.trees[i].rmdir(oldName) // fails while there are others in it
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
	now := x.s.now()
	dirs := [2]map[string]bool{{}, {}}
	for _, k := range list {
		if age := now.Sub(time.Unix(0, k.when)); age < keep {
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
