package rtp

import "testing"

// Regression test for #366; the text below describes the bug it caught.
// FU-A fragments without the end bit are appended to the reassembly buffer
// for as long as the sender keeps sending them; STAP-A packets in between
// (which start every "sample") do not reset it.
func TestH264FUABounded(t *testing.T) {
	var d H264Depacketizer
	frag := make([]byte, 1200)
	frag[0] = 28   // FU-A
	frag[1] = 0x85 // start, type 5
	if _, err := d.Depacketize(frag); err != nil {
		t.Fatal(err)
	}
	frag[1] = 0x05 // continuation, never the end
	stap := []byte{24, 0, 1, 9}
	for i := 0; i < 50000; i++ {
		d.Depacketize(frag)
		if i%100 == 0 {
			d.Depacketize(stap)
		}
	}
	if len(d.fu) > 16<<20 {
		t.Fatalf("FU-A reassembly buffer holds %d MiB after 50000 fragments with no end bit", len(d.fu)>>20)
	}
}
