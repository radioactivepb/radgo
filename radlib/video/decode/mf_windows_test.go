package decode

import (
	"bytes"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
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
		card, err := mfOpenCard()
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

// The reading of pictures through textures, with textures of WARP made here,
// so that it is tested where no decoder gives any.
func TestMFRing(t *testing.T) {
	if err := procCreateDevice.Find(); err != nil {
		t.Skip(err)
	}
	levels := [...]uint32{0xb100, 0xb000}
	var dev, ctx uintptr
	r, _, _ := procCreateDevice.Call(0, 5, 0, createBGRA, uintptr(unsafe.Pointer(&levels)), 2, 7,
		uintptr(unsafe.Pointer(&dev)), 0, uintptr(unsafe.Pointer(&ctx)))
	if err := mfResult("D3D11CreateDevice", r); err != nil {
		t.Skip(err)
	}
	card := &mfCard{dev: dev, ctx: ctx}
	defer card.close()

	const w, h, slices = 64, 48, 5
	for _, format := range []video.Format{video.NV12, video.P010} {
		bps := format.SampleBytes()
		pitch := w * bps
		var data [slices][]byte
		var initial [slices]struct {
			p            uintptr
			pitch, depth uint32
		}
		for i := range data {
			data[i] = make([]byte, pitch*h*3/2)
			for j := range data[i] {
				data[i][j] = byte(j%251 + 7*i)
			}
			initial[i].p, initial[i].pitch = uintptr(unsafe.Pointer(&data[i][0])), uint32(pitch)
		}
		desc := &textureDesc{width: w, height: h, mips: 1, array: slices, format: formatNV12, samples: 1, bind: 0x8}
		if format == video.P010 {
			desc.format = formatP010
		}
		var tex uintptr
		if err := mfCheck("CreateTexture2D", wincom.Call(card.dev, slotDeviceCreateTexture2D, uintptr(unsafe.Pointer(desc)),
			uintptr(unsafe.Pointer(&initial)), uintptr(unsafe.Pointer(&tex)))); err != nil {
			t.Logf("%v: %v", format, err)
			continue
		}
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
			if err := s.ring.copy(card, tex, uint32(i%slices), l, mfPacket{time: 1000}); err != nil {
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
		s.ring.close()
		wincom.Release(tex)
	}
}
