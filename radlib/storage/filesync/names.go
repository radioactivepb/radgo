package filesync

import (
	"fmt"
	"strings"
)

// windowsName returns an error matching ErrName for a name that Windows
// cannot hold, or would take for something else: "a:b" is a hidden stream
// of the file "a", "CON" the console, and "a." the same as "a".
func windowsName(name string) error {
	for i := 0; i < len(name); i++ {
		if c := name[i]; c < 32 || strings.IndexByte(`<>:"/\|?*`, c) >= 0 {
			return fmt.Errorf("%w: %q has the character %q", ErrName, name, c)
		}
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return fmt.Errorf("%w: %q ends in a dot or space", ErrName, name)
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return fmt.Errorf("%w: %q is a device", ErrName, name)
	}
	for _, dev := range []string{"COM", "LPT"} {
		if n, ok := strings.CutPrefix(stem, dev); ok && (len(n) == 1 && n[0] >= '0' && n[0] <= '9' || n == "¹" || n == "²" || n == "³") {
			return fmt.Errorf("%w: %q is a device", ErrName, name)
		}
	}
	return nil
}

// isShortName reports whether a name may be one of those that Windows makes
// up for old programs: "LONGFI~1.TXT" finds "Long file name.txt".
func isShortName(name string) bool {
	stem, ext, _ := strings.Cut(name, ".")
	i := strings.LastIndexByte(stem, '~')
	if i < 1 || i == len(stem)-1 || len(stem) > 8 || len(ext) > 3 {
		return false
	}
	return strings.Trim(stem[i+1:], "0123456789") == ""
}
