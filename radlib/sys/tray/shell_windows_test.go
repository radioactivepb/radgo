//go:build windows

package tray

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
	"time"
)

// TestWindowsTray puts a real icon in the notification area for a moment
// and takes it away again. It skips with -short and without a taskbar.
func TestWindowsTray(t *testing.T) {
	if testing.Short() {
		t.Skip("shows a real tray icon")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for i := range img.Pix {
		img.Pix[i] = 0xFF
	}
	img.SetNRGBA(4, 4, color.NRGBA{255, 0, 0, 255})
	tr, err := New(ctx, &Options{Title: "radlib test", Image: img, Menu: []*MenuItem{{Label: "_Test"}}})
	if errors.Is(err, ErrUnavailable) {
		t.Skip("no taskbar")
	}
	if err != nil {
		t.Fatal(err)
	}
	tr.SetTooltip("radlib tray test")
	tr.SetStatus(NeedsAttention)
	tr.SetMenu([]*MenuItem{{Label: "Other", Check: Checkbox}})
	tr.SetIcon("")
	tr.SetStatus(Passive)
	done := make(chan struct{})
	go func() { tr.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close hangs")
	}
	tr.SetTooltip("after close") // dropped, no panic
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
}
