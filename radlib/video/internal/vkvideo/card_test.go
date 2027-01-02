//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// Frames that stay on the card have the same samples once they are loaded.
func TestKeep(t *testing.T) {
	old := plainFrames
	t.Cleanup(func() { plainFrames = old })
	for _, w := range ways {
		t.Run(w.name, func(t *testing.T) {
			f := newFake(t)
			for _, c := range f.clips {
				t.Run(string(c.Track.Codec)+"/"+c.Name, func(t *testing.T) {
					f.use(t, c.Track.Codec == media.CodecH264 || c.Track.Codec == media.CodecH265, w.env...)
					o := w.o
					o.KeepOnCard = true
					plainFrames = 0
					d := openFake(t, c, o)
					hwtest.Play(t, d, c, c.Packets)
					if s := d.s; s == nil || !s.keep {
						t.Error("nothing was kept on the card")
					}
				})
			}
		})
	}
}

func descriptorOpen(fd int) bool {
	_, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	return e == 0
}

// What is on the card can be loaded after the decoder was closed too, its
// memory is used again, and nothing is left at the end.
func TestKeepMemory(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_TRANSFER=1")
	c := f.clip(t, "h264.mp4")
	d := openFake(t, c, Options{KeepOnCard: true})
	ids, fds := map[uint64]bool{}, map[int]bool{}
	var kept []*video.Frame
	seen := 0
	take := func(fs []*video.Frame, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range fs {
			s, ok := SharedOf(f)
			if !ok || f.Planes[0] != nil {
				t.Fatalf("frame %d isn't on the card", seen)
			}
			if s.Sizes[0].X < f.Width || s.Sizes[0].Y < f.Height || s.Card == [32]byte{} {
				t.Errorf("%+v", s)
			}
			ids[s.ID] = true
			for _, m := range s.Memory {
				fds[m.FD] = true
				if !descriptorOpen(m.FD) {
					t.Error("a closed descriptor")
				}
			}
			if seen++; seen%10 == 0 {
				kept = append(kept, f)
			} else {
				f.Release()
			}
		}
	}
	for _, p := range c.Packets {
		take(d.Decode(p))
	}
	take(d.Drain())
	if len(ids) >= seen/2 || seen != len(c.Shown) {
		t.Errorf("%d pieces of memory for %d of %d frames", len(ids), seen, len(c.Shown))
	}
	d.Close()
	for i, f := range kept {
		if s := hwtest.Sum(t, f); s != c.Sums[10*i+9] {
			t.Errorf("frame %d is wrong", 10*i+9)
		}
		f.Release()
		if _, ok := SharedOf(f); ok {
			t.Error("a released frame has memory")
		}
	}
	for fd := range fds {
		if descriptorOpen(fd) {
			t.Error("a descriptor is left open")
		}
	}
	lent.Range(func(k, v any) bool { t.Error("a frame is left"); return false })
}

// A program that asks for the samples gets the next frames in its memory.
func TestKeepPlain(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_TRANSFER=1")
	c := f.clip(t, "h264.mp4")
	d := openFake(t, c, Options{KeepOnCard: true})
	card, n := 0, 0
	take := func(fs []*video.Frame, err error) {
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range fs {
			if _, ok := SharedOf(f); ok {
				card++
			}
			if s := hwtest.Sum(t, f); s != c.Sums[n] {
				t.Errorf("frame %d is wrong", n)
			}
			n++
			f.Release()
		}
	}
	for _, p := range c.Packets {
		take(d.Decode(p))
	}
	take(d.Drain())
	if card == 0 || card > n/3 {
		t.Errorf("%d of %d frames were on the card", card, n)
	}
}

// The renderer draws what this package decoded, over the fake driver: the
// memory goes from one helper process to the other.
func TestKeepDraw(t *testing.T) {
	gotool, err := exec.LookPath("go")
	if err != nil {
		hwtest.Missing(t, "no go command")
	}
	f := newFake(t)
	const dir = "../../../../radui/gfx/gpu/internal/paint"
	exe := filepath.Join(t.TempDir(), "paint.test")
	c := exec.Command(gotool, "test", "-c", "-o", exe, ".")
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, w := range ways[:4] {
		f.use(t, false, w.env...)
		c = exec.Command(exe, "-test.v", "-test.run=ShareSystem")
		c.Dir = dir
		// The renderer needs the plain driver.
		c.Env = append(os.Environ(), "SHARE_TEST_LAYERS="+os.Getenv("VK_INSTANCE_LAYERS"), "VK_INSTANCE_LAYERS=")
		out, err := c.CombinedOutput()
		text := string(out)
		if err != nil || strings.Contains(text, "fake:") {
			t.Errorf("%s: %v\n%s", w.name, err, text)
			continue
		}
		// TestShareSystem exercises all four codecs, including two HEVC clips.
		for _, clip := range []string{"h264.mp4", "h265-10.mp4", "h265-full.mp4", "av1.mp4", "vp9-10.mp4"} {
			if !strings.Contains(text, "shared: "+clip+" with ") {
				t.Errorf("%s: no shared frames for %s\n%s", w.name, clip, text)
			}
		}
	}
}
