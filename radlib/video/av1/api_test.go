package av1

import (
	"errors"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// TestSequenceHeaderFieldNames: the v0.5.1 names TransferCharacteris and
// ReducedStillPict are spelled out before v1.0.0 (api-review/radlib.md).
func TestSequenceHeaderFieldNames(t *testing.T) {
	s := SequenceHeader{TransferCharacteristics: 13, ReducedStillPicture: true}
	f := Frame{TransferCharacteristics: s.TransferCharacteristics}
	if f.TransferCharacteristics != 13 || !s.ReducedStillPicture {
		t.Fatal(s, f)
	}
}

// TestExportedErrors: the decoder's limit, invalid and unsupported
// errors match exported sentinels.
func TestExportedErrors(t *testing.T) {
	if DefaultMaxPixels != 1<<28 {
		t.Fatalf("DefaultMaxPixels = %d", DefaultMaxPixels)
	}
	d := &Decoder{seq: &SequenceHeader{MaxWidth: 1 << 16, MaxHeight: 1 << 16}}
	d.fh.frameWidth, d.fh.upscaledWidth, d.fh.frameHeight = 16384, 16384, 16385
	if err := d.computeImageSize(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over DefaultMaxPixels: %v, want ErrTooLarge", err)
	}
	// The sequence header's maximum is no limit: SVT-AV1 writes larger frames.
	d.seq.MaxWidth, d.fh.frameHeight = 100, 100
	if err := d.computeImageSize(); err != nil {
		t.Fatalf("over the sequence maximum: %v", err)
	}
	if !errors.Is(errTruncated, ErrInvalid) {
		t.Fatal("truncated data does not match ErrInvalid")
	}
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("ErrUnsupported does not match errors.ErrUnsupported")
	}
	// Truncated input through the public API.
	var dec Decoder
	if _, err := dec.Decode([]byte{0x0a, 0x0b, 0x00}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("truncated sequence header: %v, want ErrInvalid", err)
	}
	if KeyFrame != 0 || InterFrame != 1 || IntraOnlyFrame != 2 || SwitchFrame != 3 {
		t.Fatal("frame type constants")
	}
}

// TestFrameColor (issue #155): every decoded frame carries the sequence
// header's colour description in Frame.Color, as media.ColorInfo, with
// H.273 unspecified (2) reported as media.ColorInfo's unspecified (0).
func TestFrameColor(t *testing.T) {
	for _, name := range []string{"clip-aom10i.obu", "clip-aomgray.obu", "clip-rav1e.obu"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var d Decoder
		frames, err := d.Decode(data)
		if err != nil || len(frames) == 0 {
			t.Fatalf("%s: %d frames, %v", name, len(frames), err)
		}
		s := d.seq
		// The clips leave every value unspecified (2 in the header), so
		// Color must equal a track with no colour description.
		if s.ColorPrimaries != 2 || s.TransferCharacteristics != 2 || s.MatrixCoefficients != 2 {
			t.Fatalf("%s: clip now has a colour description; update the test", name)
		}
		want := media.ColorInfo{FullRange: s.FullRange, BitDepth: s.BitDepth}
		for i, f := range frames {
			if f.Color != want {
				t.Fatalf("%s frame %d: Color %+v, want %+v", name, i, f.Color, want)
			}
			if f.ColorPrimaries != 2 || f.TransferCharacteristics != 2 || f.MatrixCoefficients != 2 || f.Color.FullRange != f.FullRange || f.Color.BitDepth != f.BitDepth {
				t.Fatalf("%s frame %d: Color %+v differs from the other fields", name, i, f.Color)
			}
		}
		t.Logf("%s: %+v", name, frames[0].Color)
	}
}

// TestFrameColorDescribed: a sequence header with a colour description
// (BT.709 primaries, sRGB transfer, BT.709 matrix, full range) reaches
// Frame.Color. The test clips leave every value unspecified, so the
// output process is run again on a decoded picture with those values.
func TestFrameColorDescribed(t *testing.T) {
	data, err := os.ReadFile("testdata/clip-rav1e.obu")
	if err != nil {
		t.Fatal(err)
	}
	var d Decoder
	if _, err := d.Decode(data); err != nil {
		t.Fatal(err)
	}
	r := d.ref[0]
	if r.frame == nil {
		t.Fatal("no reference picture")
	}
	d.seq.ColorPrimaries, d.seq.TransferCharacteristics, d.seq.MatrixCoefficients, d.seq.FullRange = 1, 13, 1, true
	d.output(r.frame, r.upscaledWidth, r.frameHeight, r.renderWidth, r.renderHeight, KeyFrame, false, filmGrainParams{})
	out, _ := d.Drain()
	if len(out) != 1 {
		t.Fatalf("%d frames output", len(out))
	}
	want := media.ColorInfo{Primaries: 1, Transfer: 13, Matrix: 1, FullRange: true, BitDepth: 8}
	if got := out[0].Color; got != want {
		t.Fatalf("Color %+v, want %+v", got, want)
	}
	// Only the values left unspecified (2) become 0; Identity (0) stays.
	d.seq.ColorPrimaries, d.seq.TransferCharacteristics, d.seq.MatrixCoefficients, d.seq.FullRange = 1, 2, 0, false
	d.output(r.frame, r.upscaledWidth, r.frameHeight, r.renderWidth, r.renderHeight, KeyFrame, false, filmGrainParams{})
	out, _ = d.Drain()
	want = media.ColorInfo{Primaries: 1, BitDepth: 8}
	if got := out[0].Color; got != want {
		t.Fatalf("partly described: Color %+v, want %+v", got, want)
	}
	if f := out[0]; f.ColorPrimaries != 1 || f.TransferCharacteristics != 2 || f.MatrixCoefficients != 0 {
		t.Fatalf("raw code points %d/%d/%d changed", f.ColorPrimaries, f.TransferCharacteristics, f.MatrixCoefficients)
	}
}
