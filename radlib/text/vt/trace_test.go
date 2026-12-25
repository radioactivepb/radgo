package vt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// traced is a Trace that is kept.
type traced struct {
	kind    TraceKind
	raw     string
	size    int
	handled bool
}

func (t traced) String() string {
	return fmt.Sprintf("{%v %.300q %d %v}", t.kind, t.raw, t.size, t.handled)
}

func traceAll(s *Screen, out *[]traced) {
	s.SetTracer(func(t Trace) { *out = append(*out, traced{t.Kind, string(t.Raw), t.Size, t.Handled}) })
}

// joinText puts runs of text together, which end where a Write ends.
func joinText(in []traced) (out []traced) {
	for _, t := range in {
		if n := len(out); n > 0 && t.kind == TraceText && out[n-1].kind == TraceText {
			out[n-1].raw += t.raw
			out[n-1].size += t.size
			continue
		}
		out = append(out, t)
	}
	return out
}

func TestTraceKinds(t *testing.T) {
	long := strings.Repeat("long ", 300)
	for _, c := range []struct {
		in   string
		want []traced
	}{
		{"hé漢", []traced{{TraceText, "hé漢", 6, true}}},
		{"a\r\nb\a", []traced{{TraceText, "a", 1, true}, {TraceControl, "\r", 1, true}, {TraceControl, "\n", 1, true}, {TraceText, "b", 1, true}, {TraceControl, "\a", 1, true}}},
		{"\x05\x00", []traced{{TraceControl, "\x05", 1, false}, {TraceControl, "\x00", 1, true}}},
		{"\x1b7\x1b(0\x1bk", []traced{{TraceESC, "\x1b7", 2, true}, {TraceESC, "\x1b(0", 3, true}, {TraceESC, "\x1bk", 2, false}}},
		{"\x1b[31mred", []traced{{TraceCSI, "\x1b[31m", 5, true}, {TraceText, "red", 3, true}}},
		{"\x1b]0;title\a\x1b]2;title\x1b\\", []traced{{TraceOSC, "\x1b]0;title\a", 10, true}, {TraceOSC, "\x1b]2;title\x1b\\", 11, true}}},
		{"\x1b]0;" + long + "\a", []traced{{TraceOSC, ("\x1b]0;" + long)[:512], 1505, true}}},
		{"\x1bP$qm\x1b\\\x1bPzz\x1b\\", []traced{{TraceDCS, "\x1bP$qm\x1b\\", 7, true}, {TraceDCS, "\x1bPzz\x1b\\", 6, false}}},
		{"\x1b_Ga=d\x1b\\\x1b_other\x1b\\", []traced{{TraceAPC, "\x1b_Ga=d\x1b\\", 8, true}, {TraceAPC, "\x1b_other\x1b\\", 9, false}}},
		{"\x1bXsos\x1b\\\x1b^pm\x1b\\", []traced{{TraceString, "\x1bXsos\x1b\\", 7, false}, {TraceString, "\x1b^pm\x1b\\", 6, false}}},
		// Cut short.
		{"\x1b[31\x18m", []traced{{TraceCSI, "\x1b[31", 4, false}, {TraceControl, "\x18", 1, true}, {TraceText, "m", 1, true}}},
		{"\x1b[31\x1b[1m", []traced{{TraceCSI, "\x1b[31", 4, false}, {TraceCSI, "\x1b[1m", 4, true}}},
		{"\x1b]0;ti\x1b[1m", []traced{{TraceOSC, "\x1b]0;ti", 6, false}, {TraceCSI, "\x1b[1m", 4, true}}},
		{"\x1b]0;ti\x1b\x1b[1m", []traced{{TraceOSC, "\x1b]0;ti", 6, false}, {TraceESC, "\x1b", 1, false}, {TraceCSI, "\x1b[1m", 4, true}}},
		{"\x1b]" + long + "\x1b[1m", []traced{{TraceOSC, ("\x1b]" + long)[:512], 1502, false}, {TraceCSI, "\x1b[1m", 4, true}}},
		{"\x1bPq#0\x1a", []traced{{TraceDCS, "\x1bPq#0", 5, false}, {TraceControl, "\x1a", 1, true}}},
		// A control character inside.
		{"\x1b[3\n1m", []traced{{TraceControl, "\n", 1, true}, {TraceCSI, "\x1b[31m", 5, true}}},
		// A broken character.
		{"\xe6\xbc\x1b[m\xffa", []traced{{TraceText, "\xe6\xbc", 2, true}, {TraceCSI, "\x1b[m", 3, true}, {TraceText, "\xffa", 2, true}}},
	} {
		for _, cut := range []int{len(c.in), 1, 3} {
			var got []traced
			s := NewScreen(20, 5, nil)
			traceAll(s, &got)
			for in := c.in; in != ""; {
				n := min(cut, len(in))
				s.Write([]byte(in[:n]))
				in = in[n:]
			}
			if got = joinText(got); fmt.Sprint(got) != fmt.Sprint(c.want) {
				t.Errorf("%q in pieces of %d:\n got %v\nwant %v", c.in, cut, got, c.want)
			}
		}
	}
}

