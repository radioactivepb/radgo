package a11y_test

// TestWinUIATableE2E shows a real widget.Table in a window and reads it
// with a real UIA client (radgo #65): the Scroll, Grid, GridItem, Table
// and TableItem patterns, the cells, and a scroll the client asks for.
// It runs only with RADUI_E2E=1, on Windows:
//
//	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o a11y-amd64.exe ./a11y
//	set RADUI_E2E=1
//	a11y-amd64.exe -test.v -test.run TestWinUIATableE2E

import (
	"context"
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func TestWinUIATableE2E(t *testing.T) {
	a11y.NeedUIA(t)
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "radui UIA table E2E", Width: 420, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	theme, err := widget.NewTheme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	const rows = 200
	r := widget.NewRoot(w, theme)
	r.SetContent(widget.NewTable([]widget.TableColumn{{Title: "Name"}, {Title: "Size"}}, rows, func(row, col int) string {
		return fmt.Sprintf("%s %d", [...]string{"row", "size"}[col], row)
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	acc, err := widget.OpenAccess(ctx, app, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer acc.Close()
	acc.Add(r)

	done := a11y.UIATableClient(w.Native(), rows)
	end := time.Now().Add(40 * time.Second)
	for {
		for ev := range app.PollTimeout(10 * time.Millisecond) {
			if err := r.Step(ev); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
		select {
		case res := <-done:
			for _, l := range res.Log {
				t.Log(l)
			}
			for _, f := range res.Failures {
				t.Error(f)
			}
			return
		default:
		}
		if time.Now().After(end) {
			t.Fatal("the UIA client did not finish in 40 s")
		}
	}
}
