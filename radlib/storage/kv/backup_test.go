package kv

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// backupDump returns every bucket's contents and sequence.
func backupDump(t testing.TB, db *DB) map[string]map[string]string {
	t.Helper()
	out := map[string]map[string]string{}
	must(t, db.View(func(tx *Tx) error {
		names, err := tx.Buckets()
		if err != nil {
			return err
		}
		for _, n := range names {
			b, err := tx.Bucket(n)
			if err != nil {
				return err
			}
			m := map[string]string{"\x00seq": fmt.Sprint(b.Sequence())}
			for kv, err := range b.Scan(nil, nil) {
				if err != nil {
					return err
				}
				m[string(kv[0])] = string(kv[1])
			}
			out[n] = m
		}
		return nil
	}))
	return out
}

func backupSame(t testing.TB, got, want map[string]map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d buckets, want %d", len(got), len(want))
	}
	for n, w := range want {
		g := got[n]
		if len(g) != len(w) {
			t.Fatalf("bucket %q: %d entries, want %d", n, len(g), len(w))
		}
		for k, v := range w {
			if g[k] != v {
				t.Fatalf("bucket %q key %q: got %d bytes, want %d", n, k, len(g[k]), len(v))
			}
		}
	}
}

func backupOpen(t testing.TB, path string) *DB {
	t.Helper()
	db, err := Open(path, &Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	must(t, db.Check())
	return db
}

func TestNextSequence(t *testing.T) {
	db, path := tmpDB(t, nil)
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("ids")
		if err != nil {
			return err
		}
		for want := uint64(1); want <= 3; want++ {
			if got, err := b.NextSequence(); err != nil || got != want {
				t.Fatalf("NextSequence = %d, %v; want %d", got, err, want)
			}
		}
		_, err = tx.CreateBucket("plain")
		return err
	}))
	// A rolled-back transaction gives its numbers out again.
	tx, err := db.Begin(true)
	must(t, err)
	b, err := tx.Bucket("ids")
	must(t, err)
	if n, _ := b.NextSequence(); n != 4 {
		t.Fatalf("got %d, want 4", n)
	}
	must(t, tx.Rollback())
	must(t, db.View(func(tx *Tx) error {
		b, err := tx.Bucket("ids")
		if err != nil {
			return err
		}
		if b.Sequence() != 3 {
			t.Fatalf("Sequence = %d, want 3", b.Sequence())
		}
		if _, err := b.NextSequence(); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("NextSequence in a read transaction: %v", err)
		}
		// A bucket that never used a sequence keeps the 8-byte entry older
		// versions read.
		v, _, err := tx.get(tx.catalog, []byte("plain"))
		if err != nil || len(v.data) != 8 {
			t.Fatalf("catalog entry of plain: %d bytes, %v", len(v.data), err)
		}
		return nil
	}))
	must(t, db.Check())
	must(t, db.Close())

	db, err = Open(path, &Options{NoSync: true})
	must(t, err)
	defer db.Close()
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.Bucket("ids")
		if err != nil {
			return err
		}
		if n, err := b.NextSequence(); n != 4 || err != nil {
			t.Fatalf("after reopen NextSequence = %d, %v; want 4", n, err)
		}
		// Deleting the bucket resets it.
		if err := tx.DeleteBucket("ids"); err != nil {
			return err
		}
		b, err = tx.CreateBucket("ids")
		if err != nil {
			return err
		}
		if n, _ := b.NextSequence(); n != 1 {
			t.Fatalf("after DeleteBucket NextSequence = %d, want 1", n)
		}
		b.seq = 1<<64 - 1
		if _, err := b.NextSequence(); err == nil {
			t.Fatal("no error at the end of the sequence")
		}
		b.seq = 1
		return nil
	}))
	must(t, db.Check())
}

