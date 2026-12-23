package fswatch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Temporary probe for radgo #188: when do events arrive during a slow
// atomic save? Removed before the branch is done.
func TestProbe188(t *testing.T) {
	for _, sync_ := range []bool{true, false} {
		t.Run(fmt.Sprint("sync=", sync_), func(t *testing.T) {
			dir := t.TempDir()
			target, tmp := filepath.Join(dir, "note.md"), filepath.Join(dir, ".note.md.tmp")
			if err := os.WriteFile(target, []byte("v1"), 0o644); err != nil {
				t.Fatal(err)
			}
			raw := newW(t, nil)
			deb := newW(t, &Options{Debounce: time.Second})
			for _, w := range []*Watcher{raw, deb} {
				if err := w.Add(dir); err != nil {
					t.Fatal(err)
				}
			}
			start := time.Now()
			var mu sync.Mutex
			var lines []string
			log := func(who, what string) {
				mu.Lock()
				defer mu.Unlock()
				lines = append(lines, fmt.Sprintf("%dms %s %s", time.Since(start).Milliseconds(), who, what))
			}
			done, stopped := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(stopped)
				for {
					select {
					case e := <-raw.Events:
						log("raw", e.Op.String()+" "+filepath.Base(e.Name))
					case e := <-deb.Events:
						log("deb", e.Op.String()+" "+filepath.Base(e.Name))
					case <-done:
						return
					}
				}
			}()
			f, err := os.Create(tmp)
			if err != nil {
				t.Fatal(err)
			}
			log("app", "created")
			for i := 0; i < 5; i++ {
				time.Sleep(600 * time.Millisecond)
				f.WriteString("line\n")
				log("app", "wrote")
				if sync_ {
					f.Sync()
					log("app", "synced")
				}
			}
			time.Sleep(600 * time.Millisecond)
			f.Close()
			log("app", "closed")
			if err := os.Rename(tmp, target); err != nil {
				t.Fatal(err)
			}
			log("app", "renamed")
			time.Sleep(3 * time.Second)
			close(done)
			<-stopped
			// Fails so that CI prints it in the job log.
			t.Error("PROBE188 " + strings.Join(lines, " | "))
		})
	}
}
