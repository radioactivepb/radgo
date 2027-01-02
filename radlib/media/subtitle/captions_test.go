package subtitle_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/demux"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// The files have the same captions: h264.mkv and mpeg2.mkv were encoded by
// ffmpeg 6.1.1, which also reads the same words out of them, h265.mp4 has SEI
// messages put into libx265's pictures, dvd.vob has them in the headers of its
// groups of pictures as DVDs do, and c608.mov is ffmpeg's copy of an .scc
// file with other words.

// decodeCaptions reads the captions of the first track of a file that can
// have any.
func decodeCaptions(t testing.TB, name string) ([]subtitle.TextScreen, []subtitle.CaptionChannel) {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	file, err := demux.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	var d *subtitle.CaptionDecoder
	id := 0
	for _, tr := range file.Tracks() {
		if tr.Kind == media.KindVideo || tr.Codec == media.CodecCEA608 {
			if d, err = subtitle.NewCaptionDecoder(tr); err != nil {
				t.Fatal(err)
			}
			id = tr.ID
			break
		}
	}
	var out []subtitle.TextScreen
	for {
		p, err := file.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Track == id {
			screens, err := d.Decode(p)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, screens...)
		}
	}
	return append(out, d.Flush()...), d.Channels()
}

// of returns the words of the screens of a channel, "-" where it clears.
func of(screens []subtitle.TextScreen, ch subtitle.CaptionChannel) []string {
	var mine []subtitle.TextScreen
	for _, s := range screens {
		if s.Channel == ch {
			mine = append(mine, s)
		}
	}
	out := texts(mine)
	for i := range out {
		out[i] = strings.TrimSpace(out[i])
		if out[i] == "" {
			out[i] = "-"
		}
	}
	return out
}

func check(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\ngot  %q\nwant %q", what, got, want)
	}
}

func TestCaptionsInVideo(t *testing.T) {
	cc1 := []string{"Pop-on caption\nof two rows", "-", "rolling", "rolling up one", "rolling up one",
		"rolling up one\nrolling", "rolling up one\nrolling up two", "-"}
	cc3 := []string{"tercera", "tercera voz", "-"}
	service := []string{"Digital caption,\nsecond line ♪", "-", "at the top", "• bulletop", "-"}
	for _, name := range []string{"h264.mkv", "mpeg2.mkv", "h265.mp4", "dvd.vob"} {
		t.Run(name, func(t *testing.T) {
			screens, channels := decodeCaptions(t, name)
			check(t, "CC1", of(screens, subtitle.CC1), cc1)
			check(t, "CC3", of(screens, subtitle.CC3), cc3)
			want := []subtitle.CaptionChannel{subtitle.CC1, subtitle.CC3, subtitle.CaptionService(1)}
			if name == "dvd.vob" { // a DVD has the first kind only
				want = want[:2]
			} else {
				check(t, "service 1", of(screens, subtitle.CaptionService(1)), service)
			}
			if !slices.Equal(channels, want) {
				t.Errorf("channels %v, want %v", channels, want)
			}
			// The captions were put at these times, of which the
			// first word of a channel is the first to show.
			last := map[subtitle.CaptionChannel]time.Duration{}
			for _, s := range screens {
				if s.Start < last[s.Channel] {
					t.Errorf("%v: %v after %v", s.Channel, s.Start, last[s.Channel])
				}
				last[s.Channel] = s.Start
			}
			if at := screens[0].Start; at < 850*time.Millisecond || at > time.Second {
				t.Errorf("first screen at %v", at)
			}
		})
	}
}

