//go:build linux && (amd64 || arm64)

package vaapi

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// draws makes the card with a node the one that draws.
func draws(t *testing.T, number uint64) {
	old := vidframe.DrawsOn.Load()
	t.Cleanup(func() { vidframe.DrawsOn.Store(old) })
	vidframe.DrawsOn.Store(&vidframe.DrawingCard{Card: [32]byte{1}, Node: number})
}

// Frames that stay on the card have the same samples once they are loaded.
func TestKeep(t *testing.T) {
	old := plainFrames
	t.Cleanup(func() { plainFrames = old })
	plainFrames = 0
	f := newFake(t)
	draws(t, nodeNumber(node))
	for _, c := range f.clips {
		t.Run(string(c.Track.Codec)+"/"+c.Name, func(t *testing.T) {
			f.use(t)
			d := openFake(t, c, Options{KeepOnCard: true})
			hwtest.Play(t, d, c, c.Packets)
			if !d.s.keep {
				t.Error("nothing was kept on the card")
			}
		})
	}
}

func descriptorOpen(fd int) bool {
	_, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	return e == 0
}

// The descriptors of a frame have its samples. It can be loaded after the decoder
// was closed too, its memory is used again, and nothing is left at the end.
func TestKeepMemory(t *testing.T) {
	f := newFake(t)
	f.use(t)
	draws(t, nodeNumber(node))
	c := f.clip(t, "h264.mp4")
	d := openFake(t, c, Options{KeepOnCard: true})
	ids, fds := map[uint64]bool{}, map[int]bool{}
	var kept []*video.Frame
	var luma [][]byte
	seen := 0
	take := func(fs []*video.Frame, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range fs {
			s, ok := SharedOf(f)
			if !ok || f.Planes[0] != nil || s.Buffers == nil {
				t.Fatalf("frame %d isn't on the card", seen)
			}
			if s.Sizes[0].X < f.Width || s.Sizes[0].Y < f.Height || s.Card != [32]byte{1} {
				t.Errorf("%+v", s)
			}
			ids[s.ID] = true
			for _, m := range s.Buffers {
				fds[m.FD] = true
			}
			if seen++; seen%10 != 0 {
				f.Release()
				continue
			}
			kept = append(kept, f)
			// The fake's memory can be read as a file.
			b, err := os.ReadFile("/proc/self/fd/" + strconv.Itoa(s.Buffers[0].FD))
			if err != nil {
				t.Fatal(err)
			}
			if uint64(len(b)) < s.Buffers[0].Size {
				t.Errorf("%d bytes of %d", len(b), s.Buffers[0].Size)
			}
			at := int(s.Buffers[0].Offset) + s.At.Y*int(s.Buffers[0].Pitch) + s.At.X
			luma = append(luma, b[at:][:f.Width])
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
		if !bytes.Equal(f.Planes[0][:f.Width], luma[i]) {
			t.Errorf("the memory of frame %d has other samples", 10*i+9)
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

// Frames may be released while the decoder is closed, and nothing is left then.
func TestKeepCloseRelease(t *testing.T) {
	f := newFake(t)
	f.use(t)
	draws(t, nodeNumber(node))
	c := f.clip(t, "h264.mp4")
	for range 10 {
		d := openFake(t, c, Options{KeepOnCard: true})
		var kept []*video.Frame
		for _, p := range c.Packets {
			fs, err := d.Decode(p)
			if err != nil {
				t.Fatal(err)
			}
			if kept = append(kept, fs...); len(kept) >= 20 {
				break
			}
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for _, f := range kept {
				f.Release()
				time.Sleep(50 * time.Microsecond)
			}
		}()
		d.Close()
		<-done
		if n := d.pool.out; n != 0 {
			t.Fatalf("%d pieces of memory are never given back", n)
		}
	}
}

// Frames are copied if the samples are asked for, if too many are kept, if
// another card draws and if the driver can't share them.
func TestKeepPlain(t *testing.T) {
	f := newFake(t)
	c := f.clip(t, "h264.mp4")
	count := func(t *testing.T, number uint64, load bool, hold bool, env ...string) (card, n int) {
		f.use(t, env...)
		draws(t, number)
		d := openFake(t, c, Options{KeepOnCard: true})
		var held []*video.Frame
		take := func(fs []*video.Frame, err error) {
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range fs {
				if _, ok := SharedOf(f); ok {
					card++
				}
				if load {
					if s := hwtest.Sum(t, f); s != c.Sums[n] {
						t.Errorf("frame %d is wrong", n)
					}
				}
				if n++; hold {
					held = append(held, f)
				} else {
					f.Release()
				}
			}
		}
		for _, p := range c.Packets {
			take(d.Decode(p))
		}
		take(d.Drain())
		for i, f := range held {
			if s := hwtest.Sum(t, f); s != c.Sums[i] {
				t.Errorf("held frame %d is wrong", i)
			}
			f.Release()
		}
		return card, n
	}
	own := nodeNumber(node)
	if card, n := count(t, own, true, false); card == 0 || card > n/3 {
		t.Errorf("%d of %d frames were on the card", card, n)
	}
	if card, n := count(t, own, false, true); card != min(n, maxLent) {
		t.Errorf("%d of %d frames were on the card at once", card, n)
	}
	if card, _ := count(t, own+1, true, false); card != 0 {
		t.Errorf("%d frames are on a card that doesn't draw", card)
	}
	if card, _ := count(t, own, true, false, "LIBVA_FAKE_NOEXPORT=1"); card != 0 {
		t.Errorf("%d frames are shared by a driver that can't", card)
	}
}

// testBinary builds the tests of a package.
func testBinary(t *testing.T, dir string) string {
	t.Helper()
	gotool, err := exec.LookPath("go")
	if err != nil {
		hwtest.Missing(t, "no go command")
	}
	exe := filepath.Join(t.TempDir(), "package.test")
	c := exec.Command(gotool, "test", "-c", "-o", exe, ".")
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return exe
}

// The tests that package decode has for every system, over the fake driver.
func TestShared(t *testing.T) {
	f := newFake(t)
	const dir = "../../decode"
	exe := testBinary(t, dir)
	f.use(t, "VAAPI_TEST_NODE="+node, "VK_DRIVER_FILES=/dev/null")
	c := exec.Command(exe, "-test.v", "-test.timeout=5m")
	c.Dir = dir
	out, err := c.CombinedOutput()
	text := string(out)
	if err != nil {
		t.Errorf("%v\n%s", err, text)
	}
	for l := range strings.Lines(text) {
		if strings.Contains(l, "no decoder for h") || strings.Contains(l, "no decoder for v") || strings.Contains(l, "fake:") {
			t.Error(l)
		}
	}
	if n := strings.Count(text, "VA-API (Fake Card"); n < 9 {
		t.Errorf("only %d clips were decoded with VA-API\n%s", n, text)
	}
}

// The renderer draws what this package decoded, over the fake driver: the memory
// goes from one helper process to the other.
func TestKeepDraw(t *testing.T) {
	f := newFake(t)
	const dir = "../../../../radui/gfx/gpu/internal/paint"
	exe := testBinary(t, dir)
	f.use(t, "VAAPI_TEST_NODE="+node)
	c := exec.Command(exe, "-test.v", "-test.run=ShareSystem")
	c.Dir = dir
	// The renderer needs the real libdrm.
	c.Env = append(os.Environ(), "SHARE_TEST_LIBRARIES="+f.dir, "LD_LIBRARY_PATH=")
	out, err := c.CombinedOutput()
	text := string(out)
	if strings.Contains(text, "doesn't take dma-bufs") {
		hwtest.Missing(t, "the software renderer takes no dma-bufs: there is no file /dev/udmabuf")
	}
	if err == nil && strings.Contains(text, "--- SKIP: TestShareSystem (") {
		hwtest.Missing(t, "the renderer has no card and no software driver:\n"+text)
	}
	if err != nil || strings.Contains(text, "fake:") {
		t.Fatalf("%v\n%s", err, text)
	}
	for _, clip := range []string{"h264.mp4", "h265-10.mp4", "h265-full.mp4", "av1.mp4", "vp9-10.mp4"} {
		if !strings.Contains(text, "shared: "+clip+" with ") {
			t.Errorf("no shared frames for %s\n%s", clip, text)
		}
	}
}
