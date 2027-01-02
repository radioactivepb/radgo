package av1

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// TestRebuildFailsFirst: a frame whose second step fails at once, as when its
// reference frame failed, keeps its state while the first step is still at work.
func TestRebuildFailsFirst(t *testing.T) {
	d := new(Decoder)
	done := make(chan struct{})
	f := &frameState{d: d, seq: new(SequenceHeader), threads: 2, job: codec.NewJob(), queue: make(chan *sbRow, 4)}
	f.fh = &f.hdr
	f.result = &decoded{done: done, users: 1, job: f.job}
	queue := f.queue
	go f.rebuildFrame()
	for range f.threads { // rows that wait for one above
		queue <- &sbRow{sbEnd: make([]int32, 1), above: new(codec.Progress)}
	}
	time.Sleep(20 * time.Millisecond)
	f.job.Stop(codec.ErrStopped)
	select {
	case <-done:
		t.Error("the frame ended before it was read")
	case <-time.After(50 * time.Millisecond):
	}
	close(queue)
	<-done
}