func TestTraceHandled(t *testing.T) {
	known := []string{
		"\x1b[?2004h", "\x1b[?25;9999h", "\x1b[4h", "\x1b[1;77m", "\x1b[38;5;9m", "\x1b[m", "\x1b[H", "\x1b[99A", "\x1b[2J", "\x1b[?J",
		"\x1b[6n", "\x1b[c", "\x1b[>c", "\x1b[=c", "\x1b[>q", "\x1b[?u", "\x1b[>1u", "\x1b[>4;1m", "\x1b[18t", "\x1b[!p", "\x1b[2 q", "\x1b[1\"q",
		"\x1b[?1$p", "\x1b[4$p", "\x1b[?5W", "\x1b[g", "\x1b[3'}", "\x1b[#P", "\x1b[?996n", "\x1b[s", "\x1b[u", "\x1b[5b",
		"\x1b]7;file:///tmp\a", "\x1b]133;A\a", "\x1b]8;;http://a.b/\a", "\x1b]8;;\a", "\x1b]4;1;?\a", "\x1b]4;1;#ff0000\a", "\x1b]10;?\a", "\x1b]104\a",
		"\x1b]11;red;nonsense\a", "\x1b]21;foreground=?\a", "\x1b]9;hello\a", "\x1b]9;4;1;50\a", "\x1b]777;notify;a;b\a", "\x1b]99;;a\a", "\x1b]22;text\a",
		"\x1b]1337;SetUserVar=a=YQ==\a", "\x1b]66;s=2;big\a", "\x1b]52;c;YQ==\a", "\x1b%G", "\x1b F", "\x1b#8", "\x1b\\", "\x1b=",
		"\x1bPq#0;2;0;0;0~\x1b\\", "\x1b_Ga=p,i=77\x1b\\", "\x1b]1337;File=inline=1:" + pngOf(4, 4, 1) + "\a",
	}
	unknown := []string{
		"\x1b[?9999h", "\x1b[?9998;9999l", "\x1b[99h", "\x1b[77m", "\x1b[77;78m", "\x1b[9J", "\x1b[9K", "\x1b[?9J", "\x1b[?9K", "\x1b[99n", "\x1b[?99n", "\x1b[9c", "\x1b[>9c",
		"\x1b[99t", "\x1b[z", "\x1b[?z", "\x1b[>z", "\x1b[<z", "\x1b[ z", "\x1b[#z", "\x1b['z", "\x1b[$z", "\x1b[%%%m", "\x1b[!!!!!!p", "\x1b[1?m", "\x1b[?1p", "\x1b[?1$h", "\x1b[9 q",
		"\x1b[" + strings.Repeat("1;", 40) + "m", "\x1b[>9m", "\x1b[7g",
		"\x1b]\a", "\x1b]foo\a", "\x1b]1234;a\a", "\x1b]7;nonsense\a", "\x1b]133;Z\a", "\x1b]133;\a", "\x1b]8;;a b\a", "\x1b]4;1;nonsense\a", "\x1b]10;nonsense\a",
		"\x1b]5;1;red\a", "\x1b]13;red\a", "\x1b]21;nonsense=1\a", "\x1b]9;9;/tmp\a", "\x1b]9;4;7\a", "\x1b]777;x;y\a", "\x1b]1337;Foo=bar\a", "\x1b]1337;foo\a",
		"\x1b]66;big\a", "\x1b]1337;File=inline=1:nonsense!\a", "\x1b]1337;File=inline=0:YQ==\a", "\x1b]1337;File=inline=1:YWFhYWFh\a",
		"\x1b%@", "\x1b#3", "\x1b-A", "\x1bk", "\x1b       a", "\x1b_Ga=y\x1b\\", "\x1b_G" + strings.Repeat("a", 70<<10) + "\x1b\\", "\x1bPq\x1b\\",
	}
	s := NewScreen(20, 5, &Options{Scrollback: 10, TextSizing: true, OnReply: func([]byte) {}})
	s.SetClipboardHandler(func(ClipboardRequest) {})
	var got []traced
	traceAll(s, &got)
	for i, in := range append(known, unknown...) {
		got = nil
		s.Write([]byte(in))
		if len(got) != 1 || got[0].size != len(in) || got[0].handled != (i < len(known)) {
			t.Errorf("%.60q: %v", in, got)
		}
	}
	got = nil
	NewScreen(20, 5, nil).Write([]byte("\x1b]52;c;YQ==\a"))
	s2 := NewScreen(20, 5, nil)
	traceAll(s2, &got)
	if s2.Write([]byte("\x1b]52;c;YQ==\a")); len(got) != 1 || got[0].handled {
		t.Errorf("the clipboard without a handler: %v", got)
	}
}