// backupFill makes a database with several buckets, overflow values, a
// sequence and many deletes, so that it has free pages.
func backupFill(t testing.TB, db *DB, marker string) {
	t.Helper()
	r := rand.New(rand.NewSource(1))
	for round := 0; round < 4; round++ {
		must(t, db.Update(func(tx *Tx) error {
			for _, name := range []string{"a", "big", "c", "empty"} {
				b, err := tx.CreateBucketIfNotExists(name)
				if err != nil {
					return err
				}
				if name == "empty" {
					continue
				}
				for i := 0; i < 1500; i++ {
					v := make([]byte, r.Intn(64))
					if name == "big" && i%50 == 0 {
						v = make([]byte, 300+r.Intn(3000))
					}
					r.Read(v)
					if err := b.Put(fmt.Appendf(nil, "k%05d", r.Intn(5000)), v); err != nil {
						return err
					}
				}
			}
			b, _ := tx.Bucket("a")
			_, err := b.NextSequence()
			if err != nil {
				return err
			}
			return b.Put([]byte("marker"), []byte(marker))
		}))
	}
	// Delete most keys: free pages, some of them holding the marker.
	must(t, db.Update(func(tx *Tx) error {
		for _, name := range []string{"a", "big", "c"} {
			b, _ := tx.Bucket(name)
			c := b.Cursor()
			var keys [][]byte
			for k, _, ok, err := c.First(); ok || err != nil; k, _, ok, err = c.Next() {
				if err != nil {
					return err
				}
				if r.Intn(10) != 0 && string(k) != "marker" {
					keys = append(keys, k)
				}
			}
			for _, k := range keys {
				if err := b.Delete(k); err != nil {
					return err
				}
			}
		}
		return nil
	}))
	must(t, db.Update(func(tx *Tx) error { return nil }))
}

func TestBackupAndCompactTo(t *testing.T) {
	for _, ps := range []int{512, 4096} {
		t.Run(fmt.Sprint(ps), func(t *testing.T) {
			db, dbPath := tmpDB(t, &Options{PageSize: ps, NoSync: true})
			defer db.Close()
			const marker = "backup-marker-0123456789"
			backupFill(t, db, marker)
			want := backupDump(t, db)
			st := db.Stats()
			if st.FreePages == 0 || st.PageSize != ps || st.Size != int64(st.Pages)*int64(ps) {
				t.Fatalf("stats after deletes: %+v", st)
			}

			dir := t.TempDir()
			bpath, cpath := filepath.Join(dir, "backup.db"), filepath.Join(dir, "compact.db")
			must(t, os.WriteFile(bpath, []byte("old"), 0o600)) // replaced
			must(t, db.Backup(bpath))
			must(t, db.CompactTo(cpath))
			if ents, _ := os.ReadDir(dir); len(ents) != 2 {
				t.Fatalf("%d files left in the directory, want 2", len(ents))
			}

			bdb := backupOpen(t, bpath)
			backupSame(t, backupDump(t, bdb), want)
			if bs := bdb.Stats(); bs.Pages != st.Pages {
				t.Fatalf("backup has %d pages, want %d", bs.Pages, st.Pages)
			}
			raw, _ := os.ReadFile(bpath)
			if int64(len(raw)) != st.Size {
				t.Fatalf("backup is %d bytes, want %d", len(raw), st.Size)
			}
			// Only the live copy of the marker is in the backup; the
			// copies on free pages were zeroed.
			if n := bytes.Count(raw, []byte(marker)); n != 1 {
				t.Fatalf("marker appears %d times in the backup, want 1", n)
			}
			if orig, _ := os.ReadFile(dbPath); bytes.Count(orig, []byte(marker)) < 2 {
				t.Fatal("the test needs stale copies of the marker on free pages")
			}

			cdb := backupOpen(t, cpath)
			backupSame(t, backupDump(t, cdb), want)
			cs := cdb.Stats()
			if cs.FreePages != 0 || cs.FreeListPages != 0 || cs.Pages*2 > st.Pages {
				t.Fatalf("compacted %d pages to %+v", st.Pages, cs)
			}

			// The compacted file works as a database.
			cdb.Close()
			wdb, err := Open(cpath, &Options{NoSync: true})
			must(t, err)
			defer wdb.Close()
			must(t, wdb.Update(func(tx *Tx) error {
				b, err := tx.Bucket("a")
				if err != nil {
					return err
				}
				if n, _ := b.NextSequence(); n != 5 {
					t.Fatalf("sequence in the compacted copy: %d, want 5", n)
				}
				for i := 0; i < 2000; i++ {
					if err := b.Put(fmt.Appendf(nil, "new%05d", i), []byte("v")); err != nil {
						return err
					}
				}
				return tx.DeleteBucket("big")
			}))
			must(t, wdb.Check())
		})
	}
}

