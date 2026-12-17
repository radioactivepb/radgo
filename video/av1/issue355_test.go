package av1

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// TestIssue355FrameIDNumbers: a 16x16, two-frame stream from libaom 3.8
// (ffmpeg -c:v libaom-av1 -aom-params error-resilient=1), which sets
// frame_id_numbers_present_flag in the sequence header. dav1d and libaom
// both decode it to the same 768 bytes (sha256 below).
func TestIssue355FrameIDNumbers(t *testing.T) {
	data, _ := hex.DecodeString("12000a0a000000019fff036be401322b12525001e10000059705007a688daeb93159dd05e9a055bd3dd5a08e70e5b519cdb38f96a26fa79173cd401200322539292c04080000000000000000000000000000000000000000000017c00000160000007690")
	var d Decoder
	frames, err := d.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for _, f := range frames {
		got = appendPlanes(got, f)
	}
	sum := sha256.Sum256(got)
	if hex.EncodeToString(sum[:]) != "8fa90f2645d37d4584555dc5fb46f901f10f6d82d81a3aa3e12defc94c4241d1" {
		t.Fatalf("%d frames, %d bytes: output differs from dav1d and libaom", len(frames), len(got))
	}
}
