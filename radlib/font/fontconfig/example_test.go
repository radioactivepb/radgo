package fontconfig_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/font/fontconfig"
)

// Find what "sans-serif" means for Japanese text, and how to render it,
// from a configuration read from bytes. Load(nil) reads the system's.
func ExampleConfig_Substitute() {
	cfg, err := fontconfig.Parse("fonts.conf", []byte(`<fontconfig>
  <alias><family>sans-serif</family><prefer><family>Noto Sans</family></prefer></alias>
  <match>
    <test name="lang" compare="contains"><string>ja</string></test>
    <test name="family"><string>sans-serif</string></test>
    <edit name="family" mode="prepend"><string>Noto Sans CJK JP</string></edit>
  </match>
  <match target="pattern"><edit name="hintstyle" mode="append"><const>hintslight</const></edit></match>
</fontconfig>`))
	if err != nil {
		fmt.Println(err)
		return
	}
	p := fontconfig.Pattern{Families: []string{"sans-serif"}, Lang: "ja_JP.UTF-8"}
	fmt.Println(cfg.Substitute(p))
	fmt.Println(cfg.Rendering(p, "Noto Sans CJK JP"))
	// Output:
	// [Noto Sans Noto Sans CJK JP sans-serif]
	// hintstyle=slight
}

// Read the user's configuration and print the font directories it adds.
func ExampleLoad() {
	cfg, err := fontconfig.Load(nil)
	if err != nil && !errors.Is(err, fontconfig.ErrTooLarge) {
		fmt.Println(err)
		return
	}
	for _, d := range cfg.Dirs() {
		fmt.Println(d)
	}
}

// Read the UI font the user chose in GNOME's or KDE's settings.
func ExampleReadDesktop() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d, err := fontconfig.ReadDesktop(ctx, nil)
	if err != nil {
		fmt.Println("no desktop settings:", err)
		return
	}
	fmt.Printf("%s %g pt (from %s)\n", d.UI.Family, d.UI.Size, d.Source)
}
