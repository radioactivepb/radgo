package dwg

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// TestCalibrationFiles writes the files for the black-box check in
// AutoCAD (or the ODA viewer) that settles what the spec leaves open;
// see PROVENANCE.md, "Open items". It runs only with DWG_CALIBRATE set
// to an output directory:
//
//	DWG_CALIBRATE=/tmp/dwgcal go test ./cad/dwg -run Calibration
func TestCalibrationFiles(t *testing.T) {
	dir := os.Getenv("DWG_CALIBRATE")
	if dir == "" {
		t.Skip("set DWG_CALIBRATE to an output directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Lineweights: line i (and layer LWii) carries raw code i.
	d := &drawing.Drawing{Units: drawing.Millimeters, Max: drawing.Point{X: 200, Y: 330}}
	for i := 0; i < 32; i++ {
		name := fmt.Sprintf("LW%02d", i)
		d.EnsureLayer(name, drawing.Color{R: 255, G: 255, B: 255})
		y := float64(320 - 10*i)
		d.Entities = append(d.Entities,
			&drawing.Line{Style: drawing.Style{Layer: name, ACI: 7}, P1: drawing.Point{X: 40, Y: y}, P2: drawing.Point{X: 190, Y: y}},
			&drawing.Text{Style: drawing.Style{Layer: name, ACI: 7}, Insert: drawing.Point{X: 5, Y: y - 1.5}, Height: 3, Value: fmt.Sprintf("code %d", i)},
		)
	}
	// A layer-only check: a line on each layer with lineweight ByLayer.
	for i := 0; i < 32; i++ {
		name := fmt.Sprintf("LW%02d", i)
		d.Entities = append(d.Entities, &drawing.Circle{Style: drawing.Style{Layer: name, ACI: 2, Lineweight: drawing.LineweightByLayer}, Center: drawing.Point{X: 30, Y: float64(320 - 10*i)}, Radius: 3})
	}
	// One of each entity type and a solid hatch with a hole.
	for _, e := range sample().Entities {
		d.Entities = append(d.Entities, e)
	}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.EnsureLayer("TEXT", drawing.Color{G: 255})
	d.EnsureLinetype(drawing.Linetype{Name: "DASHED", Description: "Dashed", Pattern: []float64{0.5, -0.25}})
	d.EnsureTextStyle(drawing.TextStyle{Name: "P2C_Arial", FontFile: "arial.ttf", Family: "Arial", Bold: true})
	lines := 64 // the first 64 entities are the code lines and labels
	lw := func(i int) (byte, bool) {
		if i < lines && i%2 == 0 {
			return byte(i / 2), true
		}
		return 0, false
	}
	layerLw := func(name string) (int, bool) {
		var n int
		if _, err := fmt.Sscanf(name, "LW%02d", &n); err == nil {
			return n, true
		}
		return 0, false
	}

	with := func(f func(*fileLayout)) fileLayout { l := defaultLayout; f(&l); return l }
	noHatch := &drawing.Drawing{Units: d.Units, Max: d.Max, Layers: d.Layers, Linetypes: d.Linetypes, TextStyles: d.TextStyles}
	for _, e := range d.Entities {
		if _, ok := e.(*drawing.Hatch); !ok {
			noHatch.Entities = append(noHatch.Entities, e)
		}
	}
	variants := []struct {
		file string
		d    *drawing.Drawing
		lay  fileLayout
	}{
		{"A_default.dwg", d, defaultLayout},
		{"B_second_header.dwg", d, with(func(l *fileLayout) { l.secondHeader = true })},
		{"C_objmap_crc_seed0.dwg", d, with(func(l *fileLayout) { l.objMapSeed = 0 })},
		{"D_classes_crc_seed0.dwg", d, with(func(l *fileLayout) { l.classesSeed = 0 })},
		{"E_no_preview.dwg", d, with(func(l *fileLayout) { l.imageSize = -1 })},
		{"F_preview_size37.dwg", d, with(func(l *fileLayout) { l.imageSize = 37 })},
		{"G_layer_bit2_clear.dwg", d, with(func(l *fileLayout) { l.layerOnBits = 0 })},
		{"H_layer_extra_handle.dwg", d, with(func(l *fileLayout) { l.layerUnknownHandle = true })},
		{"I_no_hatch.dwg", noHatch, defaultLayout},
		{"J_mline_ltindex1.dwg", d, with(func(l *fileLayout) { l.mlineLtIndex = 1 })},
	}
	for _, v := range variants {
		lay := v.lay
		lay.entityLw, lay.layerLw = lw, layerLw
		b, err := build(v.d, lay)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, v.file), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	notes := calibrationNotes
	if err := os.WriteFile(filepath.Join(dir, "CALIBRATION.txt"), []byte(notes), 0o644); err != nil {
		t.Fatal(err)
	}
}

const calibrationNotes = `DWG CALIBRATION FILES (radlib-go cad/dwg, R2000 format)
=======================================================

What this is
------------
These ten small drawings were written by a new DWG writer that was built
only from the Open Design Alliance's published DWG specification. The
specification leaves a few values open. Each file below differs from
A_default.dwg in exactly one of those values. What AutoCAD does with
each file tells us which value is right. Nothing here can harm your
machine; the files only contain lines, circles, text and a filled shape.

What to open them in
--------------------
AutoCAD (any version from 2000 on) is best. If you have no AutoCAD, use
the free "ODA File Viewer" from opendesign.com. Please write down which
program and version you used.

Step 1: open every file (about 10 minutes)
------------------------------------------
For each file, open it and write down ONE of:
  OK       - it opened with no message at all
  RECOVER  - AutoCAD said the drawing needs recovery or is damaged
             (write down the message text)
  FAIL     - it would not open (write down the message text)
Then, if it opened, type AUDIT, answer N (do not fix), and copy the last
lines of the report (how many errors were found).

  File                       What is different from A
  B_second_header.dwg        has a "second file header" (A has none)
  A_default.dwg              the writer's current choices
  C_objmap_crc_seed0.dwg     a checksum in the object index computed another way
  D_classes_crc_seed0.dwg    a checksum in the class list computed another way
  E_no_preview.dwg           no thumbnail area at all
  F_preview_size37.dwg       the empty thumbnail area's size counted another way
  G_layer_bit2_clear.dwg     one layer setting bit flipped
  H_layer_extra_handle.dwg   one extra (empty) reference in every layer
  I_no_hatch.dwg             the same drawing without the filled shape
  J_mline_ltindex1.dwg       one value in the multiline style changed

Please do B_second_header.dwg and A_default.dwg first. If A gives
RECOVER or FAIL, still try all the others: one of them may open cleanly,
and that tells us which value to change.

Step 2: details, in A_default.dwg (or in any file that opened OK)
------------------------------------------------------------------
1. Lineweights. Type LWDISPLAY and set it to ON. On the left are lines
   labelled "code 0" to "code 31". Click each line and read "Lineweight"
   in the Properties palette (Ctrl+1). Write one row per code, like:
       code 0: 0.00 mm      code 1: 0.05 mm   ...   code 29: ByLayer
   (values can be a size in mm, ByLayer, ByBlock or Default; write
   exactly what is shown, even if it looks odd or is blank).
2. Layers. Open the Layer Properties Manager (type LAYER). For layers
   LW00 to LW31 write down the Lineweight column, and for any one layer
   whether it is On (light bulb) and set to Plot (printer icon).
   Also note whether the small yellow circles next to the lines are
   visible at all.
3. The small red filled square at the drawing origin (0,0; it is 1 unit
   wide, so zoom in on the bottom left corner) should have a hole with a
   rounded side in it. Write: filled with hole / filled without hole / not
   filled / missing.
4. Text: is "MOTOR M1 480V ..." shown in a bold Arial-like font, and is
   "TB1-14" turned upright (rotated 90 degrees)? Type STYLE and write the
   font shown for the styles Standard and P2C_Arial.
5. Type MLSTYLE and write what the style "Standard" shows (number of
   elements, their offsets and linetypes), or any error.
6. Click the "Layout1" tab at the bottom and write whether it opens.

Send the notes back to whoever passed you these files. Thank you!
`
