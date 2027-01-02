package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"git.radon.win/radon/radgo/radlib/app/update"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/widget/updateprompt"
	"git.radon.win/radon/radgo/radui/window"
)

func demoDialogs(g *gallery) widget.Widget {
	alert := widget.NewButton("Alert", func() {
		g.root.Alert("Saved", "Your notes are saved.", nil)
	})
	confirm := widget.NewButton("Confirm", func() {
		g.root.Confirm("Delete the note?", "It can't be brought back.", "Delete", "Keep",
			func(yes bool) { g.say(fmt.Sprint("Delete: ", yes)) })
	})
	prompt := widget.NewButton("Prompt", func() {
		g.root.Prompt("Rename", "New name", "notes.txt", "Rename",
			func(name string, ok bool) { g.say(fmt.Sprintf("%q %v", name, ok)) })
	})
	return widget.Row(alert, confirm, prompt)
}

func demoOwnDialog(g *gallery) widget.Widget {
	open := widget.NewButton("New folder…", func() {
		name := widget.NewTextField("")
		name.Validate = func(s string) error {
			if s == "" {
				return errors.New("The folder needs a name")
			}
			return nil
		}
		d := widget.NewDialog("New folder", widget.Form("Name", name))
		d.AddCancelButton("Cancel", nil)
		d.AddButton("Create", widget.ButtonPrimary, func() bool {
			if widget.ValidateAll(d) != nil {
				return false // stay open
			}
			g.say("Created " + name.Text())
			return true
		})
		g.root.ShowDialog(d)
	})
	open.AlignSelf = widget.AlignStart
	return open
}

func demoFileDialog(g *gallery) widget.Widget {
	open := widget.NewButton("Open…", func() {
		g.root.ShowFileDialog(window.FileDialog{
			Mode: window.OpenFiles, Title: "Open",
			Filters: []window.FileFilter{{Name: "Text", Patterns: []string{"*.txt", "*.md"}}},
		}, func(e window.FileDialogEvent) {
			if e.Err != nil {
				g.say(e.Err.Error())
				return
			}
			g.say(fmt.Sprintf("%d chosen", len(e.Paths)))
		})
	})
	save := widget.NewButton("Save as…", func() {
		g.root.ShowFileDialog(window.FileDialog{Mode: window.SaveFile, Name: "untitled.txt"},
			func(e window.FileDialogEvent) {
				if e.Err == nil && len(e.Paths) > 0 {
					g.say("Save to " + filepath.Base(e.Paths[0]))
				}
			})
	})
	return widget.Row(open, save)
}

func demoContextMenu(g *gallery) widget.Widget {
	field := widget.NewTextField("A field has its own menu")
	button := widget.NewButton("A file", nil)
	button.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{
			{Label: "Open", Action: func() { g.say("Open") }},
			{Label: "Rename", Icon: icon.Edit, Action: func() { g.say("Rename") }},
			widget.Sep(),
			{Label: "Delete", Icon: icon.Delete, Action: func() { g.say("Delete") }},
		}
	}
	return widget.Row(button, field)
}

func demoPopover(g *gallery) widget.Widget {
	var button *widget.Button
	button = widget.NewButton("Show details", func() {
		body := widget.Column(
			widget.NewHeading("Details"),
			widget.NewLabel("3 files, 12 kB"),
		).WithPadding(widget.Pad(12))
		button.ShowPopover(body, window.PopupBelow, func() { g.say("Closed") })
	})
	tip := widget.WithTooltip(widget.NewButton("Rest the pointer here", nil), "A tooltip says more")
	return widget.Row(button, tip)
}

func demoPalette(g *gallery) widget.Widget {
	commands := []widget.Command{
		{Title: "File: New", Shortcut: "Primary+N", Run: func() { g.say("New") }},
		{Title: "File: Save", Shortcut: "Primary+S", Run: func() { g.say("Save") }},
		{Title: "View: Zoom in", Run: func() { g.say("Zoom in") }},
	}
	open := widget.NewButton("Command palette…", func() {
		g.root.ShowCommandPalette(widget.NewCommandPalette(commands))
	})
	open.AlignSelf = widget.AlignStart
	return open
}

func demoShortcuts(g *gallery) widget.Widget {
	save := widget.NewAction("file.save", "Save", func() { g.say("Saved") })
	save.SetShortcuts("Primary+S")
	find := widget.NewAction("edit.find", "Find", func() { g.say("Find") })
	find.SetShortcuts("Primary+F")
	keys := widget.NewKeymap(save, find) // State() is what to save
	editor := widget.NewShortcutEditor(keys)
	editor.MinH, editor.MaxH = 180, 180
	return editor
}

func demoToasts(g *gallery) widget.Widget {
	row := widget.Row()
	row.Add(
		widget.NewButton("Toast", func() {
			row.ShowToast(widget.Toast{Text: "Copied", Icon: icon.Copy})
		}),
		widget.NewButton("With an action", func() {
			row.ShowToast(widget.Toast{Text: "Note moved to the bin",
				Action: "Undo", OnAction: func() { g.say("Undone") }})
		}),
		widget.NewButton("Stays", func() {
			row.ShowToast(widget.Toast{Text: "2 GB of disk left",
				Icon: icon.Warning, Duration: -1})
		}),
	)
	return row
}

func demoBanners(g *gallery) widget.Widget {
	info := widget.NewBanner(widget.BannerInfo, "A new version is available.")
	info.AddAction("See what changed", func() { g.say("Changes") })
	warn := widget.NewBanner(widget.BannerWarning, "You are offline.")
	badges := widget.Row(widget.NewBadge("new"), widget.NewCountBadge(12), widget.NewCountBadge(1000))
	return widget.Column(info, warn, badges)
}

func demoEmptyState(g *gallery) widget.Widget {
	empty := widget.NewEmptyState(icon.Folder, "No projects yet", "Projects you make show up here.")
	empty.SetAction("New project", func() { g.say("New project") })
	empty.MinH = 180
	return empty
}

func demoTasks(g *gallery) widget.Widget {
	view := widget.NewTaskView()
	start := widget.NewButton("Copy 20 files", func() {
		task := g.root.Go(nil, func(ctx context.Context, report func(widget.TaskProgress)) error {
			for i := range 20 { // off the UI goroutine
				report(widget.TaskProgress{Fraction: float64(i) / 20,
					Status: fmt.Sprintf("File %d of 20", i+1)})
				select {
				case <-time.After(150 * time.Millisecond):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}, &widget.TaskOptions{
			Name:   "Copying",
			OnDone: func(err error) { g.say(fmt.Sprint("Copy finished: ", err)) },
		})
		view.Add(task)
	})
	start.AlignSelf = widget.AlignStart
	return widget.Column(start, view)
}

func demoUpdate(g *gallery) widget.Widget {
	// A program gets its Release from update.Updater.Check.
	release := &update.Release{Manifest: update.Manifest{
		Version: "9.9.9",
		Notes:   "## What's new\n\n- Faster\n- Fewer bugs\n",
	}}
	open := widget.NewButton("Offer an update…", func() {
		flow := updateprompt.New(g.root, release, &updateprompt.Options{
			Install: func(ctx context.Context, progress func(done, total int64)) error {
				progress(1, 1) // a real one downloads and replaces the program
				return nil
			},
			Restart: func() error { g.say("Would restart now"); return nil },
		})
		flow.ShowDialog()
	})
	open.AlignSelf = widget.AlignStart
	return open
}
