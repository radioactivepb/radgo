//go:build !plan9

package table_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/kv/table"
)

// These variables make TestTableKill run longer or elsewhere:
//
//   - RADLIB_TABLE_KILL is how long it runs, such as 10m;
//   - RADLIB_TABLE_SEED is the first database, to repeat one (the points at
//     which it is killed differ);
//   - RADLIB_TABLE_DIR is where the databases are made. It may be on a small
//     disk that gets full.
const tableChildEnv = "RADLIB_TABLE_CHILD"

// isFull reports whether err means that the disk is full.
func isFull(err error) bool { return errors.Is(err, syscall.ENOSPC) }

type killRec struct {
	ID, Email string
	Tags      []string
	Body      []byte
	Rev       int // how many migrations it has been through
}

// killSchema is at a schema version, with one of several sets of indexes.
func killSchema(version, variant int) table.Schema[killRec] {
	s := table.Schema[killRec]{
		Name: "recs",
		Key:  func(r killRec) []byte { return []byte(r.ID) },
		Indexes: []table.Index[killRec]{{Name: "email", Unique: true, Key: func(r killRec) []byte {
			if r.Email == "" {
				return nil
			}
			return []byte(r.Email)
		}}},
	}
	if variant%2 == 0 {
		s.Indexes = append(s.Indexes, table.Index[killRec]{Name: "tag", Keys: func(r killRec) (out [][]byte) {
			for _, t := range r.Tags {
				out = append(out, []byte(t))
			}
			return out
		}})
	}
	if variant%3 == 0 {
		// Once unique and once not: it is rebuilt when it becomes unique, and
		// after a migration.
		s.Indexes = append(s.Indexes, table.Index[killRec]{Name: "size", Unique: variant%2 == 0, Key: func(r killRec) []byte {
			if variant%2 == 0 {
				return table.Tuple(table.Int64(int64(len(r.Body))), []byte(r.ID))
			}
			return table.Int64(int64(len(r.Body)))
		}})
	}
	for range version {
		s.Migrations = append(s.Migrations, func(data []byte) ([]byte, error) {
			var r killRec
			if err := (table.CBOR[killRec]{}).Unmarshal(data, &r); err != nil {
				return nil, err
			}
			r.Rev++
			return table.CBOR[killRec]{}.Marshal(r)
		})
	}
	return s
}

// killNew opens the collection with a set of indexes, or with set 0, which
// has them all, when the file has a unique index that the set lacks: that
// goes only with a migration.
func killNew(db *kv.DB, version, variant int) (*table.Collection[killRec], error) {
	c, err := table.New(db, killSchema(version, variant))
	if errors.Is(err, table.ErrNewerSchema) {
		c, err = table.New(db, killSchema(version, 0))
	}
	return c, err
}