func TestCaptionsPlace(t *testing.T) {
	screens, _ := decodeCaptions(t, "h264.mkv")
	var got []string
	for _, s := range screens {
		for _, c := range s.Cues {
			got = append(got, fmt.Sprintf("%v %d %.3f %.3f %s", s.Channel, c.Align, c.Position.X, c.Position.Y, c.Text[:4]))
			if c.Start != s.Start || c.End != s.Start+16*time.Second || len(c.Runs) == 0 {
				t.Errorf("cue %+v of screen at %v", c, s.Start)
			}
		}
	}
	for _, want := range []string{
		// Rows 14 and 15, from column 4: the bottom left.
		"CC1 1 0.200 0.900 Pop-",
		// A roll-up of two lines.
		"CC1 1 0.100 0.900 roll",
		// Row 2: the top.
		"CC3 7 0.100 0.153 terc",
		// Anchored at 90 % down and half across, by its lower middle,
		// and at 5 % by its top left corner.
		"Service 1 2 0.500 0.820 Digi",
		"Service 1 7 0.140 0.140 at t",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
}

func TestCaptionTrack(t *testing.T) {
	screens, channels := decodeCaptions(t, "c608.mov")
	check(t, "CC1", of(screens, subtitle.CC1), []string{
		"Hello there,\ngood bye now.", "-",
		"green italic|♪® èÁÄ áéíóúç÷Ññ", "-",
		"first", "first roll line", "first roll line", "first roll line\nsecond roll",
		"first roll line\nsecond roll line", "second roll line", "second roll line\nthird",
		"second roll line\nthird roll line", "-",
		"painted", "painted on", "-",
	})
	if !slices.Equal(channels, []subtitle.CaptionChannel{subtitle.CC1}) {
		t.Errorf("channels %v", channels)
	}
	// Green, then italics which keep it.
	c := screens[2].Cues[0]
	green := color.NRGBA{0, 255, 0, 255}
	var styles []string
	for _, r := range c.Runs {
		if r.Color == green {
			styles = append(styles, fmt.Sprintf("%s %v", strings.TrimSpace(r.Text), r.Italic))
		}
	}
	if got := strings.Join(styles, ", "); got != "green false, italic true" {
		t.Errorf("styles %q of %+v", got, c.Runs)
	}
}

// cdat makes the byte pairs of the first field, with their odd parity, as the
// samples of a c608 track: a control code is written as its two bytes, text as
// itself.
func cdat(pairs ...string) []byte {
	var body []byte
	for _, p := range pairs {
		for i := 0; i < len(p); i += 2 {
			b := []byte{p[i], 0}
			if i+1 < len(p) {
				b[1] = p[i+1]
			}
			body = append(body, odd(b[0]), odd(b[1]))
		}
	}
	return mp4Box("cdat", body)
}

func mp4Box(name string, body []byte) []byte {
	n := len(body) + 8
	return append(append([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, name...), body...)
}

// Control codes of the first channel.
const (
	rcl = "\x14\x20"
	bs  = "\x14\x21"
	der = "\x14\x24"
	rdc = "\x14\x29"
	edm = "\x14\x2c"
	enm = "\x14\x2e"
	eoc = "\x14\x2f"
)

func shown(t *testing.T, codec string, samples ...[]byte) (out []subtitle.TextScreen) {
	t.Helper()
	d, err := subtitle.NewCaptionDecoder(media.Track{Codec: codec, Timescale: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range samples {
		screens, err := d.Decode(media.Packet{PTS: int64(i) * 2000, DTS: int64(i) * 2000, Data: s})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, screens...)
	}
	return append(out, d.Flush()...)
}

func TestCaptionEditing(t *testing.T) {
	// A second channel, sent between the codes of the first; a backspace,
	// deleting to the end of a row, a tab, and a doubled code that counts
	// once.
	screens := shown(t, media.CodecCEA608,
		cdat(rcl, rcl, "\x14\x70", "abcdef", bs, bs, "XY", "\x1c\x20", "\x1c\x70", "two ", rcl, "Z", eoc, eoc),
		cdat(edm, enm, "\x1c\x2f"),
		cdat(rdc, "\x14\x60", "\x17\x22", "paint on ", bs, bs, bs, der),
	)
	// Of the two backspaces after "abcdef" and of the first two of the
	// three after "paint on " the second is a repeat.
	check(t, "CC1", of(screens, subtitle.CC1), []string{"abcdeXYZ", "-", "paint", "paint on", "paint o"})
	check(t, "CC2", of(screens, subtitle.CC2), []string{"two"})
}

// userData makes an MPEG picture whose byte pairs, of the first field, all
// have its time.
func userData(pairs ...string) []byte {
	var cc []byte
	for _, p := range pairs {
		for i := 0; i < len(p); i += 2 {
			b := []byte{p[i], 0}
			if i+1 < len(p) {
				b[1] = p[i+1]
			}
			cc = append(cc, 0xfc, odd(b[0]), odd(b[1]))
		}
	}
	return append([]byte{0, 0, 1, 0xb2, 'G', 'A', '9', '4', 3, 0x40 | byte(len(cc)/3), 0xff}, cc...)
}

// A preamble for a row that a roll-up's window does not fit under moves the
// window down; the carriage return after it once ended the program.
func TestCaptionRollUpAtTheTop(t *testing.T) {
	const ru4, first, cr = "\x14\x27", "\x11\x40", "\x14\x2d"
	screens := shown(t, media.CodecCEA608, cdat(ru4, first, cr), cdat("AB", cr, "CD "))
	check(t, "CC1", of(screens, subtitle.CC1), []string{"AB", "AB\nCD"})
}

// A channel gives one screen for a time, however often the pairs of that time
// change it: a packet of CEA-708 could otherwise ask for thousands of screens.
func TestCaptionsOfOneTime(t *testing.T) {
	// In 608, words that are shown and erased in the same picture are not
	// seen.
	screens := shown(t, media.CodecMPEG2,
		userData(rcl, "no", eoc, edm),
		userData(rcl, "gone", eoc, edm, rcl, "one", eoc),
	)
	check(t, "CC1", of(screens, subtitle.CC1), []string{"one"})

	// In 708, a window that is shown, hidden and shown again.
	block := []byte{0x98, 0x38, 0x46, 0x69, 0x71, 0x1f, 0x09, 'H', 'i', 0x8b, 0x01, 0x8b, 0x01}
	packet := append([]byte{0, 1<<5 | byte(len(block))}, block...)
	if len(packet)%2 != 0 {
		packet = append(packet, 0)
	}
	packet[0] = byte(len(packet) / 2)
	data := []byte{0, 0, 1, 0xb2, 'G', 'A', '9', '4', 3, 0x40 | byte(len(packet)/2), 0xff}
	for i := 0; i < len(packet); i += 2 {
		kind := byte(0xfe)
		if i == 0 {
			kind = 0xff
		}
		data = append(data, kind, packet[i], packet[i+1])
	}
	screens = shown(t, media.CodecMPEG2, data)
	check(t, "service 1", of(screens, subtitle.CaptionService(1)), []string{"Hi"})
	if len(screens) != 1 {
		t.Errorf("%d screens for one time", len(screens))
	}
}

func TestCaptionDistributionPacket(t *testing.T) {
	// A DTVCC packet of service 1: a window, text, and show it.
	block := []byte{0x98, 0x38, 0x46, 0x69, 0x71, 0x1f, 0x09, 'H', 'i', ' ', 0x10, 0x3f, 0x89, 0x01}
	packet := append([]byte{0, 1<<5 | byte(len(block))}, block...)
	if len(packet)%2 != 0 {
		packet = append(packet, 0)
	}
	packet[0] = byte(len(packet) / 2)
	cc := []byte{}
	for i := 0; i < len(packet); i += 2 {
		kind := byte(0xfe)
		if i == 0 {
			kind = 0xff
		}
		cc = append(cc, kind, packet[i], packet[i+1])
	}
	// A caption distribution packet with a time code and captions.
	cdp := []byte{0x96, 0x69, 0, 0x4f, 0xc3, 0, 1, 0x71, 0, 0, 0, 0, 0x72, 0xe0 | byte(len(cc)/3)}
	cdp = append(cdp, cc...)
	cdp = append(cdp, 0x74, 0, 1, 0)
	cdp[2] = byte(len(cdp))
	screens := shown(t, media.CodecCEA708, mp4Box("ccdp", cdp))
	check(t, "service 1", of(screens, subtitle.CaptionService(1)), []string{"Hi Ÿ"})
}

// After a jump the decoder starts again.
func TestCaptionSeek(t *testing.T) {
	d, err := subtitle.NewCaptionDecoder(media.Track{Codec: media.CodecCEA608, Timescale: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var got []subtitle.TextScreen
	for _, p := range []struct {
		at   int64
		data []byte
	}{
		{10000, cdat(rcl, "one", eoc)},
		{20000, cdat(rcl, "unseen")},
		{1000, cdat(rcl, "two", eoc)}, // what was half there is gone
	} {
		screens, err := d.Decode(media.Packet{PTS: p.at, DTS: p.at, Data: p.data})
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, screens...)
	}
	check(t, "CC1", of(got, subtitle.CC1), []string{"one", "two"})
}

func TestCaptionErrors(t *testing.T) {
	for _, tr := range []media.Track{{Codec: media.CodecVP9, Timescale: 1}, {Codec: media.CodecText, Timescale: 1}} {
		if _, err := subtitle.NewCaptionDecoder(tr); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("%s: %v", tr.Codec, err)
		}
	}
	if _, err := subtitle.NewCaptionDecoder(media.Track{Codec: media.CodecH264}); !errors.Is(err, subtitle.ErrFormat) {
		t.Errorf("no time base: %v", err)
	}
	d, err := subtitle.NewCaptionDecoder(media.Track{Codec: media.CodecCEA608, Timescale: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{{1}, {0, 0, 0, 7, 'c', 'd', 'a', 't'}, {0xff, 0xff, 0xff, 0xff, 'c', 'd', 'a', 't'}} {
		if _, err := d.Decode(media.Packet{Data: bad}); !errors.Is(err, subtitle.ErrFormat) {
			t.Errorf("%x: %v", bad, err)
		}
	}
	for ch, want := range map[subtitle.CaptionChannel]string{0: "none", subtitle.CC2: "CC2", subtitle.CaptionService(63): "Service 63"} {
		if got := ch.String(); got != want {
			t.Errorf("%d: %q", ch, got)
		}
	}
}

// fuzzCodecs are the tracks that FuzzCaptions reads its input as.
var fuzzCodecs = []string{media.CodecCEA608, media.CodecCEA708, media.CodecMPEG2, media.CodecH264, media.CodecH265}

func FuzzCaptions(f *testing.F) {
	f.Add(uint8(0), cdat(rcl, "\x14\x70", "abc", eoc), cdat(edm))
	f.Add(uint8(1), mp4Box("ccdp", []byte{0x96, 0x69, 9, 0x4f, 0x43, 0, 1, 0x72, 0xe2, 0xff, 0x02, 0x21, 0xfe, 0x98, 0x38}), []byte{})
	f.Add(uint8(2), []byte("\x00\x00\x01\xb2GA94\x03\x42\xff\xfc\x94\x2c\xff\x03\x22\xfe\x98\x38"), []byte("\x00\x00\x01\xb2CC\x01\xf8\x82\xff\x94\x2c"))
	f.Add(uint8(3), []byte("\x00\x00\x00\x16\x06\x04\x11\xb5\x00\x31GA94\x03\x41\xff\xfc\x94\x2c\xff\x80"), []byte{0, 0, 1, 6, 4, 0xff, 0xff})
	f.Add(uint8(4), []byte("\x00\x00\x00\x17\x4e\x01\x04\x11\xb5\x00\x31GA94\x03\x41\xff\xfd\x15\x29\xff\x80"), []byte{})
	f.Add(uint8(0), cdat("\x14\x27", "\x11\x40", "\x14\x2d"), cdat("ab ", "\x14\x2d"))
	f.Fuzz(func(t *testing.T, codec uint8, a, b []byte) {
		d, err := subtitle.NewCaptionDecoder(media.Track{Codec: fuzzCodecs[int(codec)%len(fuzzCodecs)], Timescale: 1000, Width: 640, Height: 480})
		if err != nil {
			t.Fatal(err)
		}
		var screens []subtitle.TextScreen
		for i, data := range [][]byte{a, b, a} {
			s, _ := d.Decode(media.Packet{PTS: int64(i) * 700, DTS: int64(i) * 700, Data: data})
			screens = append(screens, s...)
		}
		for _, s := range append(screens, d.Flush()...) {
			checkScreen(t, s)
		}
	})
}

func checkScreen(t *testing.T, s subtitle.TextScreen) {
	if len(s.Cues) > 40 {
		t.Fatalf("%d cues", len(s.Cues))
	}
	for _, c := range s.Cues {
		var runs strings.Builder
		for _, r := range c.Runs {
			runs.WriteString(r.Text)
		}
		if c.Runs != nil && runs.String() != c.Text {
			t.Fatalf("runs %q of text %q", runs.String(), c.Text)
		}
		if len(c.Text) > 4096 || c.Position == nil || c.Position.X < 0 || c.Position.X > 1 ||
			c.Position.Y < 0 || c.Position.Y > 1 || c.Align < subtitle.BottomLeft || c.Align > subtitle.TopRight {
			t.Fatalf("cue %+v", c)
		}
	}
}

// The input of FuzzTeletext is the lines of PES packets, whose addresses it
// leaves mostly whole so that they are taken.
func FuzzTeletext(f *testing.F) {
	for _, p := range teletextSample() {
		f.Add(uint8(0), p[1:])
	}
	f.Add(uint8(3), pesData(header{magazine: 8, page: 0x88, subtitle: true, national: 5}.line(), packet28(8, 28, 10<<3|5), row(8, 1, box+"`ab")))
	f.Fuzz(func(t *testing.T, language uint8, data []byte) {
		d, err := subtitle.NewTeletextDecoder(media.Track{Codec: media.CodecTeletext, Timescale: 90000,
			Language: []string{"eng", "rus", "gre", "heb", "pol"}[int(language)%5], CodecPrivate: []byte{2<<3 | 0, 0x88}})
		if err != nil {
			t.Fatal(err)
		}
		head := header{magazine: 8, page: 0x88, subtitle: true, erase: language&8 != 0, national: int(language >> 4 & 7)}
		for _, in := range [][]byte{pesData(head.line()), append([]byte{0x10}, data...), append(pesData(head.line()), data...)} {
			screens, _ := d.Decode(media.Packet{Data: in})
			for _, s := range screens {
				checkScreen(t, s)
			}
		}
	})
}

// Captions of another encoder: the Rust crate cea708-types 0.4.1 (MIT) wrote
// the caption bytes of each frame, each behind its length. It was told to
// show, hide, toggle and delete a window, to print every character that it
// knows, and to use two further services, a colored pen and a reset.
func TestCaptionsOfAnotherEncoder(t *testing.T) {
	b, err := os.ReadFile("testdata/cea708-types.bin")
	if err != nil {
		t.Fatal(err)
	}
	d, err := subtitle.NewCaptionDecoder(media.Track{Kind: media.KindVideo, Codec: media.CodecMPEG2, Timescale: 90000, Width: 1920, Height: 1080})
	if err != nil {
		t.Fatal(err)
	}
	var screens []subtitle.TextScreen
	for frame := 0; len(b) >= 2; frame++ {
		n := int(binary.BigEndian.Uint16(b))
		data := append([]byte("\x00\x00\x01\xb2GA94\x03"), b[2:2+n]...)
		b = b[2+n:]
		s, err := d.Decode(media.Packet{PTS: int64(frame) * 3003, DTS: int64(frame) * 3003, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		screens = append(screens, s...)
	}
	screens = append(screens, d.Flush()...)
	check(t, "service 1", of(screens, subtitle.CaptionService(1))[:5], []string{
		"Independent encoder\nsecond row", "-", "Independent encoder\nsecond row", "-",
		"!\"#$%&'()*+,-./0123456789:;<=>?\n@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_\n`abcdefghij",
	})
	// The whole table of characters is on the last screen before it goes.
	// ® and Ð are Latin-1's, where that encoder writes their look-alikes.
	one := of(screens, subtitle.CaptionService(1))
	all := one[len(one)-2]
	for _, want := range []string{"ÂÃÄÅÆÇÈÉÊËÌÍÎÏÑÒÓÔÕÖ×ØÙÚÛÜÝÞßàáâ", "ÿÐŒœ", "ŠšŸ‘’“”…™⅛⅜⅝⅞®█♪", "¬\u00ad¯°±²³"} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in %q", want, all)
		}
	}
	check(t, "service 2", of(screens, subtitle.CaptionService(2)), []string{"service two"})
	check(t, "service 9", of(screens, subtitle.CaptionService(9)), []string{"service nine"})
	check(t, "service 3", of(screens, subtitle.CaptionService(3)), []string{"red on blue", "Red on blue", "-"})
}

// service1 puts service blocks of CEA-708's service 1 into the user data of a
// picture, a DTVCC packet for each.
func service1(blocks ...[]byte) []byte {
	var pairs []byte
	for _, block := range blocks {
		packet := append([]byte{0, 1<<5 | byte(len(block))}, block...)
		if len(packet)%2 != 0 {
			packet = append(packet, 0)
		}
		packet[0] = byte(len(packet) / 2)
		for i := 0; i < len(packet); i += 2 {
			kind := byte(0xfe)
			if i == 0 {
				kind = 0xff
			}
			pairs = append(pairs, kind, packet[i], packet[i+1])
		}
	}
	return append([]byte{0, 0, 1, 0xb2, 'G', 'A', '9', '4', 3, 0x40 | byte(len(pairs)/3), 0xff}, pairs...)
}

// Encoders send a window's definition again and again. That neither hides a
// window that was shown after it was defined nor takes its justification, but
// another definition does.
func TestCaptionWindowDefinedAgain(t *testing.T) {
	define := []byte{0x98, 0x18, 0x46, 0x69, 0x71, 0x1f, 0x09} // not visible, style 1
	again := slices.Concat(define, []byte(" more "))
	moved := slices.Concat([]byte{0x98, 0x18, 0x40, 0x69, 0x71, 0x1f, 0x09}, []byte("x"))
	screens := shown(t, media.CodecMPEG2,
		service1(slices.Concat(define, []byte{0x97, 0, 0, 2, 0}, []byte("  Hi"), []byte{0x89, 0x01})),
		service1(again),
		service1(moved),
	)
	// Left justified text would keep its indent. The last definition is
	// another one, and hides the window.
	check(t, "service 1", of(screens, subtitle.CaptionService(1)), []string{"Hi", "Hi more", "-"})
	if strings.HasPrefix(screens[1].Cues[0].Text, "\u00a0") {
		t.Errorf("the text is no longer centred: %q", screens[1].Cues[0].Text)
	}
}

// A hidden window shows again when it is defined as a visible one, though the
// definition is the one it had.
func TestCaptionWindowDefinedVisible(t *testing.T) {
	define := []byte{0x98, 0x38, 0x46, 0x69, 0x71, 0x1f, 0x09}
	screens := shown(t, media.CodecMPEG2,
		service1(slices.Concat(define, []byte("Hi\x03"))),
		service1([]byte{0x8a, 0x01}),
		service1(define),
	)
	check(t, "service 1", of(screens, subtitle.CaptionService(1)), []string{"Hi", "-", "Hi"})
}
