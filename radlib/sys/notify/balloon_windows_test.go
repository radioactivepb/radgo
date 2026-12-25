//go:build windows

package notify

import (
	"context"
	"testing"
	"time"
)

// TestWindowsBalloon shows a silent balloon and withdraws it. It skips
// with -short and without a taskbar.
func TestWindowsBalloon(t *testing.T) {
	if testing.Short() {
		t.Skip("shows a real notification")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	n, err := New(ctx, &Options{AppName: "radlib test"})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if n.Backend() != Balloon {
		t.Fatal(n.Backend())
	}
	id, err := n.Send(ctx, Notification{Title: "radlib test", Body: "withdrawn at once", Silent: true})
	if err == ErrUnavailable {
		t.Skip("no taskbar")
	}
	if err != nil {
		t.Fatal(err)
	}
	// A busy shell may hide the balloon before it can be withdrawn. Then
	// the id is gone, and the close event says that the shell did it.
	want := ClosedWithdrawn
	switch err := n.Withdraw(ctx, id); err {
	case nil:
	case ErrUnknownID:
		t.Log("the shell hid the balloon first")
		want = ClosedUnknown
	default:
		t.Fatal(err)
	}
	select {
	case ev := <-n.Events():
		if ev.ID != id || !ev.Closed || ev.Reason != want {
			t.Fatalf("%+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("no close event")
	}
	if err := n.Withdraw(ctx, id); err != ErrUnknownID {
		t.Fatal(err)
	}
}
