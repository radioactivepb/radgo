package decode

import (
	"bytes"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radlib/video"
)

// TestMFTs says which decoders this Windows has.
func TestMFTs(t *testing.T) {
	thread, err := wincom.StartThread(false)
	if err != nil {
		t.Fatal(err)
	}
	defer thread.Close()
	s := &mfSession{thread: thread}
	if err := s.run(func() error {
		r, _, _ := procMFStartup.Call(mfVersion, mfStartupNoSocket)
		if err := mfResult("MFStartup", r); err != nil {
			return err
		}
		defer procMFShutdown.Call()
		for _, c := range []struct {
			name    string
			subtype *wincom.GUID
		}{{"H264", &subH264}, {"HEVC", &subHEVC}, {"HEVS", &subHEVCES}, {"VP90", &subVP9}, {"AV01", &subAV1}} {
			for _, k := range []struct {
				name  string
				flags uint32
			}{{"sync", mftEnumSync}, {"async", mftEnumAsync}, {"hardware", mftEnumHardware}} {
				list, err := mfEnum(k.flags|mftEnumSort, c.subtype)
				if err != nil {
					t.Errorf("%s %s: %v", c.name, k.name, err)
				}
				for _, a := range list {
					t.Logf("%s %s: %s", c.name, k.name, getString(a, &mftFriendlyName))
					wincom.Release(a)
				}
				if len(list) == 0 {
					t.Logf("%s %s: none", c.name, k.name)
				}
			}
		}
		card, err := mfOpenCard(nil)
		if err != nil {
			t.Logf("card: %v", err)
			return nil
		}
		defer card.close()
		for _, codec := range []string{"h264", "h265", "vp9", "av1"} {
			t.Logf("the card decodes %s: %v (10 bits: %v)", codec, card.decodes(codec, 8, 1920, 1080), card.decodes(codec, 10, 1920, 1080))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// The reading of pictures through textures, with textures made here,
// so that it is tested where no decoder gives any.
func TestMFRing(t *testing.T) {
	if err := procCreateDevice.Find(); err != nil {
		t.Skip(err)
	}
	levels := [...]uint32{0xb100, 0xb000}
	var dev, ctx uintptr
	// With video support where there is, which arrays of decoder textures need.
	r, _, _ := procCreateDevice.Call(0, driverHardware, 0, createBGRA|createVideoSupport, uintptr(unsafe.Pointer(&levels)), 2, 7,
		uintptr(unsafe.Pointer(&dev)), 0, uintptr(unsafe.Pointer(&ctx)))
	if err := mfResult("D3D11CreateDevice", r); err != nil {
		t.Skip(err)
	}
	card := &mfCard{dev: dev, ctx: ctx}
	card.identify()
	defer card.close()

	const w, h = 64, 48
	read := 0
	defer func() {
		if read == 0 {
			t.Skip("the device makes no textures of these formats")
		}
	}()
	for _, format := range []video.Format{video.NV12, video.P010} {
		bps := format.SampleBytes()
		pitch := w * bps
		// An array, as decoders use, if the device makes one.
		desc := textureDesc{width: w, height: h, mips: 1, array: 5, format: formatNV12, samples: 1, bind: 0x200} // D3D11_BIND_DECODER
		if format == video.P010 {
			desc.format = formatP010
		}
		// The pictures are written into a texture that the processor can
		// write and copied from it into the slices.
		upload := desc
		upload.array, upload.bind, upload.usage, upload.cpu = 1, 0, usageStaging, 0x10000 // D3D11_CPU_ACCESS_WRITE
		create := func(d *textureDesc) uintptr {
			out := new(uintptr)
			if err := mfCheck("CreateTexture2D", wincom.Call(card.dev, slotDeviceCreateTexture2D,
				uintptr(unsafe.Pointer(d)), 0, uintptr(unsafe.Pointer(out)))); err != nil {
				t.Logf("%v: %v", format, err)
				return 0
			}
			return *out
		}
		tex, from := create(&desc), create(&upload)
		if tex == 0 {
			desc.array, desc.bind = 1, 0x8
			tex = create(&desc)
		}
		if tex == 0 || from == 0 {
			continue
		}
		slices := int(desc.array)
		t.Logf("%v: a texture of %d slices", format, slices)
		data := make([][]byte, slices)
		for i := range data {
			data[i] = make([]byte, pitch*h*3/2)
			for j := range data[i] {
				data[i][j] = byte(j%251 + 7*i)
			}
			m := new(mappedResource)
			if err := mfCheck("Map", wincom.Call(card.ctx, slotContextMap, from, 0, 2, 0, uintptr(unsafe.Pointer(m)))); err != nil {
				t.Fatal(err)
			}
			mem := unsafe.Slice(win32.FromLParam[byte](m.data), int(m.rowPitch)*h*3/2)
			for y := range h * 3 / 2 {
				copy(mem[y*int(m.rowPitch):], data[i][y*pitch:][:pitch])
			}
			wincom.Call(card.ctx, slotContextUnmap, from, 0)
			wincom.Call(card.ctx, slotContextCopySubresource, tex, uintptr(i), 0, 0, 0, from, 0, 0)
		}
		defer wincom.Release(from)
		s := &mfSession{card: card, pool: &mfPool{}}
		l := mfLayout{format: format, codedW: w, codedH: h}
		l.crop(2, 4, w-6, h-8)
		s.layout = l
		var frames []*video.Frame
		const n = 23
		for i := range n {
			if s.ring.full() {
				if err := s.read(&frames, true); err != nil {
					t.Fatal(err)
				}
			}
			desc, err := mfTexture(tex, &l)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ring.copy(card, tex, uint32(i%slices), desc, nil, l, mfPacket{time: 1000}); err != nil {
				t.Fatal(err)
			}
			if err := s.collect(&frames, false); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.collect(&frames, true); err != nil {
			t.Fatal(err)
		}
		if len(frames) != n {
			t.Fatalf("%v: %d frames", format, len(frames))
		}
		for i, f := range frames {
			if err := f.Check(); err != nil {
				t.Fatal(err)
			}
			d := data[i%slices]
			for y := range f.Height {
				if !bytes.Equal(f.Planes[0][y*f.Stride[0]:][:f.Width*bps], d[(y+4)*pitch+2*bps:][:f.Width*bps]) {
					t.Fatalf("%v: frame %d, luma row %d", format, i, y)
				}
			}
			for y := range f.Height / 2 {
				if !bytes.Equal(f.Planes[1][y*f.Stride[1]:][:f.Width*bps], d[pitch*h+(y+2)*pitch+2*bps:][:f.Width*bps]) {
					t.Fatalf("%v: frame %d, chroma row %d", format, i, y)
				}
			}
			f.Release()
		}
		read++
		s.ring.close()
		wincom.Release(tex)
	}
}
