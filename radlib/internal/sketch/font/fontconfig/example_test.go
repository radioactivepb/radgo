package fontconfig_test

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/sketch/font/fontconfig"
)

// Find what "serif" means for Japanese text on this machine. No Output
// line yet: the package is a sketch (see font/fontset/DESIGN.md).
func ExampleConfig_Substitute() {
	cfg, err := fontconfig.Load(nil)
	if err != nil && !errors.Is(err, fontconfig.ErrLimit) {
		fmt.Println(err)
		return
	}
	fmt.Println(cfg.Substitute(fontconfig.Pattern{Families: []string{"serif"}, Lang: "ja"}))
}
