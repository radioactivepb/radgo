package matroska

import (
	"bytes"
	"testing"
)

// A small packet does not keep what lay beside it in a large BlockGroup.
func TestPacketKeepsLittle(t *testing.T) {
	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
	w.Master(idSegment, func(w *ElementWriter) {
		w.Master(idInfo, func(w *ElementWriter) { w.Uint(idTimestampScale, 1000000) })
		w.Master(idTracks, func(w *ElementWriter) {
			w.Master(idTrackEntry, func(w *ElementWriter) {
				w.Uint(idTrackNumber, 1)
				w.Uint(idTrackType, 1)
				w.String(idCodecID, "V_VP9")
			})
		})
		w.Master(idCluster, func(w *ElementWriter) {
			w.Uint(idTimestamp, 0)
			w.Master(idBlockGroup, func(w *ElementWriter) {
				w.Bytes(idBlock, []byte("\x81\x00\x00\x00frame"))
				w.Bytes(0x75AF, make([]byte, 1<<20)) // an element that nobody knows
			})
		})
	})
	r, err := NewReader(bytes.NewReader(w.Buf))
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.ReadPacket()
	if err != nil || string(p.Data) != "frame" {
		t.Fatalf("%+v, %v", p, err)
	}
	if cap(p.Data) > 1000 {
		t.Errorf("a packet of %d bytes keeps %d", len(p.Data), cap(p.Data))
	}
}
