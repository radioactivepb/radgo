package vt

import (
	"strings"
	"testing"
)

func TestNotifications(t *testing.T) {
	s, out := newTest(20, 2)
	feed(s, "\x1b]9;Build done\x07")
	feed(s, "\x1b]9;4;1;50\x07") // ConEmu progress: not a notification
	feed(s, "\x1b]777;notify;Tests;12 passed; 0 failed\x1b\\")
	feed(s, "\x1b]99;;Just a title\x1b\\")
	// kitty, in chunks, with base64 and only when unfocused.
	feed(s, "\x1b]99;i=7:d=0:o=unfocused;Long \x1b\\")
	feed(s, "\x1b]99;i=7:d=0;title\x1b\\")
	feed(s, "\x1b]99;i=7:p=body:e=1;aGVsbG8K\x1b\\")
	feed(s, "\x1b]777;notify;\x1b[31mevil\x07")
	got := s.TakeNotifications()
	want := []Notification{
		{Body: "Build done"},
		{Title: "Tests", Body: "12 passed; 0 failed"},
		{Title: "Just a title"},
		{Title: "Long title", Body: "hello", Unfocused: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if s.TakeNotifications() != nil {
		t.Error("taken twice")
	}
	// Capability query.
	feed(s, "\x1b]99;i=q1:p=?;\x1b\\")
	if r := string(*out); !strings.Contains(r, "\x1b]99;i=q1:p=?;p=title,body") {
		t.Errorf("query reply %q", r)
	}
	// Floods are bounded, and control characters dropped.
	for range 100 {
		feed(s, "\x1b]9;x\x07")
	}
	feed(s, "\x1b]99;;"+strings.Repeat("y", 5000)+"\x1b\\")
	n := s.TakeNotifications()
	if len(n) != maxNotifyPending {
		t.Errorf("%d pending", len(n))
	}
	feed(s, "\x1b]9;a\x01b\tc\x07")
	if n := s.TakeNotifications(); len(n) != 1 || n[0].Body != "ab c" {
		t.Errorf("cleaned: %+v", n)
	}
}