func TestCompactToEmpty(t *testing.T) {
	db, _ := tmpDB(t, nil)
	defer db.Close()
	path := filepath.Join(t.TempDir(), "c.db")
	must(t, db.CompactTo(path))
	cdb := backupOpen(t, path)
	if s := cdb.Stats(); s.Pages != 2 {
		t.Fatalf("empty compacted database has %d pages", s.Pages)
	}
}

func TestBackupRefusesItself(t *testing.T) {
	db, path := tmpDB(t, nil)
	defer db.Close()
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("x")
		if err != nil {
			return err
		}
		return b.Put([]byte("k"), []byte("v"))
	}))
	if err := db.Backup(path); !errors.Is(err, errSelf) {
		t.Fatalf("Backup over itself: %v", err)
	}
	if err := db.CompactTo(path); !errors.Is(err, errSelf) {
		t.Fatalf("CompactTo over itself: %v", err)
	}
	must(t, db.Check())
	if err := db.Backup(filepath.Join(t.TempDir(), "missing", "b.db")); err == nil {
		t.Fatal("Backup into a missing directory succeeded")
	}
}

func TestBackupWriteAtomicCleansUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.db")
	must(t, os.WriteFile(path, []byte("keep"), 0o600))
	boom := errors.New("boom")
	if err := writeAtomic(path, func(f *os.File) error {
		f.Write([]byte("partial"))
		return boom
	}); err != boom {
		t.Fatalf("got %v", err)
	}
	ents, _ := os.ReadDir(dir)
	got, _ := os.ReadFile(path)
	if len(ents) != 1 || string(got) != "keep" {
		t.Fatalf("after a failed write: %d files, target %q", len(ents), got)
	}
}

func TestWriteToSnapshot(t *testing.T) {
	db, _ := tmpDB(t, nil)
	defer db.Close()
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("x")
		if err != nil {
			return err
		}
		return b.Put([]byte("k"), []byte("before"))
	}))
	rtx, err := db.Begin(false)
	must(t, err)
	must(t, db.Update(func(tx *Tx) error {
		b, _ := tx.Bucket("x")
		if err := b.Put([]byte("k"), []byte("after")); err != nil {
			return err
		}
		// A write transaction copies the database as it began.
		var buf bytes.Buffer
		n, err := tx.WriteTo(&buf)
		if err != nil || n != tx.Size() || int64(buf.Len()) != n {
			t.Fatalf("WriteTo in a write tx: %d bytes of %d, %v", n, tx.Size(), err)
		}
		if bytes.Contains(buf.Bytes(), []byte("after")) {
			t.Fatal("a write transaction's copy holds its uncommitted change")
		}
		return nil
	}))
	if s := db.Stats(); s.ReadTxs != 1 || s.PendingPages == 0 {
		t.Fatalf("stats with an old reader: %+v", s)
	}
	path := filepath.Join(t.TempDir(), "w.db")
	f, err := os.Create(path)
	must(t, err)
	n, err := rtx.WriteTo(f)
	must(t, err)
	must(t, f.Close())
	if n != rtx.Size() {
		t.Fatalf("wrote %d bytes, Size %d", n, rtx.Size())
	}
	must(t, rtx.Rollback())
	if _, err := rtx.WriteTo(f); !errors.Is(err, ErrClosed) {
		t.Fatalf("WriteTo after Rollback: %v", err)
	}
	if s := db.Stats(); s.ReadTxs != 0 || s.PendingPages != 0 {
		t.Fatalf("stats after the reader ended: %+v", s)
	}
	cdb := backupOpen(t, path)
	must(t, cdb.View(func(tx *Tx) error {
		b, _ := tx.Bucket("x")
		v, _, err := b.Get([]byte("k"))
		if string(v) != "before" {
			t.Fatalf("snapshot copy holds %q, want before", v)
		}
		return err
	}))
}

