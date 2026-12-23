package kv

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestIssue167UnfinishedCreate opens every file that a crash can leave
// while Open creates a database, and uses it as a new one.
func TestIssue167UnfinishedCreate(t *testing.T) {
	type state struct {
		name string
		data []byte
	}
	img := newFile(defaultPage)
	states := []state{
		{"first page only", img[:4096]},
		{"half of the first page", img[:2048]},
		{"zero bytes", make([]byte, 8192)},
		{"only the second page", append(make([]byte, 4096), img[4096:]...)},
		{"one zero byte", make([]byte, 1)},
		{"part of the second page", img[:6000]},
		{"all but one byte", img[:8191]},
		{"part of the meta, then zero bytes", append(bytes.Clone(img[:30]), make([]byte, 8162)...)},
	}
	for n := len(magic); n <= metaLen+1; n++ {
		states = append(states, state{fmt.Sprint(n, " bytes"), img[:n]})
	}
	path := filepath.Join(t.TempDir(), "db")
	for _, st := range states {
		must(t, os.WriteFile(path, st.data, 0o600))
		if _, err := Open(path, &Options{ReadOnly: true}); err == nil {
			t.Errorf("%s: opened read-only", st.name)
		}
		if b, _ := os.ReadFile(path); !bytes.Equal(b, st.data) {
			t.Errorf("%s: changed by a read-only Open", st.name)
		}
		useNew(t, st.name, path, nil, defaultPage)
	}
	// Another page size: the file's own where its meta is whole, else the
	// one asked for.
	for ps := 512; ps <= 65536; ps *= 2 {
		img := newFile(ps)
		for _, n := range []int{metaLen, ps, 2*ps - 1} {
			must(t, os.WriteFile(path, img[:n], 0o600))
			useNew(t, fmt.Sprintf("page size %d, %d bytes", ps, n), path, nil, ps)
		}
		must(t, os.WriteFile(path, make([]byte, 2*ps), 0o600))
		useNew(t, fmt.Sprintf("page size %d, zero bytes", ps), path, &Options{PageSize: ps}, ps)
	}
}

// useNew opens the database at path, which must be empty and of page size
// ps, writes to it and finds that after another Open.
func useNew(t *testing.T, name, path string, o *Options, ps int) {
	t.Helper()
	db, err := Open(path, o)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	if !sameContent(db, model{}) || db.ps != ps {
		t.Errorf("%s: not a new database of page size %d", name, ps)
	}
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucketIfNotExists("b")
		if err != nil {
			return err
		}
		return b.Put([]byte("k"), []byte("v"))
	}))
	must(t, db.Close())
	db, err = Open(path, nil)
	if err != nil {
		t.Errorf("%s: second Open: %v", name, err)
		return
	}
	defer db.Close()
	if err := db.Check(); err != nil || !sameContent(db, model{"b": {"k": "v"}}) {
		t.Errorf("%s: content lost, Check: %v", name, err)
	}
}

// TestIssue167LeavesOtherFiles checks that Open changes no file that could
// be anything but an unfinished new database.
func TestIssue167LeavesOtherFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	img := newFile(defaultPage)
	with := func(at int, b byte) []byte {
		c := bytes.Clone(img)
		c[at] = b
		return c
	}
	files := map[string][]byte{
		"text":                    []byte("hello"),
		"one letter of the magic": []byte("R"),
		"most of the magic":       []byte(magic[:7]),
		"zero bytes, too many":    make([]byte, 8193),
		"zero bytes, then one":    append(make([]byte, 8191), 1),
		"damaged meta":            with(20, 1),
		"first page, then text":   append(bytes.Clone(img[:4096]), "x"...),
		"data after the meta":     with(100, 1)[:4096],
	}
	// A database that has data: whatever is lost of it, Open must not make
	// a new one of the rest, as long as the rest has any of the data.
	must(t, os.RemoveAll(path))
	db, err := Open(path, nil)
	must(t, err)
	for i := range 3 {
		must(t, db.Update(func(tx *Tx) error {
			b, err := tx.CreateBucketIfNotExists("b")
			if err != nil {
				return err
			}
			return b.Put([]byte{byte(i)}, []byte("v"))
		}))
	}
	must(t, db.Close())
	full, err := os.ReadFile(path)
	must(t, err)
	for _, n := range []int{60, 4096, 4097, 8192, 8193} {
		files[fmt.Sprint("database cut to ", n)] = full[:n]
	}
	files["database without its meta pages"] = append(make([]byte, 8192), full[8192:]...)
	files["database without its first page"] = append(make([]byte, 4096), full[4096:8192]...)

	for name, data := range files {
		must(t, os.WriteFile(path, data, 0o600))
		db, err := Open(path, nil)
		var ce *CorruptError
		if !errors.As(err, &ce) {
			t.Errorf("%s: %v, want a CorruptError", name, err)
			if err == nil {
				db.Close()
			}
		}
		if b, _ := os.ReadFile(path); !bytes.Equal(b[:min(len(b), len(data))], data) || len(b) != len(data) {
			t.Errorf("%s: changed", name)
		}
	}
}

