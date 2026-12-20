package mp4

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

func testBox(typ string, payload []byte) []byte {
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(b, uint32(8+len(payload)))
	copy(b[4:], typ)
	return append(b, payload...)
}

// Structural errors wrap ErrFormat (or media.ErrUnsupported), so callers
// can branch on them.
func TestStructuralErrors(t *testing.T) {
	ftyp := testBox("ftyp", []byte("isom\x00\x00\x02\x00isom"))
	mdat := testBox("mdat", []byte("data"))
	for _, c := range []struct {
		name string
		in   []byte
		want error
	}{
		{"empty", nil, ErrFormat},
		{"ftyp only", ftyp, ErrFormat},
		{"moof before moov", append(append([]byte{}, ftyp...), testBox("moof", nil)...), ErrFormat},
		{"no tracks", append(append([]byte{}, ftyp...), testBox("moov", nil)...), ErrFormat},
		{"mdat first, streaming", append(append([]byte{}, ftyp...), mdat...), media.ErrUnsupported},
	} {
		// bytes.Buffer is not an io.ReadSeeker, so the Reader streams.
		_, err := NewReader(bytes.NewBuffer(c.in))
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := NewReader(bytes.NewReader(append(append([]byte{}, ftyp...), testBox("moov", nil)...))); !errors.Is(err, ErrFormat) {
		t.Errorf("no tracks, seekable: %v", err)
	}
}
