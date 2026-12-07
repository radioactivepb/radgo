package text

import (
	"errors"
	"strings"

	"git.radon.win/radon/radlib-go/font/sysfont"
)

// SystemFonts loads the platform's default sans-serif UI font closest to
// weight (400 regular, 700 bold), followed by installed fallback fonts
// with wide coverage, ready for NewFace. It scans the font directories on
// every call, so call it once and keep the result.
func SystemFonts(weight int) ([]*Font, error) {
	all := sysfont.Scan()
	if len(all) == 0 {
		return nil, errors.New("text: no fonts installed")
	}
	var out []*Font
	var used []string
	load := func(fams []string) {
		f, ok := sysfont.Match(all, fams, weight, false)
		if !ok {
			return
		}
		for _, u := range used {
			if strings.EqualFold(u, f.Family) {
				return
			}
		}
		fo, err := Open(f.Path, f.Index)
		if err != nil {
			return
		}
		used = append(used, f.Family)
		out = append(out, fo)
	}
	load(sysfont.SansSerif())
	// Fallbacks with wide character coverage.
	for _, fam := range []string{"DejaVu Sans", "Noto Sans", "Liberation Sans", "Arial Unicode MS", "Arial"} {
		load([]string{fam})
	}
	if len(out) == 0 {
		load(sysfont.Families(all))
	}
	if len(out) == 0 {
		return nil, errors.New("text: no usable font found")
	}
	return out, nil
}