// badSector fails every read that touches the byte at.
type badSector struct {
	*memFile
	at int64
}

func (f badSector) ReadAt(p []byte, off int64) (int, error) {
	if off <= f.at && f.at < off+int64(len(p)) {
		return 0, errors.New("input/output error")
	}
	return f.memFile.ReadAt(p, off)
}

// TestIssue167BadSector checks that looking for an unfinished file does
// not make one unreadable page keep the rest of a small database closed.
func TestIssue167BadSector(t *testing.T) {
	db := memOpen(t, nil, 512)
	must(t, db.Update(func(tx *Tx) error {
		_, err := tx.CreateBucketIfNotExists("b")
		return err
	}))
	f := badSector{db.f.(*memFile), 2*512 + 1}
	if _, ok := unfinished(f, int64(len(f.cur)), &Options{}); ok {
		t.Error("taken for an unfinished file")
	}
	if _, err := open(f, false, &Options{}); err != nil {
		t.Error(err)
	}
}

// TestIssue167PowerCut cuts the power at each point of a creation and of
// the creation again after it.
func TestIssue167PowerCut(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := range 2000 {
		ps := 512 << r.Intn(4)
		var img []byte
		for range 1 + r.Intn(3) { // crash, and crash again while repairing it
			f := newMemFile(img)
			f.budget = r.Intn(3)
			o := &Options{PageSize: ps}
			create := len(img) == 0
			if !create {
				p, c := unfinished(f, int64(len(img)), o)
				if create = c; c {
					o.PageSize = p
				}
			}
			open(f, create, o)
			img = f.crashImage(r)
		}
		path := filepath.Join(t.TempDir(), "db")
		must(t, os.WriteFile(path, img, 0o600))
		db, err := Open(path, &Options{PageSize: ps, NoSync: true})
		if err != nil {
			t.Fatalf("%d: %d bytes of page size %d: %v", i, len(img), ps, err)
		}
		if !sameContent(db, model{}) {
			t.Fatalf("%d: not empty", i)
		}
		must(t, db.Close())
	}
}

// TestIssue167Race opens an unfinished file many times at once: each Open
// gets the lock or ErrLocked, and none makes the database new again after
// another has committed to it.
func TestIssue167Race(t *testing.T) {
	if !fileLocking {
		t.Skip("no file locking on this platform")
	}
	dir := t.TempDir()
	for round := range 20 {
		path := filepath.Join(dir, fmt.Sprint(round))
		must(t, os.WriteFile(path, newFile(defaultPage)[:4096], 0o600))
		want := model{"b": {}}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for g := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				db, err := Open(path, &Options{NoSync: true})
				if err != nil {
					if !errors.Is(err, ErrLocked) {
						t.Error(err)
					}
					return
				}
				key := fmt.Sprint("key", g)
				if err := db.Update(func(tx *Tx) error {
					b, err := tx.CreateBucketIfNotExists("b")
					if err != nil {
						return err
					}
					return b.Put([]byte(key), []byte("v"))
				}); err != nil {
					t.Error(err)
				}
				mu.Lock()
				want["b"][key] = "v"
				mu.Unlock()
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		db, err := Open(path, nil)
		must(t, err)
		if !sameContent(db, want) {
			t.Errorf("round %d: a commit was lost, want %v", round, want)
		}
		must(t, db.Close())
	}
}
