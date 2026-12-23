package kv

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

func tmpDB(t testing.TB, o *Options) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kv.db")
	if o == nil {
		o = &Options{NoSync: true}
	}
	db, err := Open(path, o)
	if err != nil {
		t.Fatal(err)
	}
	return db, path
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestBasic(t *testing.T) {
	db, path := tmpDB(t, &Options{})
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("users")
		if err != nil {
			return err
		}
		for _, kv := range [][2]string{{"b", "2"}, {"a", "1"}, {"c", "3"}} {
			if err := b.Put([]byte(kv[0]), []byte(kv[1])); err != nil {
				return err
			}
		}
		if _, err := tx.CreateBucket("users"); err != ErrBucketExists {
			t.Errorf("duplicate bucket: %v", err)
		}
		if _, err := tx.CreateBucket(""); err != ErrBucketName {
			t.Errorf("empty bucket name: %v", err)
		}
		return nil
	}))
	must(t, db.Close())
	db, err := Open(path, nil)
	must(t, err)
	must(t, db.View(func(tx *Tx) error {
		b, err := tx.Bucket("users")
		if err != nil {
			return err
		}
		v, ok, err := b.Get([]byte("b"))
		if err != nil || !ok || string(v) != "2" {
			t.Errorf("Get(b) = %q %v %v", v, ok, err)
		}
		if _, ok, _ := b.Get([]byte("zz")); ok {
			t.Error("zz found")
		}
		var got []string
		for kv, err := range b.Scan(nil, nil) {
			if err != nil {
				return err
			}
			got = append(got, string(kv[0])+"="+string(kv[1]))
		}
		if strings.Join(got, ",") != "a=1,b=2,c=3" {
			t.Errorf("scan: %v", got)
		}
		got = nil
		for kv := range b.Scan([]byte("b"), []byte("c")) {
			got = append(got, string(kv[0]))
		}
		if strings.Join(got, ",") != "b" {
			t.Errorf("range scan: %v", got)
		}
		if err := b.Put([]byte("x"), nil); err != ErrReadOnly {
			t.Errorf("Put in View: %v", err)
		}
		if _, err := tx.Bucket("nope"); err != ErrBucketNotFound {
			t.Errorf("missing bucket: %v", err)
		}
		return nil
	}))
	must(t, db.Check())
	must(t, db.Close())
	if _, err := db.Begin(false); err != ErrClosed {
		t.Errorf("Begin after Close: %v", err)
	}
}

func TestErrors(t *testing.T) {
	db, _ := tmpDB(t, &Options{NoSync: true, PageSize: 512})
	defer db.Close()
	must(t, db.Update(func(tx *Tx) error {
		b, _ := tx.CreateBucket("b")
		if err := b.Put(nil, []byte("x")); err != ErrKeyEmpty {
			t.Errorf("empty key: %v", err)
		}
		if err := b.Put(make([]byte, 65), nil); err != ErrKeyTooLarge {
			t.Errorf("long key: %v", err)
		}
		if err := b.Put(make([]byte, 64), nil); err != nil {
			t.Errorf("max key: %v", err)
		}
		if err := b.Delete([]byte("absent")); err != nil {
			t.Errorf("delete absent: %v", err)
		}
		return nil
	}))
	// A failed Update leaves nothing behind.
	boom := errors.New("boom")
	if err := db.Update(func(tx *Tx) error {
		b, _ := tx.Bucket("b")
		b.Put([]byte("k"), []byte("v"))
		tx.CreateBucket("other")
		return boom
	}); err != boom {
		t.Fatal(err)
	}
	must(t, db.View(func(tx *Tx) error {
		b, _ := tx.Bucket("b")
		if _, ok, _ := b.Get([]byte("k")); ok {
			t.Error("rolled-back key present")
		}
		if names, _ := tx.Buckets(); fmt.Sprint(names) != "[b]" {
			t.Errorf("buckets: %v", names)
		}
		return nil
	}))
	// A panic rolls back and propagates.
	func() {
		defer func() { recover() }()
		db.Update(func(tx *Tx) error { panic("x") })
	}()
	must(t, db.Update(func(tx *Tx) error { return nil })) // the writer lock is free again
	if _, err := Open("/nonexistent-dir/x.db", nil); err == nil {
		t.Error("opened a database in a missing directory")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "x"), &Options{PageSize: 1000}); err == nil {
		t.Error("accepted page size 1000")
	}
}

