package ogg

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media"
)

// contPacket returns packet i of n bytes: an Opus CELT 20 ms TOC byte
// followed by a pattern that differs per packet, so a dropped or
// misplaced fragment changes the bytes read back.
func contPacket(i, n int) []byte {
	p := make([]byte, n)
	for j := range p {
		p[j] = byte(j*7 + i*13 + j>>8)
	}
	if n > 0 {
		p[0] = 0xfc
	}
	return p
}

// contTrack is one track of a contFile: its packet sizes.
type contTrack []int

// contFile writes Opus tracks with the given packet sizes, interleaving
// one packet of each track in turn, and fixed serials so the output is
// deterministic. Packet k of a track has PTS k*960 and granule
// (k+1)*960.
func contFile(t *testing.T, pageSize int, tracks ...contTrack) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.PageSize = pageSize
	for i := range tracks {
		if _, err := w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 2}); err != nil {
			t.Fatal(err)
		}
		w.streams[i].serial = uint32(0x1000 + i)
	}
	for k := 0; ; k++ {
		more := false
		for i, sizes := range tracks {
			if k >= len(sizes) {
				continue
			}
			more = true
			p := media.Packet{Track: i + 1, PTS: int64(k) * 960, Data: contPacket(k, sizes[k])}
			if err := w.WritePacket(p); err != nil {
				t.Fatal(err)
			}
		}
		if !more {
			break
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// checkPages checks the page structure of every stream in b against RFC
// 3533: a page continues a packet exactly when the stream's previous
// page ended mid-packet, a page on which no packet ends has granule -1,
// otherwise the granule is that of the last packet ending on it (k+1)*960
// counting data packets after the two Opus headers, sequence numbers
// count up from 0, and the first page is BOS and the last EOS.
func checkPages(t *testing.T, b []byte) {
	t.Helper()
	type state struct {
		open    bool // previous page ended mid-packet
		seq     uint32
		packets int // packets completed so far, headers included
		eos     bool
	}
	st := map[uint32]*state{}
	pr := NewPageReader(bytes.NewReader(b))
	pr.Strict = true
	for n := 0; ; n++ {
		pg, err := pr.ReadPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		s := st[pg.Serial]
		if s == nil {
			if pg.Flags&FlagBOS == 0 {
				t.Fatalf("page %d: first page of serial %#x lacks BOS", n, pg.Serial)
			}
			s = &state{}
			st[pg.Serial] = s
		} else if pg.Flags&FlagBOS != 0 {
			t.Fatalf("page %d: BOS on a later page of serial %#x", n, pg.Serial)
		}
		if s.eos {
			t.Fatalf("page %d: page after EOS on serial %#x", n, pg.Serial)
		}
		if pg.Sequence != s.seq {
			t.Fatalf("page %d: sequence %d, want %d", n, pg.Sequence, s.seq)
		}
		s.seq++
		if got := pg.Flags&FlagContinued != 0; got != s.open {
			t.Fatalf("page %d (serial %#x seq %d): continued flag %v, want %v", n, pg.Serial, pg.Sequence, got, s.open)
		}
		ends := 0
		for _, l := range pg.Segments {
			if l < 255 {
				ends++
			}
		}
		s.packets += ends
		if len(pg.Segments) > 0 {
			s.open = pg.Segments[len(pg.Segments)-1] == 255
		}
		want := int64(-1)
		switch {
		case ends == 0:
		case s.packets <= 2:
			want = 0 // header pages
		default:
			want = int64(s.packets-2) * 960
		}
		if len(pg.Segments) == 0 { // empty EOS page
			want = pg.Granule
		}
		if pg.Granule != want {
			t.Fatalf("page %d (serial %#x seq %d, %d packet ends): granule %d, want %d", n, pg.Serial, pg.Sequence, ends, pg.Granule, want)
		}
		s.eos = pg.Flags&FlagEOS != 0
	}
	for serial, s := range st {
		if !s.eos {
			t.Errorf("serial %#x has no EOS page", serial)
		}
		if s.open {
			t.Errorf("serial %#x ends mid-packet", serial)
		}
	}
}

// checkPackets reads b back and checks every track's packets.
func checkPackets(t *testing.T, b []byte, tracks ...contTrack) {
	t.Helper()
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r.MaxPacket = 32 << 20
	got := make([][]media.Packet, len(tracks))
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Track < 1 || p.Track > len(tracks) {
			t.Fatalf("packet of unknown track %d", p.Track)
		}
		got[p.Track-1] = append(got[p.Track-1], p)
	}
	for i, sizes := range tracks {
		var lens []int
		for _, p := range got[i] {
			lens = append(lens, len(p.Data))
		}
		if len(lens) != len(sizes) {
			t.Fatalf("track %d: read back %d packets %v, wrote %d %v", i+1, len(lens), short(lens), len(sizes), short(sizes))
		}
		for k, p := range got[i] {
			if !bytes.Equal(p.Data, contPacket(k, sizes[k])) {
				t.Fatalf("track %d packet %d: %d bytes read back differ from the %d written", i+1, k, len(p.Data), sizes[k])
			}
		}
	}
}

func short(s []int) []int {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// TestWriterContinuedAcrossFlush: a packet split over pages whose tail
// page is written by a later flush (the next WritePacket or Close) must
// still mark that tail page as continued. Before the fix the Writer
// kept the continued state only within one flush call, so a 255*255+100
// byte packet read back as its last 100 bytes.
func TestWriterContinuedAcrossFlush(t *testing.T) {
	const seg = 255
	cases := []struct {
		name     string
		pageSize int
		tracks   []contTrack
	}{
		{"one packet 255*255+100", 0, []contTrack{{seg*seg + 100}}},
		{"one packet 70000", 0, []contTrack{{70000}}},
		{"one packet 8 MiB", 0, []contTrack{{8 << 20}}},
		{"one packet 255*255", 0, []contTrack{{seg * seg}}},         // 255 full segments, then a 0
		{"one packet 255*254", 0, []contTrack{{seg * 254}}},         // exactly 255 segments
		{"one packet 255*255-1", 0, []contTrack{{seg*seg - 1}}},     // exactly 255 segments
		{"one packet 255*255+1", 0, []contTrack{{seg*seg + 1}}},     // 256 segments
		{"one packet 2*255*255", 0, []contTrack{{2 * seg * seg}}},   // two full pages and a 0
		{"one packet 2*255*255+7", 0, []contTrack{{2*seg*seg + 7}}}, // tail of 1 segment
		{"tail then small", 0, []contTrack{{seg*seg + 100, 50, 3}}},
		{"small then split then small", 0, []contTrack{{100, seg*seg + 100, 50, 70000, 3}}},
		{"two splits in a row", 0, []contTrack{{seg*seg + 100, seg*seg + 100}}},
		{"boundary sizes in a row", 0, []contTrack{{seg * seg, seg * 254, seg*seg - 1, seg*seg + 1, 1, 254, 255, 256}}},
		{"page size 1", 1, []contTrack{{seg*seg + 100, 50, 70000}}},
		{"page size 1 MiB", 1 << 20, []contTrack{{seg*seg + 100, 50, 70000, 3}}},
		{"page size 100000", 100000, []contTrack{{seg*seg + 100, 50, 70000, 3}}},
		{"two tracks", 0, []contTrack{{seg*seg + 100, 50, 70000}, {70000, seg*seg + 100, 9}}},
		{"two tracks, one small", 0, []contTrack{{10, 20, 30}, {seg*seg + 100, seg * seg}}},
		{"three tracks", 0, []contTrack{{seg*seg + 1}, {8 << 20}, {seg * 254, 1}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if testing.Short() && c.name == "three tracks" {
				t.Skip("large")
			}
			b := contFile(t, c.pageSize, c.tracks...)
			checkPages(t, b)
			checkPackets(t, b, c.tracks...)
		})
	}
}

// TestWriterLayoutUnchanged pins the Writer's output for streams that
// never leave a split packet's tail for a later flush, so the
// continued-flag fix changes nothing else. The hashes were made by main
// at be2c04a; update them only for an intended layout change.
func TestWriterLayoutUnchanged(t *testing.T) {
	small := contTrack{}
	for i := 0; i < 400; i++ {
		small = append(small, 1+i*37%700)
	}
	cases := []struct {
		name     string
		pageSize int
		tracks   []contTrack
		sum      string
	}{
		{"headers only", 0, []contTrack{{}}, "369bebe387a2b6d53faf6aaeae86020d71acb79b34625e0983b765dd70f02588"},
		{"small packets", 0, []contTrack{small}, "6e988e4ed379955ec15b66632808e922270c908284f3ba4167d42d901538779d"},
		{"small packets, page size 1", 1, []contTrack{small}, "f2ba79bddf1a4cd0995cd05a8dddd0323db5a6379af8b0bc2a26ef219dec9b3b"},
		{"split within one flush, page size 1", 1, []contTrack{{70000, 5, 8 << 20, 3}}, "d69577cbe377d9b5716d3c632afb6b125823181fe28d0ba147920cd3277b4479"},
		{"two tracks", 0, []contTrack{small, small[:100]}, "bce84166ef1ec82121d5b016475ab9ec2ecf9bca4f39183e76009336f362c654"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := contFile(t, c.pageSize, c.tracks...)
			checkPages(t, b)
			sum := sha256.Sum256(b)
			if got := hex.EncodeToString(sum[:]); got != c.sum {
				t.Errorf("sha256 %s, want %s", got, c.sum)
			}
		})
	}
}
