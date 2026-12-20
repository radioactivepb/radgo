package zstd_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/compress/zstd"
)

// The constructors return the concrete *Reader, so methods can be added
// after v1.0.0 without a break; *Reader is still an io.ReadCloser and an
// io.WriterTo.
func TestReaderIsConcrete(t *testing.T) {
	c, err := zstd.Encode([]byte("hello"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var r *zstd.Reader = zstd.NewReader(bytes.NewReader(c))
	var _ *zstd.Reader = zstd.NewReaderDict(bytes.NewReader(c))
	ro, err := zstd.NewReaderOptions(bytes.NewReader(c), nil)
	var _ *zstd.Reader = ro
	if err != nil {
		t.Fatal(err)
	}
	var _ io.ReadCloser = r
	var _ io.WriterTo = r
	b, err := io.ReadAll(r)
	if err != nil || string(b) != "hello" {
		t.Fatalf("got %q, %v", b, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestErrFormatAndErrDictMissing(t *testing.T) {
	_, err := zstd.Decode([]byte("not zstd at all"))
	if !errors.Is(err, zstd.ErrFormat) {
		t.Errorf("bad magic: got %v, want ErrFormat", err)
	}
	_, err = io.ReadAll(zstd.NewReader(bytes.NewReader([]byte("not zstd at all"))))
	if !errors.Is(err, zstd.ErrFormat) {
		t.Errorf("bad magic (stream): got %v, want ErrFormat", err)
	}
	d, err := zstd.ParseDict(trainedDict(t))
	if err != nil {
		t.Fatal(err)
	}
	c, err := zstd.Encode([]byte("some text to compress with a dictionary"), &zstd.WriterOptions{Dict: d})
	if err != nil {
		t.Fatal(err)
	}
	_, err = zstd.Decode(c)
	if !errors.Is(err, zstd.ErrDictMissing) {
		t.Errorf("missing dictionary: got %v, want ErrDictMissing", err)
	}
}

func trainedDict(t *testing.T) []byte {
	t.Helper()
	var samples [][]byte
	for i := 0; i < 400; i++ {
		samples = append(samples, []byte("sample record number with shared words and some text to compress "+string(rune('a'+i%26))))
	}
	b, err := zstd.BuildDict(samples, &zstd.DictOptions{Size: 4096})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestZeroReader checks that a zero Reader, not made with NewReader,
// returns an error from Read and WriteTo instead of panicking (#97
// comment 4238, nit 2), and that Close still works.
func TestZeroReader(t *testing.T) {
	var z zstd.Reader
	if n, err := z.Read(make([]byte, 8)); n != 0 || err == nil || err == io.EOF {
		t.Errorf("Read on a zero Reader: %d, %v; want 0 and an error", n, err)
	}
	var z2 zstd.Reader
	if n, err := z2.WriteTo(io.Discard); n != 0 || err == nil {
		t.Errorf("WriteTo on a zero Reader: %d, %v; want 0 and an error", n, err)
	}
	var z3 zstd.Reader
	if err := z3.Close(); err != nil {
		t.Errorf("Close on a zero Reader: %v", err)
	}
}

// TestDCZErrors checks that DecodeDCZ's header and dictionary errors
// match ErrFormat and ErrDictMissing (#97 comment 4238, nit 3).
func TestDCZErrors(t *testing.T) {
	dict := bytes.Repeat([]byte("dictionary "), 100)
	c, err := zstd.EncodeDCZ([]byte("hello"), dict, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zstd.DecodeDCZ([]byte("plain"), dict); !errors.Is(err, zstd.ErrFormat) {
		t.Errorf("no dcz header: %v, want ErrFormat", err)
	}
	if _, err := zstd.DecodeDCZ(c, []byte("other")); !errors.Is(err, zstd.ErrDictMissing) {
		t.Errorf("wrong dictionary: %v, want ErrDictMissing", err)
	}
	if got, err := zstd.DecodeDCZ(c, dict); err != nil || string(got) != "hello" {
		t.Errorf("right dictionary: %q, %v", got, err)
	}
}