// The tracer sees every byte once and changes nothing, however the output is
// cut.
func TestTraceSame(t *testing.T) {
	r := rand.New(rand.NewSource(389))
	bits := []string{"\x1b", "[", "]", "P", "_", "X", "\x1b\\", "\a", "\x18", "\n", "\x7f", ";", "12", ":", "?", "$", "m", "h", "\x1b[31m", "\x1b[3;4H", "\x1b]0;t\a",
		"some text", "é漢👩‍🚀", "\xe6", "\xbc", "\xff", "\x1b_Ga=T,f=32,s=1,v=1;AAAAAA==\x1b\\", "\x1bPq~\x1b\\", strings.Repeat("0123456789", 90)}
	for range 2000 {
		var in strings.Builder
		for range r.Intn(40) {
			in.WriteString(bits[r.Intn(len(bits))])
		}
		data := []byte(in.String())
		plain, whole, cut := NewScreen(30, 6, &Options{Scrollback: 50}), NewScreen(30, 6, &Options{Scrollback: 50}), NewScreen(30, 6, &Options{Scrollback: 50})
		var one, two []traced
		traceAll(whole, &one)
		traceAll(cut, &two)
		plain.Write(data)
		whole.Write(data)
		for d := data; len(d) > 0; {
			n := 1 + r.Intn(len(d))
			cut.Write(d[:n])
			d = d[n:]
		}
		one, two = joinText(one), joinText(two)
		if fmt.Sprint(one) != fmt.Sprint(two) {
			t.Fatalf("%q:\nwhole %v\n  cut %v", data, one, two)
		}
		if a, b, c := pictureState(plain), pictureState(whole), pictureState(cut); a != b || a != c {
			t.Fatalf("%q: another screen with the tracer", data)
		}
		size := whole.parser.tr.size // of what is not whole yet
		for _, t := range one {
			size += t.size
		}
		if size != len(data) {
			t.Fatalf("%q: %d bytes of %d in %v", data, size, len(data), one)
		}
	}
}

// Turning it on and off while output is under way.
func TestTraceOnOff(t *testing.T) {
	s := NewScreen(20, 5, nil)
	var got []traced
	s.Write([]byte("a\x1b[3"))
	traceAll(s, &got)
	s.Write([]byte("1mb"))
	if fmt.Sprint(got) != fmt.Sprint([]traced{{TraceText, "b", 1, true}}) {
		t.Errorf("turned on inside a sequence: %v", got)
	}
	n := 0
	s.SetTracer(func(tr Trace) {
		if n++; n == 2 {
			s.SetTracer(nil)
		}
	})
	s.Write([]byte("a\nb\nc"))
	s.Write([]byte("a\nb\nc"))
	if n != 2 || s.parser.tr != nil {
		t.Errorf("%d calls, off %v", n, s.parser.tr == nil)
	}
}

// Each piece comes once the screen shows it, a picture that is waited for too.
func TestTraceOrder(t *testing.T) {
	waitQuick(t, 0)
	s := NewScreen(40, 12, &Options{OnResume: func() {}})
	var got []string
	s.SetTracer(func(tr Trace) {
		x, _ := s.Cursor()
		got = append(got, fmt.Sprint(tr.Kind, x, len(s.Images(0)), tr.Handled))
	})
	pic := pngOf(900, 900, 1)
	fmt.Fprintf(s, "ab\x1b[9G\x1b]1337;File=inline=1;width=2;height=1:%s\acd\r\x1b_Ga=T,C=1,f=100;%s\x1b\\\t", pic, pic)
	for s.Waiting() {
		<-s.wait.job.done
		s.Resume()
	}
	if want := "[text 2 0 true CSI 8 0 true OSC 10 1 true text 12 1 true control 0 1 true APC 0 2 true control 8 2 true]"; fmt.Sprint(got) != want {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	got = nil
	fmt.Fprintf(s, "\x1b_Ga=T,C=1,f=100;%s\x1b\\\r", pic)
	s.CancelWait()
	if want := "[APC 8 2 false control 0 2 true]"; fmt.Sprint(got) != want {
		t.Errorf("cancelled: got  %v\nwant %v", got, want)
	}
}

func BenchmarkWriteTraced(b *testing.B) {
	data := []byte(strings.Repeat("\x1b[1;32muser@host\x1b[0m:\x1b[34m~/src\x1b[0m$ ls -la --color=auto\r\n", 1000))
	s := NewScreen(80, 24, &Options{Scrollback: 1000})
	s.SetTracer(func(Trace) {})
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		s.Write(data)
	}
}
