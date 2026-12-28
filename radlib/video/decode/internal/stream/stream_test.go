package stream_test

import (
	"bytes"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/video/decode/internal/stream"
)

func clip(t testing.TB, name string) (media.Track, [][]byte) {
	t.Helper()
	b, err := os.ReadFile("../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var r media.Demuxer
	if strings.HasSuffix(name, ".mp4") {
		r, err = mp4.NewReader(bytes.NewReader(b))
	} else {
		r, err = matroska.NewReader(bytes.NewReader(b))
	}
	if err != nil {
		t.Fatal(err)
	}
	var packets [][]byte
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return r.Tracks()[0], packets
		}
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, slices.Clone(p.Data))
	}
}

func TestNAL(t *testing.T) {
	for _, c := range []struct {
		name string
		hevc bool
		want stream.Info
	}{
		{"h264.mp4", false, stream.Info{Width: 150, Height: 98, BitDepth: 8, Chroma: 1, Reorder: 2, Primaries: 1, Transfer: 1, Matrix: 1}},
		{"h264-full.mp4", false, stream.Info{Width: 128, Height: 96, BitDepth: 8, Chroma: 1, FullRange: true}},
		{"h265.mp4", true, stream.Info{Width: 150, Height: 98, BitDepth: 8, Chroma: 1, Reorder: 2}},
		{"h265-10.mp4", true, stream.Info{Width: 144, Height: 96, BitDepth: 10, Chroma: 1, Reorder: 2}},
	} {
		track, packets := clip(t, c.name)
		n, err := stream.NewNAL(c.hevc, track.CodecPrivate)
		if err != nil {
			t.Fatal(c.name, err)
		}
		got := n.Info()
		if !c.want.FullRange && got.Primaries == 2 { // says nothing
			got.Primaries, got.Transfer, got.Matrix = 0, 0, 0
		}
		if c.want.FullRange {
			got.Primaries, got.Transfer, got.Matrix = 0, 0, 0
		}
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		sets := len(n.Sets())
		if c.hevc && sets != 3 || !c.hevc && sets != 2 {
			t.Errorf("%s: %d parameter sets", c.name, sets)
		}
		for i, p := range packets {
			sample, changed, err := n.Unit(p)
			if err != nil || changed || sample == nil {
				t.Fatalf("%s: packet %d: %d bytes, changed %v, %v", c.name, i, len(sample), changed, err)
			}
		}
	}
}

// The parameter sets inside the packets take over, and Reset gives them up.
func TestInBand(t *testing.T) {
	track, packets := clip(t, "h264-sizes.mp4")
	n, err := stream.NewNAL(false, track.CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	var changes []int
	for i, p := range packets {
		sample, changed, err := n.Unit(p)
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			changes = append(changes, i)
		}
		for at := 0; at < len(sample); {
			l := int(sample[at])<<24 | int(sample[at+1])<<16 | int(sample[at+2])<<8 | int(sample[at+3])
			if k := sample[at+4] & 31; k == 7 || k == 8 {
				t.Fatalf("packet %d: a parameter set in the sample", i)
			}
			at += 4 + l
		}
		w := 128
		if i >= 10 {
			w = 176
		}
		if n.Info().Width != w {
			t.Fatalf("packet %d: %d wide", i, n.Info().Width)
		}
	}
	if len(changes) != 1 || changes[0] != 10 {
		t.Errorf("changes at %v", changes)
	}
	n.Reset()
	if _, changed, err := n.Unit(packets[0]); err != nil || !changed || n.Info().Width != 128 {
		t.Errorf("after Reset: changed %v, %d wide, %v", changed, n.Info().Width, err)
	}
}

func TestVP9(t *testing.T) {
	for name, want := range map[string]stream.VP9{
		"vp9.webm":   {BitDepth: 8, Width: 150, Height: 98, SubX: 1, SubY: 1},
		"vp9-10.mp4": {Profile: 2, BitDepth: 10, Width: 144, Height: 96, SubX: 1, SubY: 1},
	} {
		_, packets := clip(t, name)
		h, key, err := stream.VP9KeyFrame(packets[0])
		h.Matrix = 0
		if err != nil || !key || h != want {
			t.Errorf("%s: %+v, %v, %v", name, h, key, err)
		}
		if _, key, err := stream.VP9KeyFrame(packets[1]); key || err != nil {
			t.Errorf("%s: the second packet: %v, %v", name, key, err)
		}
	}
	track, packets := clip(t, "vp9-10.mp4")
	h, _, _ := stream.VP9KeyFrame(packets[0])
	// What ffmpeg wrote, but for the level and the colours.
	got := stream.VPCC(h, int(track.CodecPrivate[5]), int(track.CodecPrivate[7]), int(track.CodecPrivate[8]), int(track.CodecPrivate[9]))
	if !bytes.Equal(got, track.CodecPrivate) {
		t.Errorf("vpcC %x, ffmpeg's %x", got, track.CodecPrivate)
	}
}

func TestAV1(t *testing.T) {
	track, packets := clip(t, "av1.mp4")
	s, found, err := stream.AV1Config(track.CodecPrivate)
	if err != nil || !found || s.Width != 150 || s.Height != 98 || s.BitDepth != 8 || s.Chroma != 1 {
		t.Fatalf("av1C: %+v, %v, %v", s, found, err)
	}
	in, found, err := stream.AV1Sequence(packets[0])
	// SVT-AV1 writes other tools into the one in the packets, so only the
	// fields are compared.
	if err != nil || !found || in.Info != s.Info || in.Profile != s.Profile {
		t.Errorf("in the first packet: %v, %v, %+v want %+v", found, err, in, s)
	}
	if got := stream.AV1C(s); !bytes.Equal(got, track.CodecPrivate) {
		t.Errorf("av1C %x, ffmpeg's %x", got, track.CodecPrivate)
	}
}

func FuzzNAL(f *testing.F) {
	for _, name := range []string{"h264.mp4", "h264-sizes.mp4", "h265.mp4", "h265-10.mp4"} {
		track, packets := clip(f, name)
		hevc := strings.HasPrefix(name, "h265")
		f.Add(hevc, track.CodecPrivate, packets[0])
		f.Add(hevc, track.CodecPrivate, packets[len(packets)-1])
	}
	f.Fuzz(func(t *testing.T, hevc bool, record, packet []byte) {
		n, err := stream.NewNAL(hevc, record)
		if err != nil {
			return
		}
		for range 2 {
			sample, _, err := n.Unit(packet)
			if err == nil && len(sample) > 4*len(packet) {
				t.Fatalf("%d bytes from %d", len(sample), len(packet))
			}
		}
		in := n.Info()
		if in.Width < 0 || in.Height < 0 || in.Width > 1<<14 || in.Height > 1<<15 || in.Reorder < 0 || in.Reorder > 16 {
			t.Fatalf("%+v", in)
		}
	})
}

func FuzzVP9AV1(f *testing.F) {
	for _, name := range []string{"vp9.webm", "vp9-10.mp4", "av1.mp4"} {
		track, packets := clip(f, name)
		f.Add(packets[0])
		f.Add(track.CodecPrivate)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		stream.VP9KeyFrame(b)
		stream.AV1Sequence(b)
		if s, found, err := stream.AV1Config(b); err == nil && found {
			stream.AV1C(s)
		}
	})
}
