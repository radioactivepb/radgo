package kv

import (
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strconv"
	"sync"
	"testing"
)

var errCrash = errors.New("crash")

// memFile is a file that can lose power. Writes are visible at once but only
// durable after Sync; crashImage returns what a crash could leave behind: the
// last synced state plus any subset of the later writes, each possibly cut
// short at a sector boundary.
type memFile struct {
	mu      sync.Mutex
	stable  []byte
	cur     []byte
	pend    []memWrite
	budget  int // operations left before the power fails; <0 = unlimited
	crashed bool
	syncs   int
}

type memWrite struct {
	off  int64
	data []byte
}

func newMemFile(content []byte) *memFile {
	return &memFile{stable: append([]byte(nil), content...), cur: append([]byte(nil), content...), budget: -1}
}

func (f *memFile) op() error {
	if f.crashed {
		return errCrash
	}
	if f.budget == 0 {
		f.crashed = true
		return errCrash
	}
	if f.budget > 0 {
		f.budget--
	}
	return nil
}

func apply(dst []byte, off int64, data []byte) []byte {
	if end := int(off) + len(data); end > len(dst) {
		dst = append(dst, make([]byte, end-len(dst))...)
	}
	copy(dst[off:], data)
	return dst
}

func (f *memFile) WriteAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.op(); err != nil {
		return 0, err
	}
	f.pend = append(f.pend, memWrite{off, append([]byte(nil), p...)})
	f.cur = apply(f.cur, off, p)
	return len(p), nil
}

func (f *memFile) ReadAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if off >= int64(len(f.cur)) {
		return 0, io.EOF
	}
	n := copy(p, f.cur[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (f *memFile) Sync() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.op(); err != nil {
		return err
	}
	for _, w := range f.pend {
		f.stable = apply(f.stable, w.off, w.data)
	}
	f.pend = nil
	f.syncs++
	return nil
}

func (f *memFile) Truncate(int64) error { return nil }
func (f *memFile) Close() error         { return nil }

// crashImage is the file as found after the power failure.
func (f *memFile) crashImage(r *rand.Rand) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	img := append([]byte(nil), f.stable...)
	for _, w := range f.pend {
		switch r.Intn(4) {
		case 0: // lost
		case 1: // torn at a sector boundary
			sectors := (len(w.data) + 511) / 512
			keep := r.Intn(sectors + 1)
			n := min(len(w.data), keep*512)
			img = apply(img, w.off, w.data[:n])
		default:
			img = apply(img, w.off, w.data)
		}
	}
	return img
}

func memOpen(t testing.TB, content []byte, ps int) *DB {
	t.Helper()
	db, err := open(newMemFile(content), len(content) == 0, &Options{PageSize: ps})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return db
}

// TestCrash cuts the power at every point of random commits, in every way the
// disk could have reordered or torn the writes, and requires the database to
// reopen to either the old state or the new one, never a mixture.
func TestCrash(t *testing.T) {
	for _, ps := range []int{512, 2048} {
		t.Run(fmt.Sprint(ps), func(t *testing.T) {
			r := rand.New(rand.NewSource(int64(ps) + 11 + crashSeed()))
			db := memOpen(t, nil, ps)
			m := model{}
			iters := 400
			if testing.Short() {
				iters = 80
			}
			crashes := 0
			for it := 0; it < iters; it++ {
				mf := db.f.(*memFile)
				next := m.clone()
				// How many I/O operations the commit may perform before the
				// power fails; sometimes it finishes.
				mf.mu.Lock()
				mf.budget = r.Intn(10)
				mf.mu.Unlock()
				space := []int{30, 300}[r.Intn(2)]
				err := db.Update(func(tx *Tx) error {
					for op := r.Intn(60); op >= 0; op-- {
						name := fmt.Sprintf("bk%d", r.Intn(2))
						switch x := r.Intn(10); {
						case x == 0 && next[name] != nil:
							if err := tx.DeleteBucket(name); err != nil {
								return err
							}
							delete(next, name)
						case x < 7:
							b, err := tx.CreateBucketIfNotExists(name)
							if err != nil {
								return err
							}
							if next[name] == nil {
								next[name] = map[string]string{}
							}
							k, v := randKey(r, ps, space), randVal(r, ps)
							if err := b.Put([]byte(k), []byte(v)); err != nil {
								return err
							}
							next[name][k] = v
						default:
							if next[name] == nil {
								continue
							}
							b, _ := tx.Bucket(name)
							k := randKey(r, ps, space)
							if err := b.Delete([]byte(k)); err != nil {
								return err
							}
							delete(next[name], k)
						}
					}
					return nil
				})
				if err == nil {
					m = next
					continue
				}
				if !errors.Is(err, errCrash) {
					t.Fatalf("iteration %d: %v", it, err)
				}
				crashes++
				img := mf.crashImage(r)
				ndb, err := open(newMemFile(img), false, &Options{})
				if err != nil {
					t.Fatalf("iteration %d: reopen after crash: %v", it, err)
				}
				if err := ndb.Check(); err != nil {
					t.Fatalf("iteration %d: check after crash: %v", it, err)
				}
				// Old state or new state.
				if sameContent(ndb, m) {
				} else if sameContent(ndb, next) {
					m = next
				} else {
					t.Fatalf("iteration %d: database is neither the old nor the new state", it)
				}
				db = ndb
			}
			if crashes < iters/4 {
				t.Errorf("only %d crashes in %d iterations", crashes, iters)
			}
			if err := db.Check(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func sameContent(db *DB, m model) bool {
	ok := true
	db.View(func(tx *Tx) error {
		names, err := tx.Buckets()
		if err != nil || len(names) != len(m) {
			ok = false
			return nil
		}
		for _, n := range names {
			b, err := tx.Bucket(n)
			if err != nil || m[n] == nil {
				ok = false
				return nil
			}
			cnt := 0
			for kv, err := range b.Scan(nil, nil) {
				if err != nil || m[n][string(kv[0])] != string(kv[1]) {
					ok = false
					return nil
				}
				cnt++
			}
			if cnt != len(m[n]) {
				ok = false
				return nil
			}
		}
		return nil
	})
	return ok
}

// TestTornMeta damages each meta page in turn: the other one must carry the
// database, or the damage must be reported.
func TestTornMeta(t *testing.T) {
	db := memOpen(t, nil, 1024)
	for i := 0; i < 3; i++ {
		must(t, db.Update(func(tx *Tx) error {
			b, _ := tx.CreateBucketIfNotExists("b")
			return b.Put([]byte(fmt.Sprint("k", i)), []byte("v"))
		}))
	}
	img := append([]byte(nil), db.f.(*memFile).cur...)
	for slot := 0; slot < 2; slot++ {
		bad := append([]byte(nil), img...)
		for i := 0; i < 60; i++ {
			bad[slot*1024+i] ^= 0xff
		}
		ndb, err := open(newMemFile(bad), false, &Options{})
		if err != nil {
			t.Fatalf("slot %d damaged: %v", slot, err)
		}
		if err := ndb.Check(); err != nil {
			t.Fatalf("slot %d damaged: %v", slot, err)
		}
	}
	for i := range img[:2048] {
		img[i] = 0
	}
	if _, err := open(newMemFile(img), false, &Options{}); err == nil {
		t.Error("opened a database with both meta pages destroyed")
	}
}

// crashSeed lets a longer run explore other schedules: KV_SEED=n.
func crashSeed() int64 {
	n, _ := strconv.ParseInt(os.Getenv("KV_SEED"), 10, 64)
	return n * 1000
}
