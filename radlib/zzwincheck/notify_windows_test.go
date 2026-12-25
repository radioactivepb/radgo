package zzwincheck

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/notify"
)

func square(size int, c color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

// TestNotifyBalloon sends one notification through the balloon backend,
// which writes nothing to the registry, and withdraws it. (The toast
// backend has been tried by hand and would register an app ID.)
func TestNotifyBalloon(t *testing.T) {
	isolated(t, 2*time.Minute, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		n, err := notify.New(ctx, &notify.Options{AppName: "radgo zzwincheck", Backend: notify.Balloon})
		if err != nil {
			t.Fatal("New:", errText(err))
		}
		defer within(t, 20*time.Second, "Notifier.Close", func() { n.Close() })
		caps, err := n.Capabilities(ctx)
		t.Logf("backend %q, capabilities %q, err %s", n.Backend(), caps, errText(err))

		id, err := n.Send(ctx, notify.Notification{
			Title: "radgo check", Body: "This notification is withdrawn in a moment.",
			Image: square(32, color.NRGBA{R: 0x20, G: 0x80, B: 0xe0, A: 0xff}), Silent: true,
		})
		t.Logf("Send: id %q, err %s", id, errText(err))
		if err != nil {
			t.Fatal("Send failed")
		}
		closed := false
		events := func(d time.Duration) {
			timer := time.After(d)
			for {
				select {
				case e, ok := <-n.Events():
					if !ok {
						return
					}
					t.Logf("  event action=%q closed=%v reason=%d", e.Action, e.Closed, e.Reason)
					closed = closed || e.Closed
				case <-timer:
					return
				}
			}
		}
		events(2 * time.Second)
		err = n.Withdraw(ctx, id)
		t.Logf("Withdraw: %s", errText(err))
		if err != nil && !(closed && errors.Is(err, notify.ErrUnknownID)) {
			t.Error("Withdraw:", errText(err))
		}
		events(time.Second)
	})
}
