// Package testtheme makes widget themes from the bundled test fonts
// (internal/testfont) for tests outside package widget, which cannot
// use widget's own test helper. Tests only.
package testtheme

import (
	"git.radon.win/radon/radui-go/v2/internal/testfont"
	"git.radon.win/radon/radui-go/v2/widget"
)

// New is widget.NewTheme with the bundled test fonts instead of the
// machine's, so results do not depend on the fonts installed.
func New(s widget.Scheme) (*widget.Theme, error) {
	fs, err := testfont.Fonts()
	if err != nil {
		return nil, err
	}
	return widget.NewThemeFonts(s, fs.Regular, fs.Bold, fs.Mono).
		WithFonts(widget.Italic, fs.Italic).WithFonts(widget.BoldItalic, fs.BoldItalic), nil
}
