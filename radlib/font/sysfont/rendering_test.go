package sysfont

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/font/fontconfig"
)

const renderConf = `<fontconfig>
<match target="pattern"><edit name="antialias" mode="assign"><bool>true</bool></edit>
  <edit name="rgba" mode="assign"><const>bgr</const></edit>
  <edit name="hintstyle" mode="assign"><const>hintfull</const></edit></match>
<match target="pattern"><test name="lang" compare="contains"><string>ja</string></test>
  <edit name="hinting" mode="assign"><bool>false</bool></edit></match>
<match target="font"><test name="family"><string>monospace</string></test>
  <edit name="lcdfilter" mode="assign"><const>lcdlight</const></edit></match>
</fontconfig>`

func TestRendering(t *testing.T) {
	c, err := fontconfig.Parse("/etc/fonts/fonts.conf", []byte(renderConf))
	if err != nil {
		t.Fatal(err)
	}
	base := fontconfig.Rendering{Antialias: fontconfig.On, HintStyle: fontconfig.HintFull, Subpixel: fontconfig.SubpixelBGR}
	mono := base
	mono.LCDFilter = fontconfig.LCDLight
	ja := base
	ja.Hinting = fontconfig.Off
	// The desktop's fields win; the rest come from fontconfig.
	desk := &fontconfig.Desktop{Rendering: fontconfig.Rendering{HintStyle: fontconfig.HintSlight, Subpixel: fontconfig.SubpixelRGB}}
	mixed := fontconfig.Rendering{Antialias: fontconfig.On, HintStyle: fontconfig.HintSlight, Subpixel: fontconfig.SubpixelRGB}
	for _, tc := range []struct {
		name, family, lang string
		c                  *fontconfig.Config
		d                  *fontconfig.Desktop
		want               fontconfig.Rendering
	}{
		{"fontconfig only", "system-ui", "en-us", c, &fontconfig.Desktop{}, base},
		{"rule for the family", "monospace", "en-us", c, &fontconfig.Desktop{}, mono},
		{"rule for the locale", "system-ui", "ja-jp", c, &fontconfig.Desktop{}, ja},
		{"no family", "", "en-us", c, &fontconfig.Desktop{}, base},
		{"desktop first", "system-ui", "en-us", c, desk, mixed},
		{"desktop only", "system-ui", "en-us", &fontconfig.Config{}, desk, desk.Rendering},
		{"nothing set", "system-ui", "en-us", &fontconfig.Config{}, &fontconfig.Desktop{}, fontconfig.Rendering{}},
	} {
		useSettings(t, tc.c, tc.d, tc.lang)
		if got := rendering("linux", tc.family); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	// Systems without fontconfig: nothing, whatever the loaders hold.
	useSettings(t, c, desk, "en-us")
	for _, goos := range []string{"darwin", "ios", "windows", "android"} {
		if got := rendering(goos, "monospace"); got != (fontconfig.Rendering{}) {
			t.Errorf("%s: got %q", goos, got)
		}
	}
}
