package keys

import (
	"reflect"
	"strings"
	"testing"
)

func decodeAll(d *Decoder, chunks ...[]byte) []Input {
	var out []Input
	emit := func(in Input) { out = append(out, in) }
	for _, c := range chunks {
		d.Feed(c, emit)
	}
	d.Flush(emit)
	return out
}

// TestDecodeRoundTrip encodes keys with every modifier combination and
// checks that the decoder gives them back.
func TestDecodeRoundTrip(t *testing.T) {
	ks := []Code{KeyUp, KeyDown, KeyLeft, KeyRight, KeyHome, KeyEnd, KeyInsert, KeyDelete, KeyPageUp, KeyPageDown}
	for k := KeyF1; k <= KeyF10; k++ {
		ks = append(ks, k)
	}
	ks = append(ks, KeyF11, KeyF12)
	for _, k := range ks {
		for m := range 8 {
			mods := Mods{Shift: m&1 != 0, Alt: m&2 != 0, Ctrl: m&4 != 0}
			b := legacy(k, mods, Modes{})
			got := decodeAll(&Decoder{}, b)
			want := []Input{{Key: k, Mods: mods}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("key %d mods %+v: %q decodes to %+v", k, mods, b, got)
			}
		}
		// Application cursor mode sends SS3 for unmodified arrows.
		if b := legacy(k, Mods{}, Modes{AppCursor: true}); b[1] == 'O' {
			if got := decodeAll(&Decoder{}, b); len(got) != 1 || got[0].Key != k {
				t.Errorf("app cursor %q decodes to %+v", b, got)
			}
		}
	}
	for _, tt := range []struct {
		k    Code
		m    Mods
		want Input
	}{
		{KeyEnter, Mods{}, Input{Key: KeyEnter}},
		{KeyEnter, Mods{Alt: true}, Input{Key: KeyEnter, Mods: Mods{Alt: true}}},
		{KeyTab, Mods{}, Input{Key: KeyTab}},
		{KeyTab, Mods{Shift: true}, Input{Key: KeyTab, Mods: Mods{Shift: true}}},
		{KeyBackspace, Mods{}, Input{Key: KeyBackspace}},
		{KeyBackspace, Mods{Alt: true}, Input{Key: KeyBackspace, Mods: Mods{Alt: true}}},
		{KeyBackspace, Mods{Ctrl: true}, Input{Key: KeyBackspace, Mods: Mods{Ctrl: true}}},
		{KeyEscape, Mods{}, Input{Key: KeyEscape}},
	} {
		b := legacy(tt.k, tt.m, Modes{})
		if got := decodeAll(&Decoder{}, b); !reflect.DeepEqual(got, []Input{tt.want}) {
			t.Errorf("%q decodes to %+v, want %+v", b, got, tt.want)
		}
	}
	for r := 'a'; r <= 'z'; r++ {
		for _, m := range []Mods{{}, {Ctrl: true}, {Alt: true}, {Ctrl: true, Alt: true}} {
			b := encodeRune(r, m)
			want := Input{Rune: r, Mods: m}
			switch {
			case m.Ctrl && r == 'i':
				want = Input{Key: KeyTab, Mods: Mods{Alt: m.Alt}}
			case m.Ctrl && r == 'm':
				want = Input{Key: KeyEnter, Mods: Mods{Alt: m.Alt}}
			case m.Ctrl && r == 'h':
				want = Input{Key: KeyBackspace, Mods: m}
			}
			if got := decodeAll(&Decoder{}, b); !reflect.DeepEqual(got, []Input{want}) {
				t.Errorf("rune %q %+v: %q decodes to %+v, want %+v", r, m, b, got, want)
			}
		}
	}
}

func TestDecodeText(t *testing.T) {
	got := decodeAll(&Decoder{}, []byte("aé日👍\xff"))
	var rs []rune
	for _, in := range got {
		rs = append(rs, in.Rune)
	}
	if string(rs) != "aé日👍\uFFFD" {
		t.Errorf("text decodes to %q", string(rs))
	}
}

func TestDecodeSplitAnywhere(t *testing.T) {
	input := []byte("ab\x1b[1;5Cé\x1b[200~pa\x1b[201ste\r\n\x1b[201~\x1bx\x1b[?2027;2$y\x1b[?62;22c\x1b]11;rgb:0/0/0\x07日\x1b[3~\x1bOP")
	want := decodeAll(&Decoder{}, input)
	if len(want) != 12 {
		t.Fatalf("whole input decodes to %d inputs: %+v", len(want), want)
	}
	if want[4].Paste != "pa\x1b[201ste\r\n" {
		t.Errorf("paste = %q", want[4].Paste)
	}
	// Byte by byte.
	var chunks [][]byte
	for i := range input {
		chunks = append(chunks, input[i:i+1])
	}
	if got := decodeAll(&Decoder{}, chunks...); !reflect.DeepEqual(got, want) {
		t.Errorf("byte by byte:\n%+v\nwant\n%+v", got, want)
	}
	// Every split into two.
	for i := range input {
		if got := decodeAll(&Decoder{}, input[:i], input[i:]); !reflect.DeepEqual(got, want) {
			t.Errorf("split at %d:\n%+v", i, got)
		}
	}
}

