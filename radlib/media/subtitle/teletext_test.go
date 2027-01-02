package subtitle_test

import (
	"bytes"
	"image/color"
	"io"
	"math/bits"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mpegts"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// The encoder of teletext that the tests make their streams with, from
// ETSI EN 300 706.

func ham84(d int) byte {
	b := func(i int) int { return d >> i & 1 }
	d1, d2, d3, d4 := b(0), b(1), b(2), b(3)
	p1 := 1 ^ d1 ^ d3 ^ d4
	p2 := 1 ^ d1 ^ d2 ^ d4
	p3 := 1 ^ d1 ^ d2 ^ d3
	p4 := 1 ^ p1 ^ d1 ^ p2 ^ d2 ^ p3 ^ d3 ^ d4
	return byte(p1 | d1<<1 | p2<<2 | d2<<3 | p3<<4 | d3<<5 | p4<<6 | d4<<7)
}

// ham24 codes 18 bits of data: the protection bits are at the positions that
// are powers of two, and in the last one.
func ham24(data int) []byte {
	var v uint32
	n := 0
	for pos := 1; pos <= 23; pos++ {
		if pos&(pos-1) != 0 {
			v |= uint32(data>>n&1) << (pos - 1)
			n++
		}
	}
	for p := 1; p <= 16; p <<= 1 {
		parity := 1
		for pos := 1; pos <= 23; pos++ {
			if pos&p != 0 && pos != p {
				parity ^= int(v >> (pos - 1) & 1)
			}
		}
		v |= uint32(parity) << (p - 1)
	}
	if bits.OnesCount32(v)%2 == 0 {
		v |= 1 << 23
	}
	return []byte{byte(v), byte(v >> 8), byte(v >> 16)}
}

func odd(c byte) byte {
	if bits.OnesCount8(c)%2 == 0 {
		return c | 0x80
	}
	return c
}

// line is one teletext packet of 42 bytes: magazine, packet number, data.
func line(magazine, y int, data []byte) []byte {
	return append([]byte{ham84(magazine&7 | (y&1)<<3), ham84(y >> 1)}, data...)
}

type header struct {
	magazine, page                   int // page as 0x88
	erase, subtitle, newsflash, stop bool
	serial                           bool
	national                         int // C12 to C14
}

func (h header) line() []byte {
	flag := func(v bool, n int) int {
		if v {
			return n
		}
		return 0
	}
	d := []byte{
		ham84(h.page & 15), ham84(h.page >> 4),
		ham84(0), ham84(flag(h.erase, 8)),
		ham84(0), ham84(flag(h.newsflash, 4) | flag(h.subtitle, 8)),
		ham84(flag(h.stop, 8)),
		ham84(flag(h.serial, 1) | (h.national>>2&1)<<1 | (h.national>>1&1)<<2 | (h.national&1)<<3),
	}
	for range 32 {
		d = append(d, odd(' '))
	}
	return line(h.magazine, 0, d)
}

// row is a display row: text, padded with spaces, with odd parity.
func row(magazine, y int, text string) []byte {
	d := make([]byte, 40)
	for i := range d {
		c := byte(' ')
		if i < len(text) {
			c = text[i]
		}
		d[i] = odd(c)
	}
	return line(magazine, y, d)
}

// triplet is one of packet 26: address, mode and data.
func triplet(address, mode, data int) int { return address | mode<<6 | data<<11 }

func packet26(magazine, designation int, triplets ...int) []byte {
	d := []byte{ham84(designation)}
	for i := range 13 {
		t := triplet(63, 0x1f, 0) // termination
		if i < len(triplets) {
			t = triplets[i]
		}
		d = append(d, ham24(t)...)
	}
	return line(magazine, 26, d)
}

func packet28(magazine, y, set int) []byte {
	d := append([]byte{ham84(0)}, ham24(set<<7)...)
	for range 12 {
		d = append(d, ham24(0)...)
	}
	return line(magazine, y, d)
}

// pesData is the data of a PES packet of EBU teletext.
func pesData(lines ...[]byte) []byte {
	out := []byte{0x10}
	for _, l := range lines {
		out = append(out, 0x03, 0x2c, 0xe5, 0xe4)
		for _, c := range l {
			out = append(out, bits.Reverse8(c))
		}
	}
	return out
}

const (
	box    = "\x0b\x0b"
	unbox  = "\x0a\x0a"
	double = "\x0d"
)

func crc32MPEG(b []byte) uint32 {
	c := ^uint32(0)
	for _, v := range b {
		c ^= uint32(v) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
	}
	return c
}

func section(table byte, id int, body []byte) []byte {
	n := len(body) + 9
	s := append([]byte{table, 0xb0 | byte(n>>8), byte(n), byte(id >> 8), byte(id), 0xc1, 0, 0}, body...)
	c := crc32MPEG(s)
	return append(s, byte(c>>24), byte(c>>16), byte(c>>8), byte(c))
}

type tsWriter struct {
	buf bytes.Buffer
	cc  map[int]int
}

// write puts a section or a PES packet into transport packets.
func (w *tsWriter) write(pid int, data []byte) {
	if w.cc == nil {
		w.cc = map[int]int{}
	}
	start := 0x40
	for len(data) > 0 {
		p := []byte{0x47, byte(start | pid>>8), byte(pid), byte(0x10 | w.cc[pid]&15)}
		w.cc[pid]++
		start = 0
		n := min(len(data), 184)
		if n < 184 {
			p[3] |= 0x20
			pad := 184 - n
			p = append(p, byte(pad-1))
			if pad > 1 {
				p = append(p, 0)
				p = append(p, bytes.Repeat([]byte{0xff}, pad-2)...)
			}
		}
		p = append(p, data[:n]...)
		data = data[n:]
		w.buf.Write(p)
	}
}

func pes(pts int, data []byte) []byte {
	// A PES header of 45 bytes, padded, as EN 300 472 has it.
	header := []byte{
		byte(0x21 | pts>>29&0x0e), byte(pts >> 22), byte(1 | pts>>14&0xfe), byte(pts >> 7), byte(1 | pts<<1),
	}
	header = append(header, bytes.Repeat([]byte{0xff}, 0x24-5)...)
	// The packet ends where a transport packet does.
	for (6+3+0x24+len(data))%184 != 0 {
		data = append(data, 0xff, 0x2c)
		data = append(data, bytes.Repeat([]byte{0xff}, 44)...)
	}
	n := 3 + len(header) + len(data)
	out := []byte{0, 0, 1, 0xbd, byte(n >> 8), byte(n), 0x84, 0x80, 0x24}
	return append(append(out, header...), data...)
}

// teletextStream is a transport stream of one teletext stream on PID 0x100,
// with the subtitle pages that pages names, each as language, type, magazine
// and number. The PES packets are a second apart from the start at 1 s.
func teletextStream(pages []byte, packets ...[]byte) []byte {
	var w tsWriter
	pat := section(0, 1, []byte{0, 1, 0xe0 | 0x0f, 0xff})
	descriptor := append([]byte{0x56, byte(len(pages))}, pages...)
	es := append([]byte{0x06, 0xe1, 0x00, 0xf0, byte(len(descriptor))}, descriptor...)
	pmt := section(2, 1, append([]byte{0xe1, 0x00, 0xf0, 0x00}, es...))
	w.write(0, append([]byte{0}, pat...))
	w.write(0x0fff, append([]byte{0}, pmt...))
	for i, p := range packets {
		w.write(0x100, pes(90000*(i+1), p))
	}
	return w.buf.Bytes()
}

// english888 is one subtitle page entry: English, subtitles, page 888.
var english888 = []byte{'e', 'n', 'g', 2<<3 | 0, 0x88}

func teletextSample() [][]byte {
	sub := header{magazine: 8, page: 0x88, erase: true, subtitle: true}
	other := header{magazine: 8, page: 0x00}
	return [][]byte{
		// Two lines of double height, centred, in two colours.
		pesData(sub.line(),
			row(8, 20, "          "+double+"\x03"+box+"Hello there,"+unbox),
			row(8, 22, "        "+double+"\x07"+box+"good\x01bye now."+unbox),
			other.line()),
		// The national characters of English, and text outside a box.
		pesData(sub.line(), row(8, 22, "not seen"+box+"# \x5b \x5d \x60 \x7b \x7e"+unbox+"nor this"), other.line()),
		// Characters from packet 26: é, Ł, ♪ and @.
		pesData(sub.line(),
			packet26(8, 0,
				triplet(62, 0x04, 0),     // row 22
				triplet(12, 0x12, 'e'),   // acute
				triplet(13, 0x0f, 0x68),  // Ł
				triplet(14, 0x0f, 0x55),  // ♪
				triplet(15, 0x10, 0x2a)), // @
			row(8, 22, "     "+box+"Caf  e   here"+unbox),
			other.line()),
		// The page is cleared.
		pesData(sub.line(), other.line()),
	}
}

func decodeTeletext(t *testing.T, stream []byte, codecPage int) []subtitle.TextScreen {
	t.Helper()
	r, err := mpegts.NewReader(bytes.NewReader(stream))
	if err != nil {
		t.Fatal(err)
	}
	tracks := r.Tracks()
	if len(tracks) <= codecPage || tracks[codecPage].Codec != media.CodecTeletext || tracks[codecPage].Kind != media.KindSubtitle {
		t.Fatalf("tracks %+v", tracks)
	}
	d, err := subtitle.NewTeletextDecoder(tracks[codecPage])
	if err != nil {
		t.Fatal(err)
	}
	var out []subtitle.TextScreen
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Track != tracks[codecPage].ID {
			continue
		}
		screens, err := d.Decode(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, screens...)
	}
}

