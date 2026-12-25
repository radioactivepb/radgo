//go:build unix

package portal

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// printFakeCall is a Print portal call as the fake portal received it.
type printFakeCall struct {
	member, parent, title string
	settings, pageSetup   map[string]any // PreparePrint
	opts                  map[string]any
	doc                   []byte // Print: what the passed file held
	docErr                error  // Print: why it could not be read
}

// printCall answers PreparePrint and Print; the title picks the answer
// as it does for the FileChooser calls.
func (f *fakePortal) printCall(m *dbus.Message, vs []any) {
	c := printFakeCall{member: m.Member}
	c.parent, _ = vs[0].(string)
	c.title, _ = vs[1].(string)
	var opts map[string]any
	if m.Member == "PreparePrint" {
		c.settings, _ = vs[2].(map[string]any)
		c.pageSetup, _ = vs[3].(map[string]any)
		opts, _ = vs[4].(map[string]any)
	} else {
		// The file the client passed: read it from its offset, as the
		// portal's backend does, then close our copy.
		if doc, ok := vs[2].(*os.File); ok && doc != nil {
			c.doc, c.docErr = io.ReadAll(io.LimitReader(doc, 1<<20))
			doc.Close()
		} else {
			c.docErr = errors.New("no file received")
		}
		opts, _ = vs[3].(map[string]any)
	}
	c.opts = opts
	f.mu.Lock()
	f.prints = append(f.prints, c)
	f.mu.Unlock()
	token, _ := opts["handle_token"].(string)
	sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
	handle := objPath + "/request/" + sender + "/" + token
	f.bus.ReplyValues(m, "o", handle)
	res := map[string]any{}
	code := uint32(0)
	switch {
	case c.title == "cancel":
		code = 1
	case m.Member == "PreparePrint" && c.title != "notoken":
		settings := map[string]any{"printer": "fake", "n-copies": "2"}
		for k, v := range c.settings {
			settings[k] = v // what the client gave stays chosen
		}
		res["settings"] = settings
		res["page-setup"] = map[string]any{"Width": 210.0, "Height": 297.0, "Orientation": "landscape"}
		res["token"] = uint32(42)
	}
	f.bus.EmitValues(handle, ifRequest, "Response", "ua{sv}", code, res)
}

func (f *fakePortal) printLast(t *testing.T) printFakeCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.prints) == 0 {
		t.Fatal("the fake portal got no Print call")
	}
	return f.prints[len(f.prints)-1]
}

func printOpen(t *testing.T) (*fakePortal, *Portal) {
	t.Helper()
	startBus(t)
	f := newFakePortal(t)
	p, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return f, p
}

func printCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	t.Cleanup(cancel)
	return ctx
}

func TestPreparePrint(t *testing.T) {
	f, p := printOpen(t)
	ctx := printCtx(t)

	s, err := p.PreparePrint(ctx, "x11:1f", "Print report", &PrintOptions{AcceptLabel: "_Print", NotModal: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.Token != 42 || s.Settings["printer"] != "fake" || s.Settings["n-copies"] != "2" {
		t.Errorf("setup %+v", s)
	}
	if s.PageSetup["Width"] != 210.0 || s.PageSetup["Orientation"] != "landscape" {
		t.Errorf("page setup %+v", s.PageSetup)
	}
	c := f.printLast(t)
	if c.member != "PreparePrint" || c.parent != "x11:1f" || c.title != "Print report" ||
		c.opts["accept_label"] != "_Print" || c.opts["modal"] != false || len(c.settings) != 0 || len(c.pageSetup) != 0 {
		t.Errorf("call %+v", c)
	}

	// The raw maps go back as they came, for the next dialog.
	s.Settings["n-copies"] = "3"
	if _, err := p.PreparePrint(ctx, "", "again", &PrintOptions{Settings: s.Settings, PageSetup: s.PageSetup}); err != nil {
		t.Fatal(err)
	}
	c = f.printLast(t)
	if !reflect.DeepEqual(c.settings, s.Settings) || !reflect.DeepEqual(c.pageSetup, s.PageSetup) {
		t.Errorf("passed back %+v %+v, want %+v %+v", c.settings, c.pageSetup, s.Settings, s.PageSetup)
	}
	if _, ok := c.opts["modal"]; ok {
		t.Errorf("modal sent by default: %+v", c.opts)
	}

	if _, err := p.PreparePrint(ctx, "", "cancel", nil); !errors.Is(err, ErrCancelled) {
		t.Errorf("cancel: %v", err)
	}
	if s, err := p.PreparePrint(ctx, "", "notoken", nil); err == nil {
		t.Errorf("no token: %+v", s)
	}
}

func TestPrint(t *testing.T) {
	f, p := printOpen(t)
	ctx := printCtx(t)

	path := filepath.Join(t.TempDir(), "doc.pdf")
	want := []byte("%PDF-1.4\nfake document\n%%EOF\n")
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()

	if err := p.Print(ctx, "wayland:abc", "report.pdf", doc, &PrintOptions{Token: 42}); err != nil {
		t.Fatal(err)
	}
	c := f.printLast(t)
	if c.docErr != nil || string(c.doc) != string(want) {
		t.Errorf("portal read %q, %v; want %q", c.doc, c.docErr, want)
	}
	if c.member != "Print" || c.parent != "wayland:abc" || c.title != "report.pdf" || c.opts["token"] != uint32(42) {
		t.Errorf("call %+v", c)
	}
	if _, err := doc.Stat(); err != nil {
		t.Errorf("Print closed the document: %v", err)
	}

	// The portal read through the shared file offset: printing the same
	// file again starts with a seek.
	if off, err := doc.Seek(0, io.SeekCurrent); err != nil || off != int64(len(want)) {
		t.Errorf("offset after Print = %d, %v; want %d", off, err, len(want))
	}
	if _, err := doc.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}

	// No token: the portal asks first, and the option is left out.
	if err := p.Print(ctx, "", "again", doc, nil); err != nil {
		t.Fatal(err)
	}
	if c := f.printLast(t); c.opts["token"] != nil || string(c.doc) != string(want) {
		t.Errorf("tokenless call %+v", c)
	}

	if err := p.Print(ctx, "", "cancel", doc, nil); !errors.Is(err, ErrCancelled) {
		t.Errorf("cancel: %v", err)
	}
	if err := p.Print(ctx, "", "nil", nil, nil); err == nil {
		t.Error("Print accepted a nil document")
	}
}
