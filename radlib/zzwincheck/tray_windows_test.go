package zzwincheck

import (
	"context"
	"image/color"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/tray"
	"git.radon.win/radon/radgo/radui/window"
)

// TestTrayIconMenuBadge makes a tray icon with a menu, changes it, puts a
// badge on the app's task bar button and removes all of it. Nobody
// clicks, so the menu's callbacks do not run.
func TestTrayIconMenuBadge(t *testing.T) {
	isolated(t, 3*time.Minute, func(t *testing.T) {
		needDesktop(t)
		runApp(t, window.Options{Title: "zzwincheck tray", Width: 420, Height: 200}, func(*widget.Root) widget.Widget {
			return widget.NewLabel("tray check")
		}, func(root *widget.Root, ui uiCall) {
			time.Sleep(time.Second) // the window and its task bar button
			var tr *tray.Tray
			var badge *tray.Badge
			var err error
			// step runs f on the UI goroutine and reports its error.
			step := func(what string, f func() error) bool {
				t.Log("calling", what)
				if !ui(what, func() { err = f() }) {
					return false
				}
				t.Logf("%s: %s", what, errText(err))
				if err != nil {
					t.Errorf("%s: %s", what, errText(err))
				}
				time.Sleep(500 * time.Millisecond)
				return err == nil
			}
			checked := true
			nop := func() {}
			items := []*widget.MenuItem{
				{Label: "Show", Action: nop},
				{Label: "Muted_underscore", Action: nop, Checked: &checked},
				widget.Sep(),
				{Label: "More", Submenu: []*widget.MenuItem{{Label: "Off", Disabled: true}}},
				{Label: "Quit", Action: nop},
			}
			if !step("tray.New", func() error {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				tr, err = tray.New(ctx, root, &tray.Options{
					ID: "win.radon.zzwincheck", Title: "zzwincheck", Tooltip: "radgo zzwincheck",
					Image: square(64, color.NRGBA{G: 0xa0, B: 0x40, A: 0xff}), Menu: items,
				})
				return err
			}) {
				return
			}
			defer step("Tray.Close", func() error { return tr.Close() })
			step("change tooltip, image, status and menu", func() error {
				tr.SetTooltip("changed")
				tr.SetImage(square(32, color.NRGBA{R: 0xe0, A: 0xff}), false)
				tr.SetAttention("", square(32, color.NRGBA{B: 0xff, A: 0xff}))
				tr.SetStatus(tray.NeedsAttention)
				checked = false
				tr.SetMenu(append(items[:len(items):len(items)], &widget.MenuItem{Label: "Added", Action: nop}))
				tr.Update()
				return nil
			})
			step("hide and show the icon", func() error {
				tr.SetStatus(tray.Passive)
				tr.SetStatus(tray.Active)
				return nil
			})
			if step("tray.NewBadge", func() error {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				badge, err = tray.NewBadge(ctx, root, nil)
				return err
			}) {
				step("Badge.SetCount(5)", func() error { return badge.SetCount(5) })
				step("Badge.SetProgress(0.5)", func() error { return badge.SetProgress(0.5) })
				step("Badge.SetUrgent(true)", func() error { return badge.SetUrgent(true) })
				step("Badge.SetUrgent(false)", func() error { return badge.SetUrgent(false) })
				step("Badge.Close", func() error { return badge.Close() })
			}
		})
	})
}