// killOpen is kv.Open after a kill: Linux can take a moment to drop the lock
// of a process that is gone.
func killOpen(path string, o *kv.Options) (*kv.DB, error) {
	for i := 0; ; i++ {
		db, err := kv.Open(path, o)
		if !errors.Is(err, kv.ErrLocked) || i == 100 {
			return db, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// killTx does transaction n: what it does depends on seed and n alone. put
// and del are called for each change, and put tells whether the record was
// refused as a duplicate.
func killTx(seed int64, n int, small bool, put func(killRec) (bool, error), del func(id string) error) error {
	r := rand.New(rand.NewSource(seed + int64(n)*1_000_003))
	id := func() string { return fmt.Sprintf("k%03d", r.Intn(200)) }
	ops := 1 + r.Intn(1+r.Intn(60))
	dels := 4
	if small {
		ops, dels = 1+r.Intn(3), 1 // to make room
	}
	for range ops {
		if r.Intn(dels) == 0 {
			if err := del(id()); err != nil {
				return err
			}
			continue
		}
		rec := killRec{ID: id()}
		if r.Intn(3) > 0 {
			rec.Email = fmt.Sprintf("e%d", r.Intn(250))
		}
		for range r.Intn(4) {
			rec.Tags = append(rec.Tags, []string{"x", "y", "x\x00", "", "\u65e5"}[r.Intn(5)])
		}
		if r.Intn(3) == 0 {
			rec.Body = []byte(strings.Repeat(string(rune('a'+r.Intn(26))), r.Intn(4000)))
		}
		if _, err := put(rec); err != nil {
			return err
		}
	}
	return nil
}

type killModel map[string]killRec

func (m killModel) put(r killRec) (bool, error) {
	for id, o := range m {
		if id != r.ID && r.Email != "" && o.Email == r.Email {
			return true, nil
		}
	}
	m[r.ID] = r
	return false, nil
}

func (m killModel) del(id string) error { delete(m, id); return nil }

func (m killModel) migrate() {
	for id, r := range m {
		r.Rev++
		m[id] = r
	}
}

// killCommitted returns the last transaction in the database.
func killCommitted(tx *kv.Tx) (n int, err error) {
	b, err := tx.Bucket("log")
	if err != nil {
		if errors.Is(err, kv.ErrBucketNotFound) {
			err = nil
		}
		return 0, err
	}
	v, _, err := b.Get([]byte("n"))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(string(v))
}

// TestTableKillChild is the writer that TestTableKill kills. It says what it
// is about to do and what is done.
func TestTableKillChild(t *testing.T) {
	args := strings.Split(os.Getenv(tableChildEnv), "\n")
	if len(args) != 5 {
		t.Skip("run by TestTableKill")
	}
	go func() { // it must not outlive its parent
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	die := func(what string, err error) {
		fmt.Println("error", what, err)
		os.Exit(1)
	}
	num := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil {
			die("argument", err)
		}
		return n
	}
	seed, version, pageSize, n := int64(num(args[1])), num(args[2]), num(args[3]), num(args[4])
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	db, err := killOpen(args[0], &kv.Options{PageSize: pageSize, NoSync: r.Intn(2) == 0, CachePages: 1 + r.Intn(200)})
	if err != nil {
		die("open", err)
	}
	var mu sync.RWMutex // c is not to change while the reader uses it
	var c *table.Collection[killRec]
	open := func() bool {
		mu.Lock()
		defer mu.Unlock()
		next, err := killNew(db, version, r.Intn(6))
		if isFull(err) {
			return false
		}
		if err != nil {
			die("new", err)
		}
		c = next
		return true
	}
	small := false
	for !open() {
		// No room for an index. The records can go only through a
		// collection; one with the indexes of before needs no room.
		fmt.Println("stuck")
		time.Sleep(time.Millisecond)
	}
	go func() {
		for last := 0; ; {
			mu.RLock()
			err := db.View(func(tx *kv.Tx) error {
				now, err := killCommitted(tx)
				if err == nil && now < last {
					err = fmt.Errorf("transaction %d after %d", now, last)
				}
				last = now
				if err == nil {
					err = c.Check(tx)
				}
				return err
			})
			mu.RUnlock()
			if err != nil {
				die("reader", err)
			}
			time.Sleep(time.Millisecond)
		}
	}()
	fmt.Println("ready")
	for {
		n++
		switch r.Intn(25) {
		case 0:
			fmt.Println("migrate")
			version++
			for !open() {
				fmt.Println("stuck")
				time.Sleep(time.Millisecond)
			}
		case 1, 2:
			open() // with other indexes
		}
		// Rolled back, half of the way.
		if r.Intn(5) == 0 {
			errBack := errors.New("back")
			left := r.Intn(20)
			step := func() error {
				if left--; left < 0 {
					return errBack
				}
				return nil
			}
			err := db.Update(func(tx *kv.Tx) error {
				err := killTx(seed, n+1000, false,
					func(rec killRec) (bool, error) {
						if err := c.Put(tx, rec); err != nil && !errors.Is(err, table.ErrDuplicate) {
							return false, err
						}
						return false, step()
					},
					func(id string) error { return errors.Join(c.Delete(tx, []byte(id)), step()) })
				return errors.Join(err, errBack)
			})
			if !errors.Is(err, errBack) {
				die("rollback", err)
			}
		}
		if small {
			fmt.Println("small", n)
		} else {
			fmt.Println("begin", n)
		}
		err := db.Update(func(tx *kv.Tx) error {
			b, err := tx.CreateBucketIfNotExists("log")
			if err != nil {
				return err
			}
			if err := b.Put([]byte("n"), []byte(strconv.Itoa(n))); err != nil {
				return err
			}
			return killTx(seed, n, small,
				func(rec killRec) (bool, error) {
					err := c.Put(tx, rec)
					if errors.Is(err, table.ErrDuplicate) {
						return true, nil
					}
					return false, err
				},
				func(id string) error { return c.Delete(tx, []byte(id)) })
		})
		switch {
		case err == nil:
			fmt.Println("done", n)
			small = small && r.Intn(20) > 0
		case isFull(err) && !errors.Is(err, kv.ErrNeedsReopen):
			fmt.Println("full", n)
			small = true
		default:
			die("update", err)
		}
	}
}

// TestTableKill kills a process that writes to a collection, at random
// points, also while it builds indexes and migrates records. What it said was
// committed must be there, the transaction it was in as a whole or not at
// all, and the indexes must fit the records.
func TestTableKill(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "ios" {
		t.Skip("no other processes")
	}
	long, err := time.ParseDuration(os.Getenv("RADLIB_TABLE_KILL"))
	if err != nil {
		if long = 3 * time.Second; testing.Short() {
			long = time.Second
		}
	}
	seed, err := strconv.ParseInt(os.Getenv("RADLIB_TABLE_SEED"), 10, 64)
	if err != nil {
		seed = time.Now().UnixNano() % 1e9
	}
	for end := time.Now().Add(long); time.Now().Before(end); seed++ {
		if !t.Run(strconv.FormatInt(seed, 10), func(t *testing.T) { tableKill(t, seed) }) {
			return
		}
	}
}

func tableKill(t *testing.T, seed int64) {
	dir := t.TempDir()
	if d := os.Getenv("RADLIB_TABLE_DIR"); d != "" {
		var err error
		if dir, err = os.MkdirTemp(d, "kill"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
	}
	path := filepath.Join(dir, "t.db")
	r := rand.New(rand.NewSource(seed))
	pageSize := 512 << r.Intn(5)
	model, version, last := killModel{}, 0, 0
	fulls, done := 0, 0
	for round := range 12 {
		lines := killWriter(t, r, path, strconv.FormatInt(seed, 10), strconv.Itoa(version), strconv.Itoa(pageSize), strconv.Itoa(last))
		// The transaction that it was in when it was killed may be there.
		var open func(m killModel)
		openN := 0
		for _, line := range lines {
			what, arg, _ := strings.Cut(line, " ")
			n, _ := strconv.Atoi(arg)
			switch what {
			case "begin", "small":
				openN = n
				open = func(m killModel) { killTx(seed, n, what == "small", m.put, m.del) }
			case "done":
				open(model)
				last, open = n, nil
				done++
			case "full":
				open = nil
				fulls++
			case "migrate":
				version++
				model.migrate()
			case "error":
				t.Fatalf("round %d: the writer said: %s", round, line)
			}
		}
		db, err := killOpen(path, &kv.Options{PageSize: pageSize})
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		// Nothing was lost before New, which repairs nothing, saw it either.
		if err := db.Check(); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		c, err := killNew(db, version, 4)
		for tries := 0; isFull(err) && tries < 6; tries++ {
			c, err = killNew(db, version, tries)
		}
		if isFull(err) {
			db.Close()
			t.Logf("round %d: no room to open it", round)
			return
		}
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		got := killModel{}
		err = db.View(func(tx *kv.Tx) error {
			n, err := killCommitted(tx)
			if err != nil {
				return err
			}
			if open != nil && n == openN {
				open(model)
				last = n
			} else if n != last {
				return fmt.Errorf("transaction %d is the last, want %d (or %d)", n, last, openN)
			}
			for rec, err := range c.Find(tx, table.Query{}) {
				if err != nil {
					return err
				}
				got[rec.ID] = rec
			}
			for rec, err := range c.Find(tx, table.Query{Index: "email"}) {
				if err != nil {
					return err
				}
				if one, ok, err := c.GetBy(tx, "email", []byte(rec.Email)); err != nil || !ok || one.ID != rec.ID {
					return fmt.Errorf("GetBy %s: %v, %v, %v", rec.Email, one, ok, err)
				}
			}
			return c.Check(tx)
		})
		if err == nil {
			err = db.Check()
		}
		db.Close()
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if !maps.EqualFunc(got, model, sameKillRec) {
			for id, rec := range model {
				if !sameKillRec(rec, got[id]) {
					t.Errorf("%s is %+v, want %+v", id, got[id], rec)
				}
			}
			t.Fatalf("round %d: after transaction %d there are %d records, want %d", round, last, len(got), len(model))
		}
	}
	t.Logf("%d transactions, disk full %d times, %d migrations", done, fulls, version)
}

func sameKillRec(a, b killRec) bool {
	return a.ID == b.ID && a.Email == b.Email && a.Rev == b.Rev && slices.Equal(a.Tags, b.Tags) &&
		(len(a.Body) == 0 && len(b.Body) == 0 || reflect.DeepEqual(a.Body, b.Body))
}

// killWriter runs TestTableKillChild for a moment and returns what it said.
func killWriter(t *testing.T, r *rand.Rand, args ...string) (lines []string) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestTableKillChild$", "-test.v")
	cmd.Env = append(os.Environ(), tableChildEnv+"="+strings.Join(args, "\n"))
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cmd.StdinPipe(); err != nil { // closes when this process dies
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	started, ended := make(chan bool), make(chan bool)
	go func() {
		defer close(ended)
		rd := bufio.NewReader(out)
		for first := true; ; {
			line, err := rd.ReadString('\n')
			if err != nil {
				return // a line without its end was cut off
			}
			if strings.HasPrefix(line, "===") {
				if first { // also while it opens the database
					first = false
					close(started)
				}
				continue
			}
			lines = append(lines, strings.TrimSpace(line))
		}
	}()
	select {
	case <-started:
	case <-ended:
	case <-time.After(time.Minute):
	}
	time.Sleep(time.Duration(r.Intn(1+r.Intn(150_000))) * time.Microsecond)
	cmd.Process.Kill()
	<-ended
	cmd.Wait()
	return lines
}
