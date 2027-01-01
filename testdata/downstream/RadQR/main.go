package main

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"log"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/qr"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func export(c *qr.Code, format string) ([]byte, error) {
	if format == "svg" {
		return []byte(c.SVG()), nil
	}
	var b bytes.Buffer
	err := png.Encode(&b, c.Image(8))
	return b.Bytes(), err
}

func build(r *widget.Root) widget.Widget {
	input := widget.NewTextArea()
	input.Placeholder = "Enter text or a URL"
	preview := widget.NewImage(nil)
	status := widget.NewStatusBar()
	var code *qr.Code
	save := func(format string) func() {
		return func() {
			snapshot := code
			if snapshot == nil {
				return
			}
			r.ShowFileDialog(window.FileDialog{Mode: window.SaveFile, Title: "Export " + strings.ToUpper(format), Name: "code." + format}, func(e window.FileDialogEvent) {
				if e.Err == window.ErrDialogCancelled {
					return
				}
				if e.Err != nil {
					r.Alert("Export failed", e.Err.Error(), nil)
					return
				}
				if len(e.Paths) == 0 {
					return
				}
				path := e.Paths[0]
				if !strings.EqualFold(filepath.Ext(path), "."+format) {
					r.Alert("Check file name", "Choose a file ending in ."+format, nil)
					return
				}
				data, err := export(snapshot, format)
				if err == nil {
					err = atomicfile.WriteFile(path, data, nil)
				}
				if err != nil {
					r.Alert("Export failed", err.Error(), nil)
					return
				}
				status.SetText("Saved " + path)
			})
		}
	}
	raster := widget.NewPrimaryButton("Export PNG", save("png"))
	vector := widget.NewButton("Export SVG", save("svg"))
	levels := widget.NewSegmentedControl(nil, "L", "M", "Q", "H")
	levels.Select(1)
	update := func(s string) {
		code = nil
		msg := "Enter text to generate a code"
		if s != "" {
			enc := qr.Encoder{Level: qr.Level(levels.Selected()), KeepLevel: true, ECI: true}
			var err error
			code, err = enc.Encode([]byte(s))
			if err != nil {
				msg = err.Error()
			}
		}
		raster.SetDisabled(code == nil)
		vector.SetDisabled(code == nil)
		if code == nil {
			preview.SetImage(nil)
		} else {
			preview.SetImage(code.Image(max(2, 480/(code.Size+2*qr.QuietZone))))
			msg = fmt.Sprintf("%d bytes    ·    Version %d    ·    %d × %d modules    ·    Correction %s", len(s), code.Version, code.Size, code.Size, code.Level)
		}
		status.SetText(msg)
	}
	input.OnChange = update
	levels.OnChange = func(int) { update(input.Text()) }
	input.SetText("https://git.radon.win/radon/radgo")
	r.Post(input.Focus)
	return widget.Column(widget.NewToolbar(widget.NewLabel("Error correction"), levels, widget.NewSpacer(), vector, raster),
		widget.Grow(widget.Padded(widget.PadXY(12, 12), preview), 1),
		widget.Padded(widget.PadXY(12, 8), widget.WithSize(input, 0, 92)), status)
}
func main() {
	if err := widget.RunApp(context.Background(), &widget.AppOptions{Window: window.Options{Title: "RadQR", Width: 640, Height: 680}}, build); err != nil {
		log.Fatal(err)
	}
}