func texts(screens []subtitle.TextScreen) []string {
	var out []string
	for _, s := range screens {
		var parts []string
		for _, c := range s.Cues {
			parts = append(parts, strings.ReplaceAll(c.Text, "\u00a0", " "))
		}
		out = append(out, strings.Join(parts, "|"))
	}
	return out
}

func TestTeletext(t *testing.T) {
	stream := teletextStream(english888, teletextSample()...)
	screens := decodeTeletext(t, stream, 0)
	want := []string{"Hello there,\ngood bye now.", "£ ← → — ¼ ÷", "Caf  éŁ♪@here", ""}
	if got := texts(screens); strings.Join(got, "/") != strings.Join(want, "/") {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i, s := range screens {
		if at := time.Duration(i) * time.Second; s.Start != at || s.Channel != 0 {
			t.Errorf("screen %d at %v, want %v", i, s.Start, at)
		}
	}
	c := screens[0].Cues[0]
	// Centred text at the foot of the picture.
	if c.Align != subtitle.Bottom || c.Position == nil || c.Position.X != 0.5 || c.Position.Y < 0.85 || c.End != 16*time.Second {
		t.Errorf("cue %+v %+v", c, c.Position)
	}
	var colored []string
	for _, r := range c.Runs {
		switch r.Color {
		case color.NRGBA{255, 255, 0, 255}:
			colored = append(colored, "yellow "+strings.TrimSpace(r.Text))
		case color.NRGBA{255, 0, 0, 255}:
			colored = append(colored, "red "+strings.TrimSpace(r.Text))
		}
	}
	if got := strings.Join(colored, ", "); got != "yellow Hello there,, red bye now." {
		t.Errorf("colours %q in %+v", got, c.Runs)
	}
}

// Other alphabets are chosen by the page's language, or by packet 28.
func TestTeletextAlphabets(t *testing.T) {
	sub := header{magazine: 1, page: 0x01, erase: true, subtitle: true}
	page := func(set int, text string) []byte {
		lines := [][]byte{sub.line()}
		if set >= 0 {
			lines = append(lines, packet28(1, 28, set))
		}
		return pesData(append(lines, row(1, 22, box+text+unbox))...)
	}
	for _, c := range []struct {
		language string
		set      int
		national int
		text     string
		want     string
	}{
		{"rus", -1, 4, "pRIWET", "пРИВЕТ"},
		{"ukr", -1, 0, "&o", "їо"},
		{"gre", -1, 7, "abc", "αβγ"},
		{"pol", -1, 0, "#$@[", "#ńąŻ"},
		{"fre", -1, 4, "#`{", "éèâ"},
		{"ger", -1, 1, "{|}~", "äöüß"},
		{"tur", -1, 6, "#", "₺"},
		{"heb", -1, 5, "`ab 12", "12 גבא"},
		{"", 4<<3 | 4, 0, "ab", "аб"},
		{"", 0<<3 | 2, 0, "{|", "äö"},
		// Arabic comes as it is seen, from left to right. The tail of a wide
		// letter is dropped, and lam with alef is two letters again.
		{"ara", -1, 7, "{~S", "سلام"},
		{"", 8<<3 | 7, 0, "){~S( 25", "25 (سلام)"},
		{"per", -1, 7, "&Sf\\", "جنس"},
		{"ara", -1, 0, "ab #", "ab £"},
		{"ara", -1, 4, "#", "é"},
	} {
		sub.national = c.national
		stream := teletextStream(append([]byte(c.language + "   ")[:3], 2<<3|1, 0x01), page(c.set, c.text))
		got := texts(decodeTeletext(t, stream, 0))
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%s set %d: %q, want %q", c.language, c.set, got, c.want)
		}
	}
}

