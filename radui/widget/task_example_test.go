package widget_test

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Root.Go runs a copy off the UI goroutine. The status bar's TaskView
// shows its progress with a Cancel button, and OnDone reports the end
// on the UI goroutine. Closing the window cancels the copy.
func ExampleRoot_Go() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Copy", Width: 480, Height: 200},
	}, func(root *widget.Root) widget.Widget {
		status := widget.NewStatusBar()
		tasks := widget.NewTaskView()
		status.Add(tasks)
		copyFiles := func(ctx context.Context, report func(widget.TaskProgress)) error {
			const n = 50
			for i := range n {
				if err := ctx.Err(); err != nil {
					return err // cancelled
				}
				report(widget.TaskProgress{
					Fraction: float64(i) / n,
					Status:   fmt.Sprintf("Copying file %d of %d", i+1, n),
				})
				time.Sleep(50 * time.Millisecond) // the work
			}
			return nil
		}
		start := func() {
			t := root.Go(context.Background(), copyFiles, &widget.TaskOptions{
				Name: "Copying files",
				OnDone: func(err error) {
					if err != nil {
						status.SetText("Copy stopped: " + err.Error())
						return
					}
					status.SetText("Copied")
				},
			})
			tasks.Add(t)
		}
		return widget.Column(
			widget.Grow(widget.NewButton("Copy", start), 1),
			status,
		)
	})
	if err != nil {
		log.Print(err) // no display, or no UI font
	}
}

// A search that runs in the background as the user types. An earlier, slower
// search is cancelled by the next one and cannot put its results over the
// newer ones.
func ExampleLatestTask() {
	names := []string{"Ada", "Grace", "Linus", "Margaret"}
	build := func(root *widget.Root) widget.Widget {
		status := widget.NewLabel("")
		var search widget.LatestTask
		field := widget.NewSearchField("Filter", func(query string) {
			var found []string // this search's own
			search.Go(context.Background(), root, func(ctx context.Context, _ func(widget.TaskProgress)) error {
				for _, name := range names {
					if err := ctx.Err(); err != nil {
						return err // a newer search started
					}
					if strings.Contains(strings.ToLower(name), strings.ToLower(query)) {
						found = append(found, name)
					}
				}
				return nil
			}, &widget.TaskOptions{OnDone: func(err error) {
				if err != nil {
					status.SetText("Search failed: " + err.Error())
					return
				}
				status.SetText(fmt.Sprintf("%d found", len(found)))
			}})
		})
		return widget.Column(field, status)
	}
	_ = build // widget.RunApp(ctx, opt, build) in main
}

// A TaskView shows several tasks as one: how many run, their combined
// progress, and one Cancel button for all of them.
func ExampleTaskView() {
	var root *widget.Root // the window's Root
	download := func(name string) widget.TaskFunc {
		return func(ctx context.Context, report func(widget.TaskProgress)) error {
			report(widget.TaskProgress{Fraction: -1, Status: "Connecting to " + name})
			// ... fetch, reporting Fraction as bytes arrive ...
			return ctx.Err()
		}
	}
	view := widget.NewTaskView()
	view.Text = func(running []*widget.Task) string {
		return fmt.Sprintf("Downloading %d files", len(running))
	}
	if root != nil {
		for _, name := range []string{"a.zip", "b.zip", "c.zip"} {
			view.Add(root.Go(context.Background(), download(name), &widget.TaskOptions{Name: name}))
		}
	}
	_ = view
}
