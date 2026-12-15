//go:build linux

package keyring

import (
	"testing"

	"git.radon.win/radon/radlib-go/sys/dbus"
)

// A method reply sent by another client on the bus, with the serial of a
// pending call, is not taken as the service's answer (#237).
func TestForgedReplyIgnored(t *testing.T) {
	f := newFake(t, func(f *fakeService) {
		f.hold = ifCollection + ".SearchItems"
		f.held = make(chan struct{}, 1)
		f.release = make(chan struct{})
	})
	ctx := testCtx(t)
	kr := openFake(t, nil)
	if err := kr.SetPassword(ctx, "svc", "ada", "hunter2"); err != nil {
		t.Fatal(err)
	}
	evilConn, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	evil := dbus.NewClient(evilConn)
	defer evil.Close()

	type result struct {
		items []Item
		err   error
	}
	done := make(chan result, 1)
	go func() {
		items, err := kr.Search(ctx, map[string]string{"service": "svc"})
		done <- result{items, err}
	}()
	<-f.held
	kr.mu.Lock()
	var serials []uint32
	for s := range kr.replies {
		serials = append(serials, s)
	}
	kr.mu.Unlock()
	if len(serials) != 1 {
		t.Fatalf("pending calls %v, want the one SearchItems", serials)
	}
	if err := evilConn.ReplyValues(&dbus.Message{Serial: serials[0], Sender: kr.bus.Name}, "ao", []string{"/forged"}); err != nil {
		t.Fatal(err)
	}
	// A call to the bus from the same connection returns only after the bus
	// has passed the forged reply on, so it reaches the keyring before the
	// service's real one.
	if _, err := evil.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetId", ""); err != nil {
		t.Fatal(err)
	}
	close(f.release)
	r := <-done
	if r.err != nil || len(r.items) != 1 || r.items[0].Path == "/forged" || r.items[0].Attributes["username"] != "ada" {
		t.Fatalf("Search = %+v, %v; want the service's one item", r.items, r.err)
	}
}