func TestLocking(t *testing.T) {
	if !fileLocking {
		t.Skip("no file locking on this platform")
	}
	db, path := tmpDB(t, nil)
	if _, err := Open(path, nil); err != ErrLocked {
		t.Errorf("second writer: %v", err)
	}
	if _, err := Open(path, &Options{ReadOnly: true}); err != ErrLocked {
		t.Errorf("reader while writing: %v", err)
	}
	db.Close()
	r1, err := Open(path, &Options{ReadOnly: true})
	must(t, err)
	r2, err := Open(path, &Options{ReadOnly: true})
	must(t, err)
	if _, err := Open(path, nil); err != ErrLocked {
		t.Errorf("writer while reading: %v", err)
	}
	if _, err := r1.Begin(true); err != ErrReadOnly {
		t.Errorf("write tx on a read-only database: %v", err)
	}
	r1.Close()
	r2.Close()
}

func TestNotADatabase(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string][]byte{
		"text":  []byte("hello world, this is not a database at all"),
		"zeros": make([]byte, 8193), // more than a crash can leave of a new file (#167)
		"junk":  bytes.Repeat([]byte{0xAB}, 10000),
	} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, content, 0o600)
		if _, err := Open(p, nil); err == nil {
			t.Errorf("%s opened", name)
		} else if _, ok := err.(*CorruptError); !ok {
			t.Errorf("%s: %v (%T)", name, err, err)
		}
	}
}

// model is a plain map to compare against.
type model map[string]map[string]string

func (m model) clone() model {
	c := model{}
	for b, kv := range m {
		c[b] = map[string]string{}
		for k, v := range kv {
			c[b][k] = v
		}
	}
	return c
}

func randVal(r *rand.Rand, ps int) string {
	var n int
	switch r.Intn(10) {
	case 0:
		n = r.Intn(ps * 6)
	case 1:
		n = ps/4 + r.Intn(3) - 1
	default:
		n = r.Intn(40)
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Intn(256))
	}
	return string(b)
}

func randKey(r *rand.Rand, ps int, space int) string {
	if r.Intn(30) == 0 {
		return strings.Repeat("k", r.Intn(ps/8-8)+1) + fmt.Sprint(r.Intn(space))
	}
	return fmt.Sprintf("key%05d", r.Intn(space))
}

