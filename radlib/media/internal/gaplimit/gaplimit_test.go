package gaplimit

import (
	"math"
	"testing"
)

func TestFill(t *testing.T) {
	var l Limit
	if !l.Fill(free/2, 2) || l.Fill(1, 1) {
		t.Fatal("without input, free samples over all channels may be filled in")
	}
	// Each byte that was read allows more, by where it lies or, when that
	// is not known, by the data of the packets.
	l.Read(-1, 100)
	if !l.Fill(100*perByte, 1) || l.Fill(1, 1) {
		t.Error("100 bytes of data")
	}
	l.Read(5000, 100)
	if !l.Fill(5000*perByte, 1) || l.Fill(1, 1) {
		t.Error("a packet at 5000")
	}
	l.Read(0, 100) // the same part again, after a seek
	if l.Fill(1, 1) {
		t.Error("reading a part again allows more")
	}
	l.Reset()
	if !l.Fill(free+5100*perByte, 1) || l.Fill(1, 1) {
		t.Error("after Reset")
	}
	l.Reset()
	l.Read(math.MaxInt64-200, 100)
	if !l.Fill(1<<40, 255) {
		t.Error("a place near the largest int64")
	}
}