// Arabic's supplementary set has the digits and letters of Persian.
func TestTeletextArabicSupplement(t *testing.T) {
	sub := header{magazine: 1, page: 0x01, erase: true, subtitle: true, national: 7}
	stream := teletextStream([]byte{'a', 'r', 'a', 2<<3 | 1, 0x01}, pesData(sub.line(),
		packet26(1, 0,
			triplet(62, 0x04, 0),
			triplet(10, 0x0f, 0x32),  // ٢
			triplet(11, 0x0f, 0x35),  // ٥
			triplet(13, 0x0f, 0x2b)), // پ
		row(1, 22, "     "+box+"           "+unbox)))
	got := texts(decodeTeletext(t, stream, 0))
	if len(got) != 1 || got[0] != "پ ٢٥" {
		t.Errorf("got %q", got)
	}
}

// A stream can have several pages, each a track, and magazines that are sent
// at the same time.
func TestTeletextPages(t *testing.T) {
	pages := append(append([]byte{}, english888...), 'f', 'r', 'e', 5<<3|1, 0x50, 'g', 'e', 'r', 1<<3|1, 0x00)
	eight := header{magazine: 8, page: 0x88, erase: true, subtitle: true}
	one := header{magazine: 1, page: 0x50, erase: true, subtitle: true}
	stream := teletextStream(pages,
		pesData(eight.line(), one.line(),
			row(8, 20, box+"english"+unbox), row(1, 20, box+"francais"+unbox),
			row(1, 22, box+"suite"+unbox), row(8, 22, box+"more"+unbox)),
	)
	r, err := mpegts.NewReader(bytes.NewReader(stream))
	if err != nil {
		t.Fatal(err)
	}
	tr := r.Tracks()
	if len(tr) != 2 || tr[0].Language != "eng" || tr[1].Language != "fre" || tr[0].ID == tr[1].ID {
		t.Fatalf("tracks %+v", tr)
	}
	for i, want := range []string{"english|more", "francais|suite"} {
		got := texts(decodeTeletext(t, stream, i))
		if len(got) != 1 || got[0] != want {
			t.Errorf("track %d: %q, want %q", i, got, want)
		}
	}
	d, err := subtitle.NewTeletextDecoder(tr[1])
	if err != nil || d.Page() != 150 {
		t.Errorf("page %d, %v", d.Page(), err)
	}
}

