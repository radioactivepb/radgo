package fontconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte(head + `<alias><family>sans-serif</family><prefer><family>A</family></prefer></alias></fontconfig>`))
	f.Add([]byte(head + `<match><test name="lang" compare="contains"><string>ja</string></test>
		<edit name="family" mode="prepend"><string>J</string></edit><edit name="hintstyle"><const>hintslight</const></edit></match>
		<match target="font"><test name="weight" compare="more"><int>100</int></test><edit name="antialias"><bool>false</bool></edit></match>
		<selectfont><rejectfont><glob>*.pcf*</glob></rejectfont></selectfont><dir prefix="xdg">fonts</dir></fontconfig>`))
	f.Add([]byte(head + `<alias><family>A</family><test name="family"><string>monospace</string></test><prefer><family>B</family></prefer></alias>
		<match><edit name="family" mode="delete_all"/><test name="family" qual="all"><string>x</string></test><edit name="family"><string>A</string></edit>
		<test name="family"><string>A</string></test><edit name="family" mode="delete"/></match>
		<match target="font"><test name="weight" target="pattern" qual="all"><int>200</int></test><edit name="rgba"><int>1</int></edit></match></fontconfig>`))
	if files, _ := filepath.Glob("/etc/fonts/conf.d/*.conf"); len(files) > 0 {
		for _, p := range files[:min(len(files), 8)] {
			if b, err := os.ReadFile(p); err == nil && len(b) < 64<<10 {
				f.Add(b)
			}
		}
	}
	pats := []Pattern{
		{Families: []string{"sans-serif"}},
		{Families: []string{"A", "monospace"}, Lang: "ja", Weight: 700, Slant: SlantItalic},
		{},
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := Parse("fuzz.conf", data)
		if c == nil {
			t.Fatal("nil Config")
		}
		if err != nil {
			return
		}
		for _, p := range pats {
			if n := len(c.Substitute(p)); n > maxValues+len(p.Families) {
				t.Fatalf("%d families", n)
			}
			_ = c.Rendering(p, "")
		}
		c.Rejected("/usr/share/fonts/x.ttf")
		c.Dirs()
		c.Skipped()
	})
}

func FuzzDesktopValues(f *testing.F) {
	f.Add("Cantarell 11")
	f.Add("Noto Sans,10,-1,5,400,0,0,0,0,0")
	f.Add("[General]\nfont=X,1\n")
	f.Fuzz(func(t *testing.T, s string) {
		parsePango(s)
		parseQFont(s)
		m := map[string]string{}
		parseKDEGeneral([]byte(s), m)
		var d Desktop
		kdeSettings(m, &d)
	})
}
