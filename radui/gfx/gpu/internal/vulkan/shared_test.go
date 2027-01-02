//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"image"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// A picture for the compositor holds what was copied to it, in every
// layout, also after it was the compositor's in between.
func TestShared(t *testing.T) {
	d := open(t)
	mods, err := d.Modifiers(device.BGRA8)
	if errors.Is(err, ErrNoShare) {
		if _, err := d.NewShared(device.BGRA8, 10, 10, []uint64{0}); !errors.Is(err, ErrNoShare) {
			t.Errorf("NewShared = %v", err)
		}
		t.Skip(err)
	}
	if err != nil || len(mods) == 0 {
		t.Fatal(mods, err)
	}
	t.Logf("%d layouts: %#x", len(mods), mods)
	const w, h = 300, 200
	src := texture2(t, d, device.BGRA8, w, h, true)
	want := gfx.NewSurface(w, h)
	f := newFrame(t, d)
	up := f.Upload(src, whole(src), true)
	for i := range up {
		up[i] = uint8(i * 7 / 3)
	}
	copy(want.Pix, up)
	submit(t, d, f)
	for _, m := range mods {
		s, err := d.NewShared(device.BGRA8, w, h, []uint64{m})
		if err != nil {
			t.Errorf("layout %#x: %v", m, err)
			continue
		}
		if s.Modifier != m || len(s.Planes) == 0 || s.FD < 0 || s.Planes[0].Stride == 0 {
			t.Errorf("layout %#x: %+v", m, s)
		}
		var st syscall.Stat_t
		if err := syscall.Fstat(s.FD, &st); err != nil {
			t.Errorf("layout %#x: %v", m, err)
		}
		for _, r := range []image.Rectangle{image.Rect(0, 0, w, 90), image.Rect(0, 90, 100, h), image.Rect(100, 90, w, h)} {
			f := newFrame(t, d)
			f.Copy(s.Texture, r.Min, src, r)
			k := submit(t, d, f)
			file, err := d.SyncFile(k)
			if err != nil {
				t.Fatal(err)
			}
			if file >= 0 {
				if !poll(file, time.Minute) {
					t.Error("the sync_file isn't signalled")
				}
				syscall.Close(file)
			}
			if !k.Wait(time.Minute) {
				t.Error("the frame isn't done")
			}
			if file, err := d.SyncFile(k); file != -1 || err != nil {
				t.Errorf("sync_file of a frame that is done: %d, %v", file, err)
			}
		}
		same(t, read(t, d, s.Texture), want, 0)
		s.Free()
		s.Free()
	}
	all, err := d.NewShared(device.BGRA8, w, h, append(mods, 12345))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("of all layouts the driver takes %#x", all.Modifier)
	f = newFrame(t, d)
	f.Pass(all.Texture, device.Keep, [4]float32{})
	if _, err := d.Submit(f); err == nil {
		t.Error("drew on a shared picture")
	}
	if _, err := d.NewShared(device.BGRA8, w, h, []uint64{12345}); err == nil {
		t.Error("a picture in no known layout")
	}
	if _, err := d.NewShared(device.BGRA8, 1<<20, 1, mods); err == nil {
		t.Error("a picture that is too large")
	}
	if err := d.Err(); err != nil {
		t.Error(err)
	}
}
