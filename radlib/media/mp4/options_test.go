package mp4

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// readErr opens b with opt and reads every packet, returning the first
// error other than io.EOF.
func readErr(b []byte, stream bool, opt *ReaderOptions) error {
	var src io.Reader = bytes.NewReader(b)
	if stream {
		src = onlyReader{src}
	}
	r, err := NewReaderOptions(src, opt)
	if err != nil {
		return err
	}
	for {
		if _, err := r.ReadPacket(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// fragmentedSmall remuxes small.mp4 as a fragmented file.
func fragmentedSmall(t *testing.T) []byte {
	t.Helper()
	r := openSmall(t)
	ws := &memWS{}
	w := NewWriter(ws)
	w.Fragmented = true
	for _, tr := range r.Tracks() {
		if _, err := w.AddTrack(tr); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range readAll(t, r) {
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return ws.b
}

// TestReaderOptions (issue #147): each ReaderOptions limit is applied, its
// error matches both ErrTooLarge and media.ErrTooLarge, and nil, zero and
// negative values read the file as NewReader does.
func TestReaderOptions(t *testing.T) {
	small, err := os.ReadFile("testdata/small.mp4")
	if err != nil {
		t.Fatal(err)
	}
	frag := fragmentedSmall(t)
	for _, c := range []struct {
		name     string
		b        []byte
		stream   bool
		opt      *ReaderOptions
		tooLarge bool
	}{
		{"nil", small, false, nil, false},
		{"zero", small, false, &ReaderOptions{}, false},
		{"no limits", small, false, &ReaderOptions{MaxHeader: -1, MaxFragment: -1, MaxPacket: -1, MaxSamples: -1}, false},
		{"header", small, false, &ReaderOptions{MaxHeader: 100}, true},
		{"packet", small, false, &ReaderOptions{MaxPacket: 10}, true},
		{"samples", small, false, &ReaderOptions{MaxSamples: 5}, true},
		{"fragment", frag, false, &ReaderOptions{MaxFragment: 50}, true},
		{"fragment stream", frag, true, &ReaderOptions{MaxFragment: 50}, true},
		{"fragment samples", frag, true, &ReaderOptions{MaxSamples: 5}, true},
		{"fragment packet stream", frag, true, &ReaderOptions{MaxPacket: 10}, true},
		{"fragment ok", frag, true, &ReaderOptions{MaxFragment: 1 << 20}, false},
	} {
		err := readErr(c.b, c.stream, c.opt)
		if !c.tooLarge {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
			t.Errorf("%s: %v, want ErrTooLarge matching media.ErrTooLarge", c.name, err)
		}
	}
	if ErrTooLarge.Error() != "mp4: box too large" {
		t.Errorf("ErrTooLarge text %q changed", ErrTooLarge)
	}
}
