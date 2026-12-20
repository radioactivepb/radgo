package matroska

import (
	"bytes"
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// Structural errors wrap ErrFormat, and an unknown DocType wraps
// media.ErrUnsupported, so callers can branch on them.
func TestStructuralErrors(t *testing.T) {
	var notEBML ElementWriter
	notEBML.Uint(idSegment, 0)
	var docType ElementWriter
	docType.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "nonsense") })
	var noTracks ElementWriter
	noTracks.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "webm") })
	noTracks.Master(idSegment, func(w *ElementWriter) {
		w.Master(idCluster, func(w *ElementWriter) { w.Uint(idTimestamp, 0) })
	})
	for _, c := range []struct {
		name string
		in   []byte
		want error
	}{
		{"not EBML", notEBML.Buf, ErrFormat},
		{"DocType", docType.Buf, media.ErrUnsupported},
		{"no Tracks", noTracks.Buf, ErrFormat},
	} {
		if _, err := NewReader(bytes.NewReader(c.in)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}
