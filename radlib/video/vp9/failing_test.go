package vp9

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// TestRebuildFailsFirst: a frame whose second step fails at once, as when its
// reference frame failed, keeps its state while the first step is still at work.
func TestRebuildFailsFirst(t *testing.T) {
	d := new(Decoder)
	done := make(chan struct{})
	f := &frame{d: d, threads: 2, job: codec.NewJob(), queue: make(chan *sbRow, 4)}
	f.modes = d.newModes(1)
	f.result = &decoded{done: done, users: 2, job: f.job}
	queue := f.queue
	go f.rebuild()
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

// TestPushFailing: the frames that damaged packets show don't stay in memory
// when every call fails.
func TestPushFailing(t *testing.T) {
	key := streamtest.ReadIVF(t, "testdata/tiles.ivf")[0]
	const more = 1 // the byte 0x80, the begin of a frame
	index := byte(0xc0 | 2<<3 | 1)
	packet := append(append([]byte(nil), key...), 0x80, index, byte(len(key)), byte(len(key)>>8), byte(len(key)>>16), more, 0, 0, index)
	var d Decoder
	shown := 0
	for range 50 {
		frames, err := d.Push(packet, 0)
		if err == nil {
			t.Fatal("no error")
		}
		shown += len(frames)
		if len(d.outputs) > maxWork {
			t.Fatalf("%d frames are kept", len(d.outputs))
		}
	}
	frames, err := d.Drain()
	if shown += len(frames); err != nil || shown != 50 {
		t.Fatalf("%d frames, want 50: %v", shown, err)
	}
}