// compare checks the database against the model, through every read path.
func compare(t testing.TB, db *DB, m model) {
	t.Helper()
	must(t, db.View(func(tx *Tx) error {
		names, err := tx.Buckets()
		if err != nil {
			return err
		}
		var want []string
		for n := range m {
			want = append(want, n)
		}
		sort.Strings(want)
		if fmt.Sprint(names) != fmt.Sprint(want) {
			t.Fatalf("buckets %v, want %v", names, want)
		}
		for _, name := range want {
			b, err := tx.Bucket(name)
			if err != nil {
				return err
			}
			var keys []string
			for k := range m[name] {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			i := 0
			for kv, err := range b.Scan(nil, nil) {
				if err != nil {
					return err
				}
				if i >= len(keys) || string(kv[0]) != keys[i] || string(kv[1]) != m[name][keys[i]] {
					t.Fatalf("bucket %q entry %d: %q (%d bytes)", name, i, kv[0], len(kv[1]))
				}
				i++
			}
			if i != len(keys) {
				t.Fatalf("bucket %q: %d keys, want %d", name, i, len(keys))
			}
			// Backward.
			c := b.Cursor()
			j := len(keys) - 1
			for k, v, ok, err := c.Last(); ok; k, v, ok, err = c.Prev() {
				if err != nil {
					return err
				}
				if j < 0 || string(k) != keys[j] || string(v) != m[name][keys[j]] {
					t.Fatalf("bucket %q backward at %d", name, j)
				}
				j--
			}
			if j != -1 {
				t.Fatalf("bucket %q: backward pass stopped at %d", name, j)
			}
			// A few seeks.
			for n := 0; n < 5 && len(keys) > 0; n++ {
				probe := keys[rand.Intn(len(keys))]
				if n%2 == 1 {
					probe += "\x00"
				}
				k, _, ok, err := b.Cursor().Seek([]byte(probe))
				if err != nil {
					return err
				}
				x := sort.SearchStrings(keys, probe)
				if x == len(keys) {
					if ok {
						t.Fatalf("Seek(%q) found %q past the end", probe, k)
					}
				} else if !ok || string(k) != keys[x] {
					t.Fatalf("Seek(%q) = %q %v, want %q", probe, k, ok, keys[x])
				}
				v, ok, err := b.Get([]byte(keys[x%len(keys)]))
				if err != nil || !ok || string(v) != m[name][keys[x%len(keys)]] {
					t.Fatalf("Get(%q) wrong", keys[x%len(keys)])
				}
			}
		}
		return nil
	}))
}

func TestModel(t *testing.T) {
	for _, ps := range []int{512, 1024, 4096, 16384} {
		t.Run(fmt.Sprint(ps), func(t *testing.T) {
			db, path := tmpDB(t, &Options{NoSync: true, PageSize: ps})
			defer func() { db.Close() }()
			r := rand.New(rand.NewSource(int64(ps)))
			m := model{}
			rounds := 120
			if testing.Short() {
				rounds = 30
			}
			for round := 0; round < rounds; round++ {
				next := m.clone()
				commit := r.Intn(6) != 0
				space := []int{50, 500, 3000}[r.Intn(3)]
				err := db.Update(func(tx *Tx) error {
					for op := r.Intn(200); op >= 0; op-- {
						name := fmt.Sprintf("bk%d", r.Intn(3))
						switch x := r.Intn(100); {
						case x < 3:
							if _, ok := next[name]; ok {
								if err := tx.DeleteBucket(name); err != nil {
									return err
								}
								delete(next, name)
							}
						case x < 55:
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
						case x < 90:
							if next[name] == nil {
								continue
							}
							b, err := tx.Bucket(name)
							if err != nil {
								return err
							}
							k := randKey(r, ps, space)
							if err := b.Delete([]byte(k)); err != nil {
								return err
							}
							delete(next[name], k)
						default:
							// Delete a run of keys.
							if next[name] == nil {
								continue
							}
							b, _ := tx.Bucket(name)
							lo := randKey(r, ps, space)
							var dead []string
							for kv := range b.Scan([]byte(lo), nil) {
								dead = append(dead, string(kv[0]))
								if len(dead) >= 40 {
									break
								}
							}
							for _, k := range dead {
								if err := b.Delete([]byte(k)); err != nil {
									return err
								}
								delete(next[name], k)
							}
						}
					}
					if !commit {
						return errRollback
					}
					return nil
				})
				if commit {
					must(t, err)
					m = next
				} else if err != errRollback {
					t.Fatal(err)
				}
				if round%7 == 0 {
					compare(t, db, m)
					must(t, db.Check())
				}
				if round%25 == 24 {
					must(t, db.Close())
					var err error
					db, err = Open(path, &Options{NoSync: true})
					must(t, err)
					compare(t, db, m)
					must(t, db.Check())
				}
			}
			compare(t, db, m)
			must(t, db.Check())
		})
	}
}

var errRollback = errors.New("rollback")

// TestFileDoesNotGrow checks that freed pages are reused: rewriting the
// same data over and over must not grow the file without bound.
func TestFileDoesNotGrow(t *testing.T) {
	db, path := tmpDB(t, &Options{NoSync: true, PageSize: 1024})
	defer db.Close()
	val := bytes.Repeat([]byte("v"), 3000)
	var sizes []int64
	for round := 0; round < 60; round++ {
		must(t, db.Update(func(tx *Tx) error {
			b, _ := tx.CreateBucketIfNotExists("b")
			for i := 0; i < 100; i++ {
				if err := b.Put([]byte(fmt.Sprintf("k%03d", i)), val[:1000+round%50*40]); err != nil {
					return err
				}
			}
			return nil
		}))
		st, _ := os.Stat(path)
		sizes = append(sizes, st.Size())
	}
	if sizes[59] > sizes[20]*3/2 {
		t.Errorf("file grew from %d to %d bytes while rewriting the same keys", sizes[20], sizes[59])
	}
	must(t, db.Check())
}

// TestSnapshots checks that a reader keeps seeing its own version while
// writers change and delete everything, and that pages a reader needs are not
// reused.
func TestSnapshots(t *testing.T) {
	db, _ := tmpDB(t, &Options{NoSync: true, PageSize: 512})
	defer db.Close()
	put := func(gen int) {
		must(t, db.Update(func(tx *Tx) error {
			b, _ := tx.CreateBucketIfNotExists("b")
			for i := 0; i < 300; i++ {
				if err := b.Put([]byte(fmt.Sprintf("k%04d", i)), bytes.Repeat([]byte{byte(gen)}, 50+i%700)); err != nil {
					return err
				}
			}
			return nil
		}))
	}
	put(1)
	r1, err := db.Begin(false)
	must(t, err)
	put(2)
	r2, err := db.Begin(false)
	must(t, err)
	must(t, db.Update(func(tx *Tx) error { return tx.DeleteBucket("b") }))
	put(3)
	put(4)
	verify := func(tx *Tx, gen int) {
		b, err := tx.Bucket("b")
		must(t, err)
		n := 0
		for kv, err := range b.Scan(nil, nil) {
			must(t, err)
			if len(kv[1]) != 50+n%700 || kv[1][0] != byte(gen) || kv[1][len(kv[1])-1] != byte(gen) {
				t.Fatalf("generation %d: key %s has the wrong value", gen, kv[0])
			}
			n++
		}
		if n != 300 {
			t.Fatalf("generation %d: %d keys", gen, n)
		}
	}
	verify(r1, 1)
	verify(r2, 2)
	r1.Rollback()
	put(5)
	verify(r2, 2)
	r2.Rollback()
	put(6)
	must(t, db.Check())
	// With no readers left, everything pending is reusable.
	db.mu.Lock()
	db.release()
	left := len(db.pending)
	db.mu.Unlock()
	if left != 0 {
		t.Errorf("%d pending lists remain with no readers", left)
	}
}

func TestConcurrent(t *testing.T) {
	db, _ := tmpDB(t, &Options{NoSync: true, PageSize: 1024})
	defer db.Close()
	// The writer keeps the invariant that all keys hold the same number.
	must(t, db.Update(func(tx *Tx) error {
		b, _ := tx.CreateBucket("b")
		for i := 0; i < 200; i++ {
			b.Put([]byte(fmt.Sprintf("k%03d", i)), []byte("0"))
		}
		return nil
	}))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				err := db.View(func(tx *Tx) error {
					b, err := tx.Bucket("b")
					if err != nil {
						return err
					}
					var first string
					for kv, err := range b.Scan(nil, nil) {
						if err != nil {
							return err
						}
						if first == "" {
							first = string(kv[1])
						} else if string(kv[1]) != first {
							return fmt.Errorf("torn snapshot: %q and %q", first, kv[1])
						}
					}
					return nil
				})
				if err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for gen := 1; gen <= 150; gen++ {
		must(t, db.Update(func(tx *Tx) error {
			b, _ := tx.Bucket("b")
			for i := 0; i < 200; i++ {
				if err := b.Put([]byte(fmt.Sprintf("k%03d", i)), []byte(fmt.Sprint(gen))); err != nil {
					return err
				}
			}
			return nil
		}))
	}
	close(stop)
	wg.Wait()
	must(t, db.Check())
}

func TestLargeValues(t *testing.T) {
	db, path := tmpDB(t, &Options{NoSync: true, PageSize: 4096})
	r := rand.New(rand.NewSource(3))
	want := map[string][]byte{}
	must(t, db.Update(func(tx *Tx) error {
		b, _ := tx.CreateBucket("b")
		for _, n := range []int{0, 1, 1023, 1024, 1025, 4080, 4081, 8160, 100000, 3 << 20} {
			v := make([]byte, n)
			r.Read(v)
			k := fmt.Sprintf("size%d", n)
			want[k] = v
			if err := b.Put([]byte(k), v); err != nil {
				return err
			}
		}
		return nil
	}))
	db.Close()
	db, err := Open(path, nil)
	must(t, err)
	defer db.Close()
	must(t, db.View(func(tx *Tx) error {
		b, _ := tx.Bucket("b")
		for k, v := range want {
			got, ok, err := b.Get([]byte(k))
			if err != nil || !ok || !bytes.Equal(got, v) {
				t.Errorf("%s: ok=%v err=%v len=%d want %d", k, ok, err, len(got), len(v))
			}
		}
		return nil
	}))
	must(t, db.Check())
	// Deleting them gives every page back.
	must(t, db.Update(func(tx *Tx) error { return tx.DeleteBucket("b") }))
	must(t, db.Check())
}

func BenchmarkPut(b *testing.B) {
	db, _ := tmpDB(b, &Options{NoSync: true})
	defer db.Close()
	b.ResetTimer()
	tx, _ := db.Begin(true)
	bk, _ := tx.CreateBucket("b")
	for i := 0; i < b.N; i++ {
		if i%10000 == 9999 {
			if err := tx.Commit(); err != nil {
				b.Fatal(err)
			}
			tx, _ = db.Begin(true)
			bk, _ = tx.Bucket("b")
		}
		bk.Put([]byte(fmt.Sprintf("key%09d", (i*7919)%1000003)), []byte("value value value"))
	}
	tx.Commit()
}