func TestDecodeEscFlush(t *testing.T) {
	var d Decoder
	var got []Input
	emit := func(in Input) { got = append(got, in) }
	d.Feed([]byte{0x1b}, emit)
	if len(got) != 0 || !d.Pending() {
		t.Fatalf("ESC alone decoded at once: %+v", got)
	}
	d.Flush(emit)
	if !reflect.DeepEqual(got, []Input{{Key: KeyEscape}}) || d.Pending() {
		t.Errorf("after Flush: %+v", got)
	}
	got = nil
	d.Feed([]byte("\x1b["), emit)
	d.Flush(emit)
	if !reflect.DeepEqual(got, []Input{{Rune: '[', Mods: Mods{Alt: true}}}) {
		t.Errorf("ESC [ flushed: %+v", got)
	}
}

func TestDecodePasteLimit(t *testing.T) {
	d := Decoder{MaxPaste: 10}
	got := decodeAll(&d, []byte(pasteStart+strings.Repeat("x", 25)+pasteEnd+"y"))
	if len(got) != 2 || got[0].Paste != strings.Repeat("x", 10) || !got[0].Truncated || got[1].Rune != 'y' {
		t.Errorf("paste limit: %+v", got)
	}
}

func TestDecodeLongSequence(t *testing.T) {
	long := "\x1b[" + strings.Repeat("1;", MaxInputSequence) + "A"
	got := decodeAll(&Decoder{}, []byte(long+"z"))
	if !reflect.DeepEqual(got, []Input{{Rune: 'z'}}) {
		t.Errorf("over-long CSI: %+v", got)
	}
}

func TestDecodeKittyU(t *testing.T) {
	got := decodeAll(&Decoder{}, []byte("\x1b[97;5u\x1b[13;2u\x1b[127u\x1b[57399u"))
	want := []Input{{Rune: 'a', Mods: Mods{Ctrl: true}}, {Key: KeyEnter, Mods: Mods{Shift: true}}, {Key: KeyBackspace}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CSI u: %+v", got)
	}
}

func FuzzDecoder(f *testing.F) {
	f.Add([]byte("a\x1b[1;5A\x1b[200~x\x1b[201~"), 3)
	f.Add([]byte("\x1b]0;x\x1b\\\x1bO"), 1)
	f.Fuzz(func(t *testing.T, b []byte, split int) {
		d := Decoder{MaxPaste: 64}
		var whole []Input
		emit := func(in Input) {
			if len(in.Paste) > 64 || len(in.Reply) > MaxInputSequence+1 {
				t.Fatalf("input over the limits: %+v", in)
			}
			whole = append(whole, in)
		}
		d.Feed(b, emit)
		d.Flush(emit)
		if split <= 0 || split >= len(b) {
			return
		}
		var parts []Input
		d2 := Decoder{MaxPaste: 64}
		e2 := func(in Input) { parts = append(parts, in) }
		d2.Feed(b[:split], e2)
		d2.Feed(b[split:], e2)
		d2.Flush(e2)
		if !reflect.DeepEqual(whole, parts) {
			t.Fatalf("split at %d changes the result:\n%+v\n%+v", split, whole, parts)
		}
	})
}

func TestDecodeReviewCases(t *testing.T) {
	// A quiet gap inside the paste end marker does not end or break it.
	var d Decoder
	var got []Input
	emit := func(in Input) { got = append(got, in) }
	d.Feed([]byte("\x1b[200~hello\x1b[20"), emit)
	d.Flush(emit)
	d.Feed([]byte("1~x"), emit)
	d.Flush(emit)
	if !reflect.DeepEqual(got, []Input{{Pasted: true, Paste: "hello"}, {Rune: 'x'}}) {
		t.Errorf("paste across a flush: %+v", got)
	}
	// An over-long OSC reply is dropped whole; nothing of it is typing.
	long := "\x1b]52;c;" + strings.Repeat("A", 300) + "\r\x1b\\z"
	if got := decodeAll(&Decoder{}, []byte(long)); !reflect.DeepEqual(got, []Input{{Rune: 'z'}}) {
		t.Errorf("long OSC: %+v", got)
	}
	// Alt+] followed by typing, then a quiet gap.
	if got := decodeAll(&Decoder{}, []byte("\x1b]ab")); !reflect.DeepEqual(got, []Input{{Rune: ']', Mods: Mods{Alt: true}}, {Rune: 'a'}, {Rune: 'b'}}) {
		t.Errorf("Alt+]: %+v", got)
	}
}

