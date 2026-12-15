package meta

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"runtime"
	"testing"
)

func b4chunk(typ string, d []byte) []byte {
	b := append([]byte(typ), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(d)))
	b = append(b, d...)
	if len(d)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// TestB4RewriteWebPCanvasWidth: Rewrite must keep the VP8X canvas size (#300).
func TestB4RewriteWebPCanvasWidth(t *testing.T) {
	for _, dim := range [][2]int{{1024, 768}, {512, 512}, {2048, 1536}, {300, 200}, {768, 1024}} {
		w, h := dim[0], dim[1]
		x := make([]byte, 10)
		x[4], x[5], x[6] = byte(w-1), byte((w-1)>>8), byte((w-1)>>16)
		x[7], x[8], x[9] = byte(h-1), byte((h-1)>>8), byte((h-1)>>16)
		body := append([]byte("WEBP"), b4chunk("VP8X", x)...)
		body = append(body, b4chunk("VP8 ", make([]byte, 20))...)
		f := append([]byte("RIFF\x00\x00\x00\x00"), body...)
		binary.LittleEndian.PutUint32(f[4:], uint32(len(body)))
		var out bytes.Buffer
		if err := Rewrite(&out, bytes.NewReader(f), Edit{XMP: []byte("<x/>")}); err != nil {
			t.Fatal(err)
		}
		o := out.Bytes()
		i := bytes.Index(o, []byte("VP8X"))
		d := o[i+8:]
		gotW := (int(d[4]) | int(d[5])<<8 | int(d[6])<<16) + 1
		gotH := (int(d[7]) | int(d[8])<<8 | int(d[9])<<16) + 1
		if gotW != w || gotH != h {
			t.Errorf("canvas %dx%d rewritten as %dx%d", w, h, gotW, gotH)
		}
	}
}

func b4zeros(n int) []byte {
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	zw.Write(make([]byte, n))
	zw.Close()
	return zb.Bytes()
}

// TestB4PNGTextInflateAmplification: compressed text chunks whose keyword
// is not used must not be inflated (#306).
func TestB4PNGTextInflateAmplification(t *testing.T) {
	d := append([]byte("junk\x00\x00"), b4zeros(64<<20)...)
	png := []byte("\x89PNG\r\n\x1a\n")
	png = appendChunk(png, "IHDR", make([]byte, 13))
	for range 100 {
		png = appendChunk(png, "zTXt", d)
	}
	png = appendChunk(png, "IEND")
	var ms0, ms1 runtime.MemStats
	runtime.ReadMemStats(&ms0)
	if _, err := ReadBytes(png); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&ms1)
	if got := (ms1.TotalAlloc - ms0.TotalAlloc) >> 20; got > 64 {
		t.Errorf("%d KiB PNG made ReadBytes allocate %d MiB", len(png)>>10, got)
	}
}

// TestB4PNGInflateBudget: inflate stops at the per-file budget (#306).
func TestB4PNGInflateBudget(t *testing.T) {
	z := b4zeros(1000)
	budget := int64(1500)
	if out := inflate(z, &budget); len(out) != 1000 || budget != 500 {
		t.Fatalf("first: %d bytes, budget %d", len(out), budget)
	}
	if out := inflate(z, &budget); len(out) != 500 || budget != 0 {
		t.Fatalf("second: %d bytes, budget %d; want 500, 0", len(out), budget)
	}
	if out := inflate(z, &budget); out != nil {
		t.Fatalf("after budget: %d bytes", len(out))
	}
}

// TestB4SummaryXMPLatitudeRange: a latitude over 90 degrees is not a
// position (#315).
func TestB4SummaryXMPLatitudeRange(t *testing.T) {
	x := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:exif="http://ns.adobe.com/exif/1.0/" exif:GPSLatitude="120,30,0N" exif:GPSLongitude="10,0,0E"/></rdf:RDF></x:xmpmeta>`
	s := (&Metadata{XMP: []byte(x)}).Summary()
	if s.HasGPS && (s.Latitude > 90 || s.Latitude < -90) {
		t.Errorf("Summary accepted latitude %v", s.Latitude)
	}
}
