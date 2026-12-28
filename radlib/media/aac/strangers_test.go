package aac

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/mp4"
)

func unzipped(t *testing.T, name string) []byte {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(testFile(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestLoudPackets reads files with a packet that is right in form, but whose
// sound is far over full scale or no number. Nothing of it may come out, nor
// stay in the filters.
func TestLoudPackets(t *testing.T) {
	for _, name := range []string{"loud.aac.gz", "nan.aac.gz", "nan-hev2.aac.gz"} {
		x, damaged := readDamaged(t, open(t, unzipped(t, name)))
		if damaged != 1 {
			t.Errorf("%s: %d reports of damage", name, damaged)
		}
		heard := false
		for i, v := range x {
			if !(v >= -64 && v <= 64) {
				t.Fatalf("%s: sample %d is %v", name, i, v)
			}
			heard = heard || i > len(x)*3/4 && v != 0
		}
		if want := highEfficiency && name == "nan-hev2.aac.gz"; want && !heard {
			t.Errorf("%s: silent after the damage", name)
		}
	}
}

// TestID3Between has a tag between packets, whose size has the lowest bits
// that a sum and an or treat differently.
func TestID3Between(t *testing.T) {
	x, damaged := readDamaged(t, open(t, unzipped(t, "id3.aac.gz")))
	if damaged != 0 || len(x) != 8*frameSize {
		t.Errorf("%d samples, %d reports of damage", len(x), damaged)
	}
}

// TestPairWithParametricStereo reads two channels whose setup data promises
// parametric stereo, which only one channel can have.
func TestPairWithParametricStereo(t *testing.T) {
	b := unzipped(t, "pair-ps.m4a.gz")
	x, damaged := readDamaged(t, open(t, b))
	if damaged != 0 {
		t.Error(damaged, "reports of damage")
	}
	// The same packets in a file that says it rightly.
	d, err := mp4.NewReader(bytes.NewReader(testFile(t, "he.m4a")))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	y, _ := readDamaged(t, r)
	n := min(len(x), len(y))
	if n < 40000 {
		t.Fatal(len(x), len(y), "samples")
	}
	for i := range n {
		if x[i] != y[i] {
			t.Fatalf("sample %d is %v, not %v", i, x[i], y[i])
		}
	}
}
