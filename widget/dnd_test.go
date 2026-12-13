package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/window"
)

type dragHost struct {
	*testHost
	accepted []string
}

func (h *dragHost) AcceptDrop(m string)              { h.accepted = append(h.accepted, m) }
func (h *dragHost) StartDrag(map[string][]byte) bool { return true }

func TestDropText(t *testing.T) {
	f := NewTextField("")
	lbl := NewLabel("not a target")
	host := &dragHost{testHost: newTestHost(300, 120)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(Column(f, lbl).WithPadding(Pad(10)).WithAlign(AlignStart))
	r.Layout()
	f.SetText("ab")
	fr, lr := f.WindowRect(), lbl.WindowRect()
	mimes := []string{"text/uri-list", "text/plain;charset=utf-8"}
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: lr.X + 2, Y: lr.Y + 2, Mimes: mimes})
	r.Handle(window.DropEvent{Kind: window.DropMove, X: fr.X + fr.W - 5, Y: fr.Y + 5})
	if r.DropTarget() != f {
		t.Fatalf("drop target %v", r.DropTarget())
	}
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: fr.X + fr.W - 5, Y: fr.Y + 5, Mime: "text/plain;charset=utf-8", Data: []byte("XY")})
	if f.Text() != "abXY" {
		t.Errorf("after drop %q", f.Text())
	}
	if len(host.accepted) < 2 || host.accepted[len(host.accepted)-1] != "" || host.accepted[len(host.accepted)-2] != "text/plain;charset=utf-8" {
		t.Errorf("accepted %q", host.accepted)
	}
}

func TestDropFiles(t *testing.T) {
	f := NewTextField("")
	host := &dragHost{testHost: newTestHost(300, 120)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(Column(f).WithPadding(Pad(10)).WithAlign(AlignStart))
	r.Layout()
	fr := f.WindowRect()
	x, y := fr.X+fr.W-5, fr.Y+5
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: x, Y: y, Mimes: []string{"text/uri-list", "image/png"}})
	if len(host.accepted) == 0 || host.accepted[len(host.accepted)-1] != "text/uri-list" {
		t.Fatalf("accepted %q", host.accepted)
	}
	data := "# comment\r\nfile:///Users/me/My%20Notes.txt\r\nfile://localhost/tmp/a.png\r\nhttps://example.com/x\r\n"
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: x, Y: y, Mime: "text/uri-list", Data: []byte(data)})
	if want := "/Users/me/My Notes.txt /tmp/a.png https://example.com/x"; f.Text() != want {
		t.Errorf("after drop %q, want %q", f.Text(), want)
	}
	if got := dropText("text/uri-list", []byte(data), "\n"); got != "/Users/me/My Notes.txt\n/tmp/a.png\nhttps://example.com/x" {
		t.Errorf("text area form %q", got)
	}
}

func TestFileURLPath(t *testing.T) {
	for _, c := range []struct {
		uri     string
		windows bool
		want    string
	}{
		{"file:///tmp/a.png", false, "/tmp/a.png"},
		{"file://localhost/tmp/My%20Notes.txt", false, "/tmp/My Notes.txt"},
		{"file://server/share/a.txt", false, "file://server/share/a.txt"},
		{"file:///C:/Users/me/a.txt", true, `C:\Users\me\a.txt`},
		{"file:///c:/My%20Notes/a%231.txt", true, `c:\My Notes\a#1.txt`},
		{"file://localhost/C:/a.txt", true, `C:\a.txt`},
		{"file:///C|/a.txt", true, `C:\a.txt`},
		{"file://server/share/My%20Notes.txt", true, `\\server\share\My Notes.txt`},
		{"https://example.com/x", true, "https://example.com/x"},
		{"https://example.com/x", false, "https://example.com/x"},
		{"file:C:/x.txt", false, "file:C:/x.txt"},
		{"file:C:/x.txt", true, "file:C:/x.txt"},
		{"file:", false, "file:"},
		{"file:", true, "file:"},
		{"file://", false, "file://"},
		{"file://", true, "file://"},
	} {
		if got := fileURLPath(c.uri, c.windows); got != c.want {
			t.Errorf("fileURLPath(%q, %v) = %q, want %q", c.uri, c.windows, got, c.want)
		}
	}
}
