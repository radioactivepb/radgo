package av1

import (
	"errors"
	"testing"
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
	d.seq.MaxWidth = 100
	if err := d.computeImageSize(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("over the sequence maximum: %v, want ErrInvalid", err)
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
