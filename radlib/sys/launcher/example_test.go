package launcher_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/launcher"
)

// An unread count on a chat program's icon. hwnd is the main window's
// HWND on Windows (0 elsewhere).
func ExampleNew() {
	var hwnd uintptr
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	e, err := launcher.New(ctx, &launcher.Options{DesktopID: "org.example.Chat", Window: hwnd})
	if errors.Is(err, launcher.ErrUnavailable) {
		return // nothing to show it on; carry on without
	}
	if err != nil {
		fmt.Println(err)
		return
	}
	defer e.Close()
	e.SetCount(3)
	e.SetUrgent(true)
}

// A download's progress on the icon, taken away when it is done.
func ExampleEntry_SetProgress() {
	e, err := launcher.New(context.Background(), &launcher.Options{DesktopID: "org.example.Downloads"})
	if err != nil {
		return
	}
	defer e.Close()
	for done := 0; done <= 100; done += 10 {
		e.SetProgress(float64(done) / 100)
	}
	e.SetProgress(-1)
}
