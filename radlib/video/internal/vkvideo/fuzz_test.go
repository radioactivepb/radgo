//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"testing"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// FuzzCodec writes what the driver would get for any stream, and checks what
// the Decoder relies on.
func FuzzCodec(f *testing.F) {
	p, err := chelper.Start(chelper.Options{Memory: 1 << 30})
	if err != nil {
		f.Skip(err)
	}
	f.Cleanup(p.Stop)
	b := p.NewBatch()
	codecs := []string{media.CodecH264, media.CodecH265, media.CodecVP9, media.CodecAV1}
	for _, path := range []string{
		"../h264/testdata/tff.mp4", "../h264/testdata/fields-0.mp4", "../h264/testdata/pyramid.mp4", sharedClips + "h264-sizes.mp4",
		"../h265/testdata/lists.mp4", "../h265/testdata/field.mp4", "../h265/testdata/scaling.mp4",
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
	f.Fuzz(func(t *testing.T, kind byte, private, a, c, e []byte) {
		k := media.Track{Kind: media.KindVideo, Codec: codecs[kind%4], CodecPrivate: private, Timescale: 30}
		codec, _, err := newCodec(k)
		if err != nil {
			return
		}
		codec.stream()
		shown := map[uint64]int{}
		do := func(steps []step) {
			for _, s := range steps {
				if v := s.Pic; v != nil {
					b.Reset()
					if v.slot < 0 || v.slot >= maxSlots || v.coded.X <= 0 || v.coded.Y <= 0 || len(v.data) == 0 {
						t.Fatalf("slot %d, %v, %d pieces", v.slot, v.coded, len(v.data))
					}
					if v.coded.X > v.stream.size.X || v.coded.Y > v.stream.size.Y {
						t.Fatalf("%v is larger than the stream's %v", v.coded, v.stream.size)
					}
					if c := v.look.Crop; c.Empty() || c.Min.X < 0 || c.Min.Y < 0 || c.Max.X > v.coded.X || c.Max.Y > v.coded.Y {
						t.Fatalf("crop %v of %v", c, v.coded)
					}
					seen := map[int]bool{}
					for _, r := range v.refs {
						if r.slot < 0 || r.slot >= maxSlots || seen[r.slot] {
							t.Fatalf("reference slot %d", r.slot)
						}
						seen[r.slot] = true
						r.info(b)
					}
					if v.makeParams != nil {
						v.makeParams(b)
					}
					v.info(b, make([]uint32, len(v.data)), func(s int) bool { return seen[s] })
					v.setup(b)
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
