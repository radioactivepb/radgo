//go:build linux && (amd64 || arm64)

package vulkan

import (
	"image"
	"os"
	"testing"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/memfd"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// memory returns a file in memory, which Mesa's software driver takes for a
// dma-buf.
func memory(t *testing.T, b []byte) int {
	t.Helper()
	fd, err := memfd.Open("plane", memfd.Cloexec)
	if err != nil {
		t.Skip("no memfd: ", err)
	}
	f := os.NewFile(uintptr(fd), "plane")
	t.Cleanup(func() { f.Close() })
	if _, err := f.Write(b); err != nil {
		t.Fatal(err)
	}
	return int(fd)
}

// Planes in dma-bufs of another driver are drawn from where they are, and what
// the driver can't draw from is an error that the device survives. The software
// driver has dma-bufs only if there is a file /dev/udmabuf, which may be empty.
func TestBorrowBuffer(t *testing.T) {
	d := open(t)
	if !d.borrowBufs {
		t.Skip("the driver has no dma-bufs")
	}
	if !d.info.Software {
		t.Skip("only the software driver takes ordinary memory")
	}
	const w, h, pitch, offset = 64, 48, 128, 4096
	const chroma = offset + pitch*h
	mem := make([]byte, chroma+pitch*h/2+4096)
	want := gfx.NewSurface(w, h)
	for y := range h {
		for x := range w {
			v := byte(x*3 + y*5)
			mem[offset+y*pitch+x] = v
			copy(want.Pix[y*want.Stride+4*x:], []byte{v, v, v, 255})
		}
	}
	fd := memory(t, mem)
	good := vidframe.Shared{
		Card: d.info.Card, Sizes: [2]image.Point{{X: w, Y: h}, {X: w / 2, Y: h / 2}},
		Buffers: &[2]vidframe.DMABuf{{FD: fd, Size: uint64(len(mem)), Offset: offset, Pitch: pitch}, {FD: fd, Size: uint64(len(mem)), Offset: chroma, Pitch: pitch}},
	}
	formats := [2]device.Format{device.R8, device.RG8}
	ts, err := d.Planes(good, formats)
	if err != nil {
		t.Fatal(err)
	}
	target := texture2(t, d, device.BGRA8, w, h, true)
	for range 2 {
		f := newFrame(t, d)
		p := f.Pass(target, device.Clear, [4]float32{0, 0, 0, 1})
		first := device.Add(&f.Instances, device.Instance{X1: w, Y1: h, Paint: color(gfx.RGB(255, 255, 255)), Flags: device.AtlasCoverage})
		p.Draws = append(p.Draws, device.Draw{
			Shader: device.Paint, Blend: device.Over, Textures: [device.Slots]device.Texture{ts[0]}, Clip: whole(target), First: first, Count: 1,
		})
		submit(t, d, f)
		same(t, read(t, d, target), want, 1)
		d.Refilled(ts)
	}
	for _, x := range ts {
		x.Free()
	}

	for name, change := range map[string]func(*vidframe.DMABuf){
		"layout": func(b *vidframe.DMABuf) { b.Modifier = 12345 }, "size": func(b *vidframe.DMABuf) { b.Size = offset + 100 },
		"offset": func(b *vidframe.DMABuf) { b.Offset = b.Size },
	} {
		for i := range 2 {
			bad := good
			bufs := *good.Buffers
			change(&bufs[i])
			bad.Buffers = &bufs
			if _, err := d.Planes(bad, formats); err == nil {
				t.Errorf("plane %d with a wrong %s is taken", i, name)
			}
		}
	}
	if err := d.Err(); err != nil {
		t.Error(err)
	}
}
