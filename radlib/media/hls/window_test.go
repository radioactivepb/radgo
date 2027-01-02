package hls

import (
	"testing"
	"time"
)

// While nobody reads, the window moves on as the server does.
func TestWindowMovesOn(t *testing.T) {
	const s = time.Second
	r := &Reader{span: span{first: 10 * s, edge: 30 * s, end: 36 * s, margin: 2 * s, target: 2 * s}}
	r.span.seen = time.Now().Add(-62 * s)
	if from, to := r.Window(); from < 72*s || from > 73*s || to < 90*s || to > 91*s {
		t.Errorf("sliding: %v to %v", from, to)
	}
	r.span.keeps = true // an EVENT playlist
	if from, to := r.Window(); from != 10*s || to < 90*s || to > 91*s {
		t.Errorf("growing: %v to %v", from, to)
	}
	r.span.ended = true
	if from, to := r.Window(); from != 10*s || to != 36*s {
		t.Errorf("ended: %v to %v", from, to)
	}
}
