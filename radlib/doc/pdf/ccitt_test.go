package pdf

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func ccittPDF(t *testing.T, data []byte, parms string, opts *Options) (*Reader, *Stream) {
	return ccittPDFDict(t, data, "/DecodeParms "+parms, opts)
}

func ccittPDFDict(t *testing.T, data []byte, entries string, opts *Options) (*Reader, *Stream) {
	t.Helper()
	pdf := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] >>",
		fmt.Sprintf("<< /Length %d /Filter /CCITTFaxDecode %s >>\nstream\n%s\nendstream", len(data), entries, data),
	)
	r, err := Open(bytes.NewReader(pdf), int64(len(pdf)), opts)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r.Object(Ref{Num: 4}).(*Stream)
	if s == nil {
		t.Fatal("no stream")
	}
	return r, s
}

func readVector(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "ccitt", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// CCITTFaxDecode streams decode to packed rows (data made by libtiff,
// radlib/internal/ccitt/testdata).
func TestCCITTFaxDecode(t *testing.T) {
	for _, c := range []struct{ name, parms string }{
		{"g4_small", "<< /K -1 /Columns 61 /Rows 40 >>"},
		{"g4_page", "<< /K -1 /Columns 400 >>"},
		{"g3_1d", "<< /Columns 400 /Rows 300 /EndOfLine true >>"},
		{"g3_2d", "<< /K 4 /Columns 400 /EndOfLine true >>"},
		{"mh_aligned", "<< /Columns 203 /Rows 90 /EncodedByteAlign true /EndOfBlock false >>"},
	} {
		r, s := ccittPDF(t, readVector(t, c.name+".bin"), c.parms, nil)
		got, err := r.ReadStream(s)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if want := readVector(t, c.name+".raw"); !bytes.Equal(got, want) {
			t.Fatalf("%s: got %d bytes, want %d", c.name, len(got), len(want))
		}
	}
	// BlackIs1 inverts the output.
	r, s := ccittPDF(t, readVector(t, "g4_small.bin"), "<< /K -1 /Columns 61 /Rows 40 /BlackIs1 true >>", nil)
	got, err := r.ReadStream(s)
	want := readVector(t, "g4_small.raw")
	if err != nil || len(got) != len(want) || got[1] != ^want[1] {
		t.Fatalf("BlackIs1: %v", err)
	}
}

func TestCCITTFaxDecodeRefusals(t *testing.T) {
	// Uncompressed mode: unsupported, named.
	r, s := ccittPDF(t, []byte{0x03, 0xc0, 0, 0}, "<< /K -1 /Columns 8 >>", nil)
	_, err := r.ReadStream(s)
	var fe *UnsupportedFilterError
	if !errors.As(err, &fe) || fe.Filter != "CCITTFaxDecode" {
		t.Fatalf("uncompressed: %v", err)
	}
	// Too wide.
	r, s = ccittPDF(t, []byte{0xff}, "<< /K -1 /Columns 1000000000 >>", nil)
	if _, err := r.ReadStream(s); !errors.Is(err, ErrMalformed) {
		t.Fatalf("wide: %v", err)
	}
	// One bit a row: the stream cap holds.
	r, s = ccittPDF(t, bytes.Repeat([]byte{0xff}, 4096), "<< /K -1 /Columns 100000 >>", &Options{MaxStreamSize: 1 << 20})
	if _, err := r.ReadStream(s); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("cap: %v", err)
	}
}

// Without Rows, an image's Height ends decoding: bytes after the last row
// are not decoded as more rows (review finding on the first version).
func TestCCITTHeightIsRows(t *testing.T) {
	data := append(readVector(t, "g4_small.bin"), 0xff, 0xff, '\n')
	r, s := ccittPDFDict(t, data, "/Height 40 /DecodeParms << /K -1 /Columns 61 /EndOfBlock false >>", nil)
	got, err := r.ReadStream(s)
	if err != nil || !bytes.Equal(got, readVector(t, "g4_small.raw")) {
		t.Fatalf("err %v, %d bytes", err, len(got))
	}
}
