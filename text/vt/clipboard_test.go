package vt

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestOSC52(t *testing.T) {
	s, rep := newTest(20, 5)
	var got []ClipboardRequest
	s.SetClipboardHandler(func(r ClipboardRequest) { got = append(got, r) })
	enc := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }

	feed(s, "\x1b]52;c;"+enc("hello")+"\a")
	feed(s, "\x1b]52;p;"+enc("prim")+"\x1b\\")
	feed(s, "\x1b]52;;aGk\a")               // empty selection = clipboard; unpadded base64
	feed(s, "\x1b]52;pc;"+enc("both")+"\a") // two targets
	feed(s, "\x1b]52;c;!\a")                // not base64: clear
	feed(s, "\x1b]52;7;"+enc("cut")+"\a")   // cut buffers: ignored
	feed(s, "\x1b]52;c\a")                  // malformed: ignored
	want := []struct {
		primary bool
		data    string
	}{{false, "hello"}, {true, "prim"}, {false, "hi"}, {false, "both"}, {true, "both"}, {false, ""}}
	if len(got) != len(want) {
		t.Fatalf("%d requests, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Query || got[i].Primary != w.primary || string(got[i].Data) != w.data {
			t.Errorf("request %d: %+v, want primary=%v data=%q", i, got[i], w.primary, w.data)
		}
	}

	// Queries are answered through the handler, with the same selection
	// name and terminator.
	got = nil
	feed(s, "\x1b]52;c;?\a\x1b]52;p;?\x1b\\")
	if len(got) != 2 || !got[0].Query || got[0].Primary || !got[1].Query || !got[1].Primary {
		t.Fatalf("queries: %+v", got)
	}
	s.ClipboardReply(got[0], []byte("secret"))
	s.ClipboardReply(got[1], nil)
	if w := "\x1b]52;c;" + enc("secret") + "\a\x1b]52;p;\x1b\\"; string(*rep) != w {
		t.Errorf("replies %q, want %q", *rep, w)
	}
}

func TestOSC52WithoutHandlerIsIgnored(t *testing.T) {
	s, rep := newTest(20, 5)
	feed(s, "\x1b]52;c;?\a\x1b]52;c;aGk=\a")
	if len(*rep) != 0 {
		t.Errorf("reply %q", *rep)
	}
}

// A big clipboard goes through whole; one beyond the limit is dropped
// rather than stored cut short.
func TestOSCSizeLimit(t *testing.T) {
	s, _ := newTest(20, 5)
	var got [][]byte
	s.SetClipboardHandler(func(r ClipboardRequest) { got = append(got, r.Data) })
	text := bytes.Repeat([]byte("0123456789abcdef"), 1<<16) // 1 MB
	feed(s, "\x1b]52;c;"+base64.StdEncoding.EncodeToString(text)+"\a")
	if len(got) != 1 || !bytes.Equal(got[0], text) {
		t.Fatalf("1 MB clipboard did not arrive intact")
	}
	got = nil
	feed(s, "\x1b]52;c;")
	chunk := bytes.Repeat([]byte("QUFB"), 1<<18) // 1 MB of base64
	for i := 0; i < 9; i++ {
		s.Write(chunk)
	}
	feed(s, "\a")
	if len(got) != 0 {
		t.Errorf("an oversized OSC 52 was dispatched (%d bytes)", len(got[0]))
	}
	feed(s, "\x1b]2;title\aok") // the parser recovered
	if s.Title() != "title" || s.Cell(0, 0).Rune != 'o' {
		t.Errorf("after overflow: title %q", s.Title())
	}
	feed(s, "\x1b]2;"+string(bytes.Repeat([]byte("t"), 3*maxTitle))+"\a")
	if len(s.Title()) != maxTitle {
		t.Errorf("title is %d bytes, want it capped at %d", len(s.Title()), maxTitle)
	}
}
