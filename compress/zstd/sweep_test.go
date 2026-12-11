package zstd_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radlib-go/compress/zstd"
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