// TestBackupConcurrentWriters takes backups and compacted copies while
// writers add, replace and delete keys, then checks that every copy is a
// valid database whose buckets agree with each other: the "meta" bucket's
// count equals the number of keys in "items", whose ids come from
// NextSequence. Run it with -race.
func TestBackupConcurrentWriters(t *testing.T) {
	db, _ := tmpDB(t, &Options{PageSize: 512, NoSync: true})
	defer db.Close()
	must(t, db.Update(func(tx *Tx) error {
		if _, err := tx.CreateBucket("items"); err != nil {
			return err
		}
		_, err := tx.CreateBucket("meta")
		return err
	}))
	rounds := 60
	if testing.Short() {
		rounds = 25
	}
	var stop atomic.Bool
	var wg sync.WaitGroup
	errc := make(chan error, 8)
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			r := rand.New(rand.NewSource(seed))
			for !stop.Load() {
				err := db.Update(func(tx *Tx) error {
					items, _ := tx.Bucket("items")
					meta, _ := tx.Bucket("meta")
					cv, _, err := meta.Get([]byte("count"))
					if err != nil {
						return err
					}
					var count int
					fmt.Sscan(string(cv), &count)
					for i := 0; i < 1+r.Intn(20); i++ {
						id, err := items.NextSequence()
						if err != nil {
							return err
						}
						v := make([]byte, r.Intn(40))
						if r.Intn(30) == 0 {
							v = make([]byte, 200+r.Intn(1500)) // overflow
						}
						if err := items.Put(fmt.Appendf(nil, "%08d", id), v); err != nil {
							return err
						}
						count++
					}
					// Delete a random run of keys.
					c := items.Cursor()
					k, _, ok, err := c.Seek(fmt.Appendf(nil, "%08d", r.Intn(int(items.Sequence())+1)))
					var del [][]byte
					for ; ok && err == nil && len(del) < r.Intn(25); k, _, ok, err = c.Next() {
						del = append(del, k)
					}
					if err != nil {
						return err
					}
					for _, k := range del {
						if err := items.Delete(k); err != nil {
							return err
						}
						count--
					}
					return meta.Put([]byte("count"), fmt.Append(nil, count))
				})
				if err != nil {
					errc <- err
					return
				}
			}
		}(int64(w))
	}
	dir := t.TempDir()
	lastTx := db.Stats().TxID
	for i := 0; i < rounds; i++ {
		// Wait for a writer to commit since the last copy, so the copies
		// really run alongside writes even on a slow or busy runner, where
		// the copies could otherwise all finish first (radgo #53).
		for deadline := time.Now().Add(10 * time.Second); db.Stats().TxID == lastTx && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		var err error
		path := filepath.Join(dir, fmt.Sprintf("copy%d.db", i))
		if i%2 == 0 {
			err = db.Backup(path)
		} else {
			err = db.CompactTo(path)
		}
		if err != nil {
			stop.Store(true)
			t.Fatal(err)
		}
		lastTx = db.Stats().TxID
	}
	stop.Store(true)
	wg.Wait()
	close(errc)
	if s := db.Stats(); s.TxID < uint64(rounds) {
		t.Fatalf("only %d commits ran alongside %d copies", s.TxID, rounds)
	}
	for err := range errc {
		t.Fatal(err)
	}
	for i := 0; i < rounds; i++ {
		cdb := backupOpen(t, filepath.Join(dir, fmt.Sprintf("copy%d.db", i)))
		d := backupDump(t, cdb)
		items := d["items"]
		var count int
		fmt.Sscan(d["meta"]["count"], &count)
		if len(items)-1 != count { // -1: the sequence entry
			t.Fatalf("copy %d: %d items, count says %d", i, len(items)-1, count)
		}
		var seq uint64
		fmt.Sscan(items["\x00seq"], &seq)
		for k := range items {
			var id uint64
			if k[0] != 0 {
				fmt.Sscan(k, &id)
				if id > seq {
					t.Fatalf("copy %d: id %d beyond the sequence %d", i, id, seq)
				}
			}
		}
		cdb.Close()
	}
	must(t, db.Check())
}

// A transaction whose only change is NextSequence on an existing bucket
// still writes the sequence.
func TestNextSequenceOnly(t *testing.T) {
	db, path := tmpDB(t, nil)
	must(t, db.Update(func(tx *Tx) error {
		_, err := tx.CreateBucket("ids")
		return err
	}))
	var got uint64
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.Bucket("ids")
		if err != nil {
			return err
		}
		got, err = b.NextSequence()
		return err
	}))
	if got != 1 {
		t.Fatalf("NextSequence = %d, want 1", got)
	}
	must(t, db.Close())
	db, err := Open(path, &Options{NoSync: true})
	must(t, err)
	defer db.Close()
	must(t, db.View(func(tx *Tx) error {
		b, err := tx.Bucket("ids")
		if err != nil {
			return err
		}
		got = b.Sequence()
		return nil
	}))
	if got != 1 {
		t.Errorf("Sequence after reopen = %d, want 1", got)
	}
}
