package rtf

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func FuzzRead(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.rtf")
	for _, name := range files {
		if data, err := os.ReadFile(name); err == nil && len(data) < 20000 {
			f.Add(data)
		}
	}
	for _, s := range []string{
		`{\rtf1\ansi{\fonttbl{\f0\fcharset128 M;}}\f0 \'93\'fa\par}`,
		`{\rtf1 {\field{\*\fldinst HYPERLINK "x"}{\fldrslt y}}}`,
		`{\rtf1 a{\footnote b{\*\footnote c}}}`,
		`{\rtf1 \trowd\clvmgf\cellx1\clmrg\cellx2\intbl a\cell b\cell\row c}`,
		`{\rtf1 {\pict\pngblip\bin4 abcd}{\shp{\*\shpinst{\sp{\sn pib}{\sv {\pict\jpegblip ff}}}}}}`,
		`{\rtf1\uc2 \u-10240\u-9216 ab唵7??嚃2}`,
		`{\rtf1` + listTable + `\pard\ls1\ilvl5 x\par\pard{\*\pn\pnlvlbody}y}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := Read(bytes.NewReader(data), nil)
		if err != nil {
			return
		}
		d.Text()
		d.Markdown(nil)
		if err := d.Write(new(bytes.Buffer)); err != nil {
			t.Errorf("Write: %v", err)
		}
	})
}
