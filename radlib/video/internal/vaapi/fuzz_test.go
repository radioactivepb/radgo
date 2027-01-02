//go:build linux && (amd64 || arm64)

package vaapi

import (
	"image"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// FuzzCodec writes what the driver would get for any stream, and checks what the
// Decoder and drivers rely on.
func FuzzCodec(f *testing.F) {
	p, err := chelper.Start(chelper.Options{Memory: 1 << 30})
	if err != nil {
		f.Skip(err)
	}
	f.Cleanup(p.Stop)
	b := p.NewBatch()
	codecs := []string{media.CodecH264, media.CodecH265, media.CodecVP9, media.CodecAV1}
	for _, path := range []string{
		"../h264/testdata/tff.mp4", "../h264/testdata/fields-0.mp4", "../h264/testdata/pyramid.mp4", "../h264/testdata/slices.mp4",
		"../h265/testdata/lists.mp4", "../h265/testdata/weighted.mp4", "../h265/testdata/scaling.mp4",
		"../vp9/testdata/svc.ivf", "../vp9/testdata/roi.ivf", "../vp9/testdata/resize.ivf",
		"../av1hdr/testdata/grain.ivf", "../av1hdr/testdata/tiles.ivf", "../av1hdr/testdata/svc.ivf", "../av1hdr/testdata/superres.ivf",
	} {
		k, packets := hwtest.ReadFile(f, path)
		for i := range codecs {
			if codecs[i] == k.Codec {
				f.Add(byte(i), k.CodecPrivate, packets[0].Data, packets[1].Data, packets[2].Data)
			}
		}
	}
	const spare = 1000
	f.Fuzz(func(t *testing.T, kind byte, private, a, c, e []byte) {
		codec, err := newCodec(media.Track{Kind: media.KindVideo, Codec: codecs[kind%4], CodecPrivate: private, Timescale: 30})
		if err != nil {
			return
		}
		codec.stream()
		shown := map[uint64]int{}
		do := func(steps []step) {
			for _, s := range steps {
				if v := s.Pic; v != nil {
					size := v.stream.size
					if v.slot < 0 || v.slot > hwpic.MaxSlots || size.X <= 0 || size.Y <= 0 || v.stream.slots <= 0 || v.stream.slots > hwpic.MaxSlots+1 {
						t.Fatalf("slot %d, %+v", v.slot, v.stream)
					}
					if c := v.look.Crop; c.Empty() || !c.In(image.Rectangle{Max: size}) {
						t.Fatalf("crop %v of %v", c, size)
					}
					for _, r := range v.refs {
						if r.slot < 0 || r.slot > hwpic.MaxSlots {
							t.Fatalf("reference slot %d", r.slot)
						}
					}
					if v.stream.profiles[0] == 0 || max(size.X, size.Y) > limit(0) {
						continue // no session is made for it
					}
					// Every other slot is empty, so all kinds of missing
					// pictures come up.
					b.Reset()
					w := &writer{b: b, current: 500, shown: 501, spare: func() uint32 { return spare }, surface: func(slot int) uint32 {
						if slot%2 == 1 {
							return invalidID
						}
						return uint32(slot)
					}}
					v.write(w)
					if w.err == nil {
						look(t, w, size)
					}
				}
				for _, e := range s.Events {
					if e.Show {
						if shown[e.Frame]++; shown[e.Frame] > 64 {
							t.Fatal("a frame is shown again and again")
						}
					}
				}
			}
		}
		for _, d := range [][]byte{a, c, e} {
			steps, _ := codec.next(media.Packet{Data: d})
			do(steps)
		}
		do(codec.drain())
	})
}

// look checks the buffers of a picture for what drivers take as true without
// looking.
func look(t *testing.T, w *writer, size image.Point) {
	if len(w.params) == 0 || w.params[0].kind != bufferPictureParameter || len(w.slices) == 0 || len(w.slices)%2 != 0 {
		t.Fatalf("%d parameters, %d buffers of slices", len(w.params), len(w.slices))
	}
	for i := 0; i < len(w.slices); i += 2 {
		p, data := w.slices[i], w.slices[i+1]
		if s := memory[slicePart](p.data); p.kind != bufferSliceParameter || data.kind != bufferSliceData || int(s.SliceDataOffset)+int(s.SliceDataSize) > data.size {
			t.Fatalf("slice %d of %+v in %+v", i/2, s, data)
		}
		switch p.size {
		case sizes.h264:
			h264 := memory[pictureParameterBufferH264](w.params[0].data)
			s := memory[sliceParameterBufferH264](p.data)
			if s.SliceType > 4 || s.NumRefIdxL0ActiveMinus1 > 31 || s.NumRefIdxL1ActiveMinus1 > 31 {
				t.Fatalf("%+v", s)
			}
			if 8*data.size <= int(s.SliceDataBitOffset) || int(s.FirstMbInSlice) >= (int(h264.PictureWidthInMbsMinus1)+1)*(int(h264.PictureHeightInMbsMinus1)+1) ||
				16*(int(h264.PictureWidthInMbsMinus1)+1) > size.X || 16*(int(h264.PictureHeightInMbsMinus1)+1) > size.Y || s.DisableDeblockingFilterIdc > 2 || s.CabacInitIdc > 2 {
				t.Fatalf("%+v of %+v, %d bytes, %v", s, h264, data.size, size)
			}
			for l, list := range [][32]pictureH264{s.RefPicList0, s.RefPicList1} {
				n := 0
				if s.SliceType%5 == 1 || l == 0 && s.SliceType%5 != 2 && s.SliceType != 4 {
					n = int([2]uint8{s.NumRefIdxL0ActiveMinus1, s.NumRefIdxL1ActiveMinus1}[l]) + 1
				}
				for k := range list[:n] {
					if list[k].PictureId == invalidID || list[k].Flags&pictureInvalid != 0 {
						t.Fatalf("entry %d of list %d is empty; references %+v", k, l, h264.ReferenceFrames)
					}
				}
			}
		case sizes.h265:
			h265 := memory[pictureParameterBufferHEVC](w.params[0].data)
			s := memory[sliceParameterBufferHEVC](p.data)
			kind := s.LongSliceFlags >> 2 & 3
			ctb := 8 << h265.Log2MinLumaCodingBlockSizeMinus3 << h265.Log2DiffMaxMinLumaCodingBlockSize
			if int(s.SliceDataByteOffset) >= data.size || int(s.SliceSegmentAddress) >= (size.X+ctb-1)/ctb*((size.Y+ctb-1)/ctb) || ctb > 64 ||
				kind != 2 && s.CollocatedRefIdx != 255 && s.CollocatedRefIdx > 14 || int(h265.PicWidthInLumaSamples) != size.X {
				t.Fatalf("%+v of %+v, %d bytes, %v", s, h265, data.size, size)
			}
			for l, n := range []uint8{s.NumRefIdxL0ActiveMinus1, s.NumRefIdxL1ActiveMinus1} {
				if kind == 2 || l == 1 && kind == 1 {
					continue
				}
				if n > 14 {
					t.Fatalf("%d entries", n+1)
				}
				for _, k := range s.RefPicList[l][:n+1] {
					if k > 14 || h265.ReferenceFrames[k].PictureId == invalidID {
						t.Fatalf("list %d refers to %d of %+v", l, k, h265.ReferenceFrames)
					}
				}
			}
			if h265.NumTileColumnsMinus1 > 19 || h265.NumTileRowsMinus1 > 21 {
				t.Fatalf("%d x %d tiles", h265.NumTileColumnsMinus1+1, h265.NumTileRowsMinus1+1)
			}
		case int(unsafe.Sizeof(sliceParameterBufferVP9{})):
			v := memory[decPictureParameterBufferVP9](w.params[0].data)
			if int(v.FrameHeaderLengthInBytes)+int(v.FirstPartitionSize) > data.size || v.FrameHeaderLengthInBytes == 0 || int(v.FrameWidth) > size.X || int(v.FrameHeight) > size.Y || v.FrameWidth == 0 || v.FrameHeight == 0 {
				t.Fatalf("%+v, %d bytes, %v", v, data.size, size)
			}
		case sizes.av1:
			v := memory[decPictureParameterBufferAV1](w.params[0].data)
			s := memory[sliceParameterBufferAV1](p.data)
			if s.TileRow >= uint16(v.TileRows) || s.TileColumn >= uint16(v.TileCols) || v.TileCols > 64 || v.TileRows > 64 {
				t.Fatalf("tile %d, %d of %d x %d", s.TileRow, s.TileColumn, v.TileRows, v.TileCols)
			}
			if int(v.FrameWidthMinus1) >= size.X || int(v.FrameHeightMinus1) >= size.Y {
				t.Fatalf("%d x %d in %v", v.FrameWidthMinus1+1, v.FrameHeightMinus1+1, size)
			}
			if kind := v.PicInfoFields & 3; kind == 1 || kind == 3 {
				for _, r := range v.RefFrameIdx {
					if r > 7 {
						t.Fatalf("reference %d", r)
					}
				}
			}
		}
	}
}

// sizes tell the codecs apart.
var sizes = struct{ h264, h265, av1 int }{
	int(unsafe.Sizeof(sliceParameterBufferH264{})), int(unsafe.Sizeof(sliceParameterBufferHEVC{})), int(unsafe.Sizeof(sliceParameterBufferAV1{})),
}
