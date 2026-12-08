package dbus

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func client(t *testing.T) *Client {
	t.Helper()
	c, err := SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestClient(t *testing.T) {
	startBus(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv, cli := client(t), client(t)

	var volume atomic.Int32 // set on the client goroutine, read by the test
	volume.Store(5)
	srv.Export("/test/obj", "test.Iface", &Interface{
		Methods: map[string]Method{
			"Add": {In: "ii", Out: "i", Call: func(m *Message, a []any) ([]any, error) {
				return []any{a[0].(int32) + a[1].(int32)}, nil
			}},
			"Fail": {In: "", Out: "", Call: func(*Message, []any) ([]any, error) {
				return nil, &CallError{Name: "test.Error.Nope", Message: "no"}
			}},
			// A handler that makes a call of its own must not deadlock.
			"Nested": {In: "", Out: "b", Call: func(*Message, []any) ([]any, error) {
				ok, err := srv.NameHasOwner(ctx, "test.Service")
				return []any{ok}, err
			}},
		},
		Props: map[string]Prop{
			"Volume": {Sig: "i", Get: func() any { return volume.Load() }, Set: func(v any) error {
				x, ok := v.(int32)
				if !ok {
					return errors.New("want int32")
				}
				volume.Store(x)
				return nil
			}},
			"Name": {Sig: "s", Get: func() any { return "radlib" }},
		},
		Signals: map[string]string{"Changed": "s"},
	})
	if r, err := srv.RequestName(ctx, "test.Service", NameFlagDoNotQueue); err != nil || r != NameReplyPrimaryOwner {
		t.Fatalf("RequestName %v %v", r, err)
	}

	vs, err := cli.Call(ctx, "test.Service", "/test/obj", "test.Iface", "Add", "ii", int32(2), int32(40))
	if err != nil || vs[0] != int32(42) {
		t.Fatalf("Add: %v %v", vs, err)
	}
	_, err = cli.Call(ctx, "test.Service", "/test/obj", "test.Iface", "Fail", "")
	var ce *CallError
	if !errors.As(err, &ce) || ce.Name != "test.Error.Nope" || ce.Message != "no" {
		t.Fatalf("Fail: %v", err)
	}
	if _, err := cli.Call(ctx, "test.Service", "/test/obj", "test.Iface", "Add", "s", "x"); err == nil {
		t.Error("wrong signature accepted")
	}
	if _, err := cli.Call(ctx, "test.Service", "/nope", "test.Iface", "Add", "ii", int32(1), int32(1)); !NoService(err) {
		t.Errorf("unknown object: %v", err)
	}
	if _, err := cli.Call(ctx, "test.Nobody", "/", "x.y", "Z", ""); !NoService(err) {
		t.Errorf("unknown service: %v", err)
	}
	if vs, err := cli.Call(ctx, "test.Service", "/test/obj", "test.Iface", "Nested", ""); err != nil || vs[0] != true {
		t.Errorf("Nested: %v %v", vs, err)
	}

	if v, err := cli.GetProperty(ctx, "test.Service", "/test/obj", "test.Iface", "Volume"); err != nil || v != int32(5) {
		t.Errorf("Get: %v %v", v, err)
	}
	if err := cli.SetProperty(ctx, "test.Service", "/test/obj", "test.Iface", "Volume", int32(9)); err != nil || volume.Load() != 9 {
		t.Errorf("Set: %v %d", err, volume.Load())
	}
	if err := cli.SetProperty(ctx, "test.Service", "/test/obj", "test.Iface", "Name", "x"); err == nil {
		t.Error("read-only property set")
	}
	all, err := cli.GetAllProperties(ctx, "test.Service", "/test/obj", "test.Iface")
	if err != nil || all["Name"] != "radlib" || all["Volume"] != int32(9) {
		t.Errorf("GetAll: %v %v", all, err)
	}

	vs, err = cli.Call(ctx, "test.Service", "/test", "org.freedesktop.DBus.Introspectable", "Introspect", "")
	if err != nil || !strings.Contains(vs[0].(string), `<node name="obj"/>`) {
		t.Errorf("Introspect parent: %v %v", vs, err)
	}
	vs, err = cli.Call(ctx, "test.Service", "/test/obj", "org.freedesktop.DBus.Introspectable", "Introspect", "")
	if err != nil || !strings.Contains(vs[0].(string), `<method name="Add"><arg type="i" direction="in"/><arg type="i" direction="in"/><arg type="i" direction="out"/></method>`) ||
		!strings.Contains(vs[0].(string), `<property name="Volume" type="i" access="readwrite"/>`) {
		t.Errorf("Introspect: %v %v", vs, err)
	}

	got := make(chan string, 4)
	stop, err := cli.Subscribe(ctx, Match{Sender: "test.Service", Iface: "test.Iface", Member: "Changed"}, func(m *Message) {
		got <- m.Decoder().Str()
	})
	if err != nil {
		t.Fatal(err)
	}
	// A signal from someone else with the same interface is not ours.
	other := client(t)
	other.Emit("/test/obj", "test.Iface", "Changed", "s", "impostor")
	srv.Emit("/test/obj", "test.Iface", "Changed", "s", "hello")
	select {
	case s := <-got:
		if s != "hello" {
			t.Errorf("signal %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no signal")
	}
	pc := make(chan map[string]any, 1)
	cli.Subscribe(ctx, Match{Path: "/test/obj", Iface: "org.freedesktop.DBus.Properties", Member: "PropertiesChanged", Arg0: "test.Iface"}, func(m *Message) {
		vs, _ := m.Values()
		pc <- vs[1].(map[string]any)
	})
	srv.EmitPropertiesChanged("/test/obj", "test.Iface", map[string]any{"Volume": int32(3)}, nil)
	select {
	case m := <-pc:
		if m["Volume"] != int32(3) {
			t.Errorf("PropertiesChanged %v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no PropertiesChanged")
	}
	stop()

	srv.Close()
	if _, err := srv.Call(ctx, "test.Service", "/", "a.b", "C", ""); err != ErrClosed {
		t.Errorf("call after close: %v", err)
	}
}

func TestClientFiles(t *testing.T) {
	startBus(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv, cli := client(t), client(t)
	if !srv.Conn().CanPassFiles() {
		t.Skip("bus refuses file descriptors")
	}
	srv.Export("/fd", "test.FD", &Interface{Methods: map[string]Method{
		// Open returns the read end of a pipe holding "hello".
		"Open": {Out: "h", Call: func(*Message, []any) ([]any, error) {
			r, w, err := os.Pipe()
			if err != nil {
				return nil, err
			}
			w.WriteString("hello")
			w.Close()
			return []any{r}, nil // the Client closes r after replying
		}},
		// Write writes to the file it is given.
		"Write": {In: "hs", Call: func(_ *Message, a []any) ([]any, error) {
			f := a[0].(*os.File)
			defer f.Close()
			_, err := f.WriteString(a[1].(string))
			return nil, err
		}},
	}})
	vs, err := cli.Call(ctx, srv.Name(), "/fd", "test.FD", "Open", "")
	if err != nil {
		t.Fatal(err)
	}
	f := vs[0].(*os.File)
	b, _ := io.ReadAll(f)
	f.Close()
	if string(b) != "hello" {
		t.Errorf("read %q", b)
	}
	r, w, _ := os.Pipe()
	if _, err := cli.Call(ctx, srv.Name(), "/fd", "test.FD", "Write", "hs", w, "back"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	b, _ = io.ReadAll(r)
	if string(b) != "back" {
		t.Errorf("wrote %q", b)
	}
}
