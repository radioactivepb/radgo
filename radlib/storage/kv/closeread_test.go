package kv

import (
	"bytes"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// inflightFile counts reads in progress and records a Close that came
// while one was: on Windows, os.File.Close can then wait forever (Go
// 1.26), which hung TestCloseDuringReads on the windows-arm64 and
// windows-amd64 runners.
type inflightFile struct {
	*memFile
	reads   atomic.Int32
	overlap atomic.Bool
}

func (f *inflightFile) ReadAt(p []byte, off int64) (int, error) {
	f.reads.Add(1)
	defer f.reads.Add(-1)
	time.Sleep(50 * time.Microsecond) // widen the window
	return f.memFile.ReadAt(p, off)
}

func (f *inflightFile) Close() error {
	if f.reads.Load() != 0 {
		f.overlap.Store(true)
	}
	return f.memFile.Close()
}

// TestCloseWaitsForFileReads: Close never closes the file while a read
// transaction is reading it, and reads that start after Close return
// ErrClosed without touching the file.
func TestCloseWaitsForFileReads(t *testing.T) {
	f := &inflightFile{memFile: newMemFile(nil)}
	db, err := open(f, true, &Options{PageSize: 512, CachePages: 1})
	if err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte("v"), 1500)
	must(t, db.Update(func(tx *Tx) error {
		b, err := tx.CreateBucket("b")
		if err != nil {
			return err
		}
		for i := range 100 {
			if err := b.Put([]byte{byte(i)}, big[:i*10]); err != nil {
				return err
			}
		}
		return nil
	}))
	var wg sync.WaitGroup
	started := make(chan struct{}, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tx, err := db.Begin(false)
			if err != nil {
				t.Error(err)
				return
			}
			defer tx.Rollback()
			started <- struct{}{}
			for {
				b, err := tx.Bucket("b")
				if err != nil {
					return
				}
				for _, err := range b.Scan(nil, nil) {
					if err != nil {
						if !errors.Is(err, ErrClosed) {
							t.Errorf("read during Close: %v", err)
						}
						return
					}
				}
			}
		}()
	}
	for range 4 {
		<-started
	}
	time.Sleep(5 * time.Millisecond)
	must(t, db.Close())
	wg.Wait()
	if f.overlap.Load() {
		t.Error("the file was closed while a read was in progress")
	}
}
