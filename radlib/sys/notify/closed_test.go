//go:build unix && !darwin

package notify

import (
	"context"
	"errors"
	"testing"
)

func TestAfterClose(t *testing.T) {
	startBus(t)
	newFakeServer(t)
	ctx := context.Background()
	n, err := New(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	n.Close()
	_, serr := n.Send(ctx, Notification{Title: "x"})
	_, cerr := n.Capabilities(ctx)
	for _, err := range []error{serr, cerr, n.Withdraw(ctx, "x")} {
		if !errors.Is(err, ErrClosed) {
			t.Errorf("got %v, want ErrClosed", err)
		}
	}
}
