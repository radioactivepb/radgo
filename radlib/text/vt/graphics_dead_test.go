//go:build unix

package vt

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deadMount makes s wait until the test is over when it looks at a path with
// "gone" in it, as on a network mount whose server is gone.
func deadMount(t *testing.T, s *Screen) {
	t.Helper()
	wait, resolve, over := fileWait, resolveMedium, make(chan struct{})
	fileWait = 50 * time.Millisecond
	resolveMedium = func(path string) (string, error) {
		if strings.Contains(path, "gone") {
			<-over
		}
		return resolve(path)
	}
	t.Cleanup(func() {
		close(over)
		for r := s.gfx.reads.late; r != nil && r.Load() > 0; {
			time.Sleep(time.Millisecond)
		}
		fileWait, resolveMedium = wait, resolve
	})
}

// An image on a dead network mount is refused after a while, and what comes
// after it is shown (#495).
func TestKittyFileDeadMount(t *testing.T) {
	good := filepath.Join(t.TempDir(), "good.rgb")
	if err := os.WriteFile(good, make([]byte, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	send := func(id int, medium, path string) string {
		return fmt.Sprintf("\x1b_Gi=%d,a=T,f=24,s=1,v=1,t=%s;%s\x1b\\", id, medium, base64.StdEncoding.EncodeToString([]byte(path)))
	}
	var got strings.Builder
	s := NewScreen(20, 5, &Options{FileMedia: true, OnReply: func(b []byte) { got.Write(b) }})
	deadMount(t, s)
	var clock time.Time
	s.gfx.work.now = func() time.Time { return clock }
	write := func(what, out, want string) {
		t.Helper()
		got.Reset()
		done := make(chan struct{})
		go func() { s.Write([]byte(out)); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: Write does not return", what)
		}
		if !strings.Contains(got.String(), want) {
			t.Errorf("%s: answer %q, want %q", what, got.String(), want)
		}
	}
	write("a good file", send(1, "f", good), "i=1;OK")
	write("a dead mount", send(2, "f", "/gone/a.png")+"after", "i=2;EBADF:failed to read image file")
	if l := strings.TrimSpace(s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 19})); l != "after" {
		t.Errorf("the screen shows %q", l)
	}
	clock = clock.Add(time.Minute)
	write("a good file after it", send(3, "f", good), "i=3;OK")
	write("another dead one", send(4, "t", "/gone/b.png"), "i=4;EBADF:failed to read image file")
	// Now nothing waits any more, however many there are.
	clock = clock.Add(time.Minute)
	fileWait = time.Hour
	write("many", strings.Repeat(send(5, "f", "/gone/c.png"), 500), "i=5;EBADF:failed to read image file")
}

// A file that comes late is shown, but such files can take only a part of
// the time.
func TestKittyFileSlowMount(t *testing.T) {
	resolve := resolveMedium
	resolveMedium = func(path string) (string, error) {
		time.Sleep(500 * time.Millisecond)
		return resolve(path)
	}
	wait := fileWait
	fileWait = time.Minute
	t.Cleanup(func() { resolveMedium, fileWait = resolve, wait })
	good := filepath.Join(t.TempDir(), "good.rgb")
	if err := os.WriteFile(good, make([]byte, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	s := NewScreen(20, 5, &Options{FileMedia: true, OnReply: func(b []byte) { got.Write(b) }})
	s.gfx.work.now = func() time.Time { return time.Time{} }
	one := "\x1b_Gi=1,a=t,f=24,s=1,v=1,t=f;" + base64.StdEncoding.EncodeToString([]byte(good)) + "\x1b\\"
	s.Write([]byte(strings.Repeat(one, 10)))
	if ok, busy := strings.Count(got.String(), "OK"), strings.Count(got.String(), "EBUSY"); ok != 1 || busy != 9 {
		t.Errorf("%d files shown, %d refused, want 1 and 9: %q", ok, busy, got.String())
	}
}
