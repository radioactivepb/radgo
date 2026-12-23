//go:build windows

package winshell

import (
	"context"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
)

// TestWindowAppID sets, reads and removes a hidden window's ID.
func TestWindowAppID(t *testing.T) {
	w, err := Start(0, func(uint32, uintptr, uintptr) (uintptr, bool) { return 0, false })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close(nil)
	th, err := wincom.StartThread(true)
	if err != nil {
		t.Fatal(err)
	}
	defer th.Close()
	for _, want := range []string{"win.radon.radlib.test.winshell", ""} {
		var got string
		err := th.Run(context.Background(), func() error {
			if err := SetWindowAppID(w.HWND(), want); err != nil {
				return err
			}
			var err error
			got, err = WindowAppID(w.HWND())
			return err
		})
		if err != nil || got != want {
			t.Errorf("window ID %q, %v, want %q", got, err, want)
		}
	}
}