// Without a page in the descriptor the first subtitle page is read, and single
// wrong bits in the addresses are put right.
func TestTeletextDamage(t *testing.T) {
	sub := header{magazine: 8, page: 0x88, erase: true, subtitle: true}
	head := sub.line()
	head[0] ^= 0x04
	head[3] ^= 0x80
	d, err := subtitle.NewTeletextDecoder(media.Track{Codec: media.CodecTeletext, Timescale: 90000})
	if err != nil {
		t.Fatal(err)
	}
	screens, err := d.Decode(media.Packet{PTS: 9000, Data: pesData(head, row(8, 22, box+"found"+unbox))})
	if err != nil || len(screens) != 1 || texts(screens)[0] != "found" || d.Page() != 888 {
		t.Fatalf("%v %q page %d", err, texts(screens), d.Page())
	}
	// The same page again is not a new screen.
	screens, _ = d.Decode(media.Packet{PTS: 18000, Data: pesData(sub.line(), row(8, 22, box+"found"+unbox))})
	if len(screens) != 0 {
		t.Errorf("repeated: %q", texts(screens))
	}
	for _, bad := range [][]byte{nil, {0x99}, pesData()[:1], {0x10, 0x03}, {0x10, 0x03, 0x2c, 1}} {
		d.Decode(media.Packet{Data: bad})
	}
}
