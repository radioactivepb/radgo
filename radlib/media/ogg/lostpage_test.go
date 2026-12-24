package ogg

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

func testFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// repage writes the packets of an Ogg file again, with pages of a size.
func repage(t *testing.T, file []byte, size int) []byte {
	t.Helper()
	r := fresh(t, file)
	var out bytes.Buffer
	w := NewWriter(&out)
	w.PageSize = size
	id, err := w.AddTrack(r.Tracks()[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range drain(t, r) {
		p.Track = id
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestLostPage damages each page of a file in turn (#384). The packets that
// were not on it stay as they are, with their times, and nothing else comes.
func TestLostPage(t *testing.T) {
	var theora bytes.Buffer
	w := NewWriter(&theora)
	id, err := w.AddTrack(theoraTrack())
	if err != nil {
		t.Fatal(err)
	}
	for i := range int64(60) {
		p := append([]byte{0x40, byte(i)}, bytes.Repeat([]byte{byte(i)}, int(i*37%500))...)
		if i%12 == 0 {
			p[0] = 0
		}
		step := int64(1)
		if err := w.WritePacket(media.Packet{Track: id, PTS: i * step, DTS: i * step, Duration: step, Key: i%12 == 0, Data: p}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string][]byte{"opus": testFile(t, "sine10ms.opus"), "vorbis": testFile(t, "sine.ogg"), "theora": theora.Bytes()} {
		for _, size := range []int{200, 700, 4000} {
			t.Run(fmt.Sprint(name, size), func(t *testing.T) { testLostPage(t, repage(t, file, size)) })
		}
	}
}

func testLostPage(t *testing.T, file []byte) {
	want := drain(t, fresh(t, file))
	// Which pages hold a part of each packet.
	type span struct{ from, to int }
	var pages []int64
	var spans []span
	headers, open := 3, false
	if want[0].Track == 1 && fresh(t, file).Tracks()[0].Codec == media.CodecOpus {
		headers = 2
	}
	for pr := NewPageReader(bytes.NewReader(file)); ; {
		pg, err := pr.ReadPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		n := len(pages)
		pages = append(pages, pg.Pos)
		parts, complete := pg.Packets()
		for i := range parts {
			if !open {
				spans = append(spans, span{n, n})
			}
			spans[len(spans)-1].to = n
			open = i == len(parts)-1 && !complete
		}
	}
	first := spans[headers-1].to + 1 // the first page of data
	spans = spans[headers:]
	if len(spans) != len(want) || len(pages) == first {
		t.Fatalf("%d packets, want %d; %d pages", len(spans), len(want), len(pages))
	}
	vorbis := headers == 3 && want[0].Key && fresh(t, file).Tracks()[0].Codec == media.CodecVorbis
	for lost := first; lost < len(pages); lost++ {
		b := bytes.Clone(file)
		b[pages[lost]+22] ^= 1 // the checksum
		got := drain(t, fresh(t, b))
		after := false // the packet before was lost
		for i, p := range want {
			if spans[i].from <= lost && lost <= spans[i].to {
				after = true
				continue
			}
			if len(got) == 0 {
				t.Fatalf("page %d of %d is lost: packet %d is missing", lost, len(pages), i)
			}
			g := got[0]
			got = got[1:]
			if after && vorbis { // its length depends on the block before it
				p.PTS, p.DTS, p.Duration = p.PTS+p.Duration, p.PTS+p.Duration, 0
			}
			late := p.PTS - g.PTS
			if spans[i].from == len(pages)-1 && lost == len(pages)-2 && late > 0 && late <= 2048 {
				g.PTS, g.DTS = p.PTS, p.DTS // the end of the last packet is cut off, by an unknown length
			}
			if spans[i].from == len(pages)-1 && lost == len(pages)-2 {
				g.Duration = p.Duration
			}
			after = false
			if !bytes.Equal(g.Data, p.Data) || g.PTS != p.PTS || g.DTS != p.DTS || g.Duration != p.Duration || g.Key != p.Key {
				t.Fatalf("page %d of %d is lost: packet %d is %d bytes, time %d, duration %d, key %v; want %d, %d, %d, %v", lost, len(pages), i,
					len(g.Data), g.PTS, g.Duration, g.Key, len(p.Data), p.PTS, p.Duration, p.Key)
			}
		}
		if len(got) != 0 {
			t.Errorf("page %d is lost: %d packets too many", lost, len(got))
		}
	}
}

// TestNoSequence: a file whose pages all have one sequence number, or numbers
// that skip, is read as before.
func TestNoSequence(t *testing.T) {
	file := repage(t, testFile(t, "sine10ms.opus"), 700)
	want := drain(t, fresh(t, file))
	for _, step := range []uint32{0, 2} {
		var b bytes.Buffer
		w := NewPageWriter(&b)
		n := uint32(0)
		whole := true
		for pr := NewPageReader(bytes.NewReader(file)); ; n++ {
			pg, err := pr.ReadPage()
			if err != nil {
				break
			}
			whole = whole && pg.Flags&FlagContinued == 0
			pg.Sequence = n * step
			if err := w.WritePage(pg); err != nil {
				t.Fatal(err)
			}
		}
		got := drain(t, fresh(t, b.Bytes()))
		if step > 1 && !whole {
			continue // packets over two pages are lost
		}
		if len(got) != len(want) {
			t.Errorf("step %d: %d packets, want %d", step, len(got), len(want))
			continue
		}
		for i, p := range got {
			if p.PTS != want[i].PTS || !bytes.Equal(p.Data, want[i].Data) {
				t.Errorf("step %d: packet %d has time %d, want %d", step, i, p.PTS, want[i].PTS)
				break
			}
		}
	}
}

// TestLostPageTimes: the times after a gap do not go back to before it, also
// when the granule positions say so.
func TestLostPageTimes(t *testing.T) {
	p := newRawPages(t)
	p.page(FlagBOS, 1, 0, opusHead1())
	p.page(0, 1, 0, opusTags())
	pkt := []byte{0xf8, 1} // 20 ms
	p.page(0, 1, 2*960, pkt, pkt)
	p.seq[1] += 3
	p.page(0, 1, 3*960, pkt, pkt, pkt)
	p.page(0, 1, 6*960, pkt, pkt, pkt)
	if got := drain(t, fresh(t, p.buf.Bytes())); len(got) != 8 || got[2].PTS != 2*960 {
		t.Errorf("%d packets, the third with time %d", len(got), got[2].PTS)
	}
}
