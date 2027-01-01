package decode_test

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// The pictures of a decoder that draws with Direct3D 11 are read back through
// textures. Without a video unit some MFTs, AV1 Video Extension among them,
// decode on the processor into the device's textures; the others refuse it.
func TestWindowsTextures(t *testing.T) {
	decode.UseAnyCard(t)
	testTextures(t, nil)
}

// The same with frames that stay on the card until their samples are asked for.
func TestWindowsKeepOnCard(t *testing.T) {
	decode.UseAnyCard(t)
	decode.KeepLoaded(t)
	testTextures(t, &decode.Options{KeepOnCard: true})
	forClips(t, func(t *testing.T, f *file) {
		// Frames that are held, more than the decoder leaves on the card, and
		// loaded only after Close.
		var mu sync.Mutex
		var reasons []string
		note := func(why string) {
			mu.Lock()
			defer mu.Unlock()
			reasons = append(reasons, why)
		}
		defer vidframe.NotKept.Store(vidframe.NotKept.Swap(&note))
		d := open(t, f, &decode.Options{KeepOnCard: true})
		if !d.Info().Hardware {
			t.Skipf("the decoder takes no device: %+v", d.Info())
		}
		alive, loans, _ := decode.Session(d)
		c := &checker{t: t, f: f, want: f.wants(f.packets)}
		var held []*video.Frame
		hold := func(v *video.Frame) { held = append(held, v) }
		feed(t, d, f.packets, hold)
		drain(t, d, hold)
		kept := 0
		for _, v := range held {
			if s, ok := vidframe.SharedOf(v); ok {
				if kept++; s.Handle == 0 || s.Card == [32]byte{} || v.Planes[0] != nil {
					t.Errorf("a frame with %+v", s)
				}
			}
		}
		t.Logf("%d of %d frames on the card", kept, len(held))
		if kept == 0 || kept != loans() {
			t.Errorf("%d frames on the card, %d loans", kept, loans())
		}
		mu.Lock()
		if kept < min(len(held), 32) || kept+len(reasons) != len(held) {
			t.Errorf("%d of %d frames on the card, the others: %q", kept, len(held), reasons)
		}
		mu.Unlock()
		d.Close()
		if !alive() {
			t.Fatal("the decoder's thread has ended before its frames")
		}
		for _, v := range held {
			c.got(v)
		}
		c.end()
		ends(t, alive)
	})
}

func testTextures(t *testing.T, o *decode.Options) {
	forClips(t, func(t *testing.T, f *file) {
		d := open(t, f, o)
		if !d.Info().Hardware {
			t.Skipf("the decoder takes no device: %+v", d.Info())
		}
		t.Logf("%+v", d.Info())
		check(t, d, f, f.packets)
		check(t, d, f, f.packets)
		for range 2 {
			feed(t, d, f.packets[:len(f.packets)/2], func(v *video.Frame) { v.Release() })
			if err := d.Reset(); err != nil {
				t.Fatal(err)
			}
			check(t, d, f, f.packets)
		}
	})
}

// ends waits for the decoder's thread to end, while the garbage collector
// finds what nobody holds.
func ends(t *testing.T, alive func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); alive(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the decoder's thread does not end")
		}
		runtime.GC()
	}
}

// The thread stays after Close as long as frames hold memory of the decoder,
// and ends when they are released or found by the garbage collector.
func TestWindowsGiveBack(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		open(t, f, nil).Close()
		for _, o := range []decode.Options{{}, {OnlySoftware: true}} {
			d, err := decode.Open(f.track, &o)
			if err != nil {
				t.Fatal(err)
			}
			alive, loans, ok := decode.Session(d)
			if !ok {
				d.Close()
				t.Skipf("not the system's decoder: %+v", d.Info())
			}
			var frames []*video.Frame
			keep := func(v *video.Frame) { frames = append(frames, v) }
			feed(t, d, f.packets, keep)
			drain(t, d, keep)
			held := loans()
			t.Logf("%+v: %d of %d frames hold memory of the decoder", d.Info(), held, len(frames))
			d.Close()
			if held > 0 && !alive() {
				t.Fatal("the thread ended while frames hold its memory")
			}
			// Half are released, the others dropped.
			for i := 0; i < len(frames); i += 2 {
				frames[i].Release()
				frames[i].Release() // once too often does no harm
			}
			frames = nil
			ends(t, alive)
			if n := loans(); n != 0 {
				t.Errorf("%d loans left", n)
			}
		}
	})
}

// A Decoder that is dropped without Close is closed by the garbage collector.
func TestWindowsDropped(t *testing.T) {
	forClips(t, func(t *testing.T, f *file) {
		if d := open(t, f, nil); true {
			_, _, ok := decode.Session(d)
			d.Close()
			if !ok {
				t.Skipf("not the system's decoder: %+v", d.Info())
			}
		}
		alive := func() func() bool {
			d, err := decode.Open(f.track, nil)
			if err != nil {
				t.Fatal(err)
			}
			alive, _, _ := decode.Session(d)
			feed(t, d, f.packets[:8], func(*video.Frame) {})
			return alive
		}()
		ends(t, alive)
	})
}