func TestDecodeDiscardEnds(t *testing.T) {
	osc := "\x1b]52;c;" + strings.Repeat("A", 300)
	var d Decoder
	var got []Input
	emit := func(in Input) { got = append(got, in) }
	// ST split by a quiet gap: nothing leaks.
	d.Feed([]byte(osc+"\x1b"), emit)
	if !d.Pending() {
		t.Error("not Pending while dropping a reply")
	}
	d.Flush(emit)
	d.Feed([]byte("\\hi"), emit)
	d.Flush(emit)
	if !reflect.DeepEqual(got, []Input{{Rune: 'h'}, {Rune: 'i'}}) {
		t.Errorf("after a split ST: %+v", got)
	}
	// The payload keeps being dropped across a quiet gap.
	got = nil
	var d2 Decoder
	d2.Feed([]byte(osc), emit)
	d2.Flush(emit)
	d2.Feed([]byte("qA\r"), emit)
	d2.Flush(emit)
	if len(got) != 0 {
		t.Errorf("payload after a gap read as typing: %+v", got)
	}
	// A new sequence ends the drop and is decoded.
	d2.Feed([]byte("\x1b[A"), emit)
	d2.Flush(emit)
	if !reflect.DeepEqual(got, []Input{{Key: KeyUp}}) || d2.Pending() {
		t.Errorf("sequence after a dropped OSC: %+v", got)
	}
}

func TestDecodeDiscardEsc(t *testing.T) {
	var got []Input
	emit := func(in Input) { got = append(got, in) }
	var d Decoder
	d.Feed([]byte("\x1b["+strings.Repeat(";", 300)), emit)
	d.Flush(emit)
	d.Feed([]byte("\x1b[A"), emit)
	if !reflect.DeepEqual(got, []Input{{Key: KeyUp}}) {
		t.Errorf("Up after a dropped CSI: %+v", got)
	}
	got = nil
	var d2 Decoder
	d2.Feed([]byte("\x1b]52;c;"+strings.Repeat("A", 300)+"\x1b"), emit)
	d2.Flush(emit)
	d2.Flush(emit)
	d2.Feed([]byte("x"), emit)
	if !reflect.DeepEqual(got, []Input{{Key: KeyEscape}, {Rune: 'x'}}) || d2.Pending() {
		t.Errorf("Esc during a dropped OSC: %+v", got)
	}
}

func TestDecodeEndPaste(t *testing.T) {
	var d Decoder
	var got []Input
	emit := func(in Input) { got = append(got, in) }
	d.Feed([]byte("\x1b[200~ab\x1b[20"), emit)
	if !d.InPaste() || len(got) != 0 {
		t.Fatalf("InPaste %v, got %v", d.InPaste(), got)
	}
	d.EndPaste(emit)
	if d.InPaste() || d.Pending() || len(got) != 1 || !got[0].Pasted || got[0].Paste != "ab" {
		t.Fatalf("after EndPaste: InPaste %v, Pending %v, got %+v", d.InPaste(), d.Pending(), got)
	}
	got = nil
	d.Feed([]byte("x"), emit)
	d.EndPaste(emit) // no paste: nothing
	if len(got) != 1 || got[0].Rune != 'x' {
		t.Errorf("then: %+v", got)
	}
}

func TestDecodeFlushPaste(t *testing.T) {
	var d Decoder
	var got []Input
	emit := func(in Input) { got = append(got, in) }
	d.Feed([]byte("\x1b[200~ab\x1b[2"), emit)
	d.FlushPaste(emit)
	d.Feed([]byte("01~x"), emit)
	if len(got) != 3 || got[0].Paste != "ab" || !got[1].Pasted || got[1].Paste != "" || got[2].Rune != 'x' {
		t.Errorf("got %+v", got)
	}
}

func TestDecodeFlushPasteKeepsBack(t *testing.T) {
	var d Decoder
	var got []Input
	emit := func(in Input) { got = append(got, in) }
	d.Feed([]byte("\x1b[200~a\r"), emit)
	d.FlushPaste(emit)
	d.Feed([]byte("\nb\xc3"), emit)
	d.FlushPaste(emit)
	d.Feed([]byte("\xa9\x1b[201~"), emit)
	var ps []string
	for _, in := range got {
		ps = append(ps, in.Paste)
	}
	if strings.Join(ps, "|") != "a|\r\nb|é" {
		t.Errorf("got %q", ps)
	}
}

// TestDecodeWindowSize: the answer to "CSI 18 t" is a Reply, also when it
// comes in two reads and between keys.
func TestDecodeWindowSize(t *testing.T) {
	got := decodeAll(&Decoder{}, []byte("a\x1b[8;24"), []byte(";80tb"))
	if len(got) != 3 || got[0].Rune != 'a' || string(got[1].Reply) != "\x1b[8;24;80t" || got[2].Rune != 'b' {
		t.Errorf("got %+v", got)
	}
}
