package table_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/storage/kv"
	"git.radon.win/radon/radgo/radlib/storage/kv/table"
)

const tableCrashEnv = "RADLIB_TABLE_CRASH_DB"

// tableCrashLife is how long a crash child runs at most if nobody kills it.
const tableCrashLife = 30 * time.Second

// TestTableCrashChild is the writer TestTableCrash kills: it changes
// records and their indexes in random transactions until it is killed.
func TestTableCrashChild(t *testing.T) {
	path := os.Getenv(tableCrashEnv)
	if path == "" {
		t.Skip("run by TestTableCrash")
	}
	seed, _ := strconv.ParseInt(os.Getenv(tableCrashEnv+"_SEED"), 10, 64)
	db, err := kv.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := table.New(db, tableUserSchema())
	if err != nil {
		t.Fatal(err)
	}
	// The child must not outlive its parent: it stops when its stdin (a
	// pipe from the parent) closes, and after tableCrashLife at the latest.
	go func() {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	deadline := time.Now().Add(tableCrashLife)
	rng := rand.New(rand.NewSource(seed))
	fmt.Println("ready")
	for time.Now().Before(deadline) {
		err := db.Update(func(tx *kv.Tx) error {
			for range 1 + rng.Intn(30) {
				id := fmt.Sprintf("k%03d", rng.Intn(300))
				if rng.Intn(4) == 0 {
					if err := c.Delete(tx, []byte(id)); err != nil {
						return err
					}
					continue
				}
				u := tableUser{ID: id, Group: fmt.Sprint(rng.Intn(5)), At: time.Unix(rng.Int63n(1e9), rng.Int63n(1e9))}
				if rng.Intn(2) == 0 {
					u.Email = fmt.Sprintf("e%d", rng.Intn(400))
				}
				for range rng.Intn(5) {
					u.Tags = append(u.Tags, fmt.Sprint(rng.Intn(10)))
				}
				if err := c.Put(tx, u); err != nil && !errorsIsDuplicate(err) {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestTableCrash kills a writer process at random points and checks that
// every index still matches the records after each restart.
func TestTableCrash(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("no subprocesses")
	}
	rounds := 12
	if testing.Short() {
		rounds = 4
	}
	path := filepath.Join(t.TempDir(), "crash.db")
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	for round := range rounds {
		cmd := exec.Command(os.Args[0], "-test.run=^TestTableCrashChild$", "-test.v")
		cmd.Env = append(os.Environ(), tableCrashEnv+"="+path, fmt.Sprintf("%s_SEED=%d", tableCrashEnv, rng.Int63()))
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cmd.StdinPipe(); err != nil { // closes when this process dies
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := false
		stop := func() {
			if !done {
				done = true
				cmd.Process.Kill()
				cmd.Wait()
			}
		}
		t.Cleanup(stop)
		// With -test.v the child prints "=== RUN" lines first.
		sc := bufio.NewScanner(out)
		var lines []string
		for sc.Scan() && sc.Text() != "ready" {
			lines = append(lines, sc.Text())
		}
		if sc.Text() != "ready" {
			stop()
			t.Fatalf("child did not start: %q", lines)
		}
		time.Sleep(time.Duration(20+rng.Intn(200)) * time.Millisecond)
		stop()

		db, err := kv.Open(path, nil)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		c, err := table.New(db, tableUserSchema())
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		var n int
		err = db.View(func(tx *kv.Tx) error {
			for _, err := range c.Find(tx, table.Query{}) {
				if err != nil {
					return err
				}
				n++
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
		t.Logf("round %d: %d records consistent", round, n)
	}
}

func errorsIsDuplicate(err error) bool { return errors.Is(err, table.ErrDuplicate) }
