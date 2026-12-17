package sysfont

import (
	"context"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radlib-go/v2/font/fontconfig"
)

// desktopTimeout bounds the one-time read of the desktop's settings.
const desktopTimeout = 2 * time.Second

// usesFontconfig reports whether fontconfig is the platform's font
// configuration (Linux and the BSDs; not macOS, iOS, Windows or Android).
func usesFontconfig(goos string) bool {
	switch goos {
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly", "illumos", "solaris":
		return true
	}
	return false
}

// The user's settings are read once per process, on first use. The
// loaders are variables for tests.
var (
	cfgOnce  sync.Once
	cfg      *fontconfig.Config
	deskOnce sync.Once
	desk     *fontconfig.Desktop

	loadConfig = func() *fontconfig.Config {
		if !usesFontconfig(runtime.GOOS) {
			return &fontconfig.Config{}
		}
		c, _ := fontconfig.Load(nil) // on ErrTooLarge, what was read
		return c
	}
	loadDesktop = func() *fontconfig.Desktop {
		if !usesFontconfig(runtime.GOOS) {
			return &fontconfig.Desktop{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), desktopTimeout)
		defer cancel()
		d, _ := fontconfig.ReadDesktop(ctx, nil) // never nil; empty when unavailable
		return d
	}
	localeLang = func() string {
		for _, k := range []string{"FC_LANG", "LC_ALL", "LC_CTYPE", "LANG"} {
			if v := os.Getenv(k); v != "" {
				v, _, _ = strings.Cut(v, ":")
				return fontconfig.NormalizeLang(v)
			}
		}
		return ""
	}
)

func userConfig() *fontconfig.Config {
	cfgOnce.Do(func() { cfg = loadConfig() })
	return cfg
}

func userDesktop() *fontconfig.Desktop {
	deskOnce.Do(func() { desk = loadDesktop() })
	return desk
}

// generic maps the names of generic families to their canonical form
// ("sans" and "sans serif" are "sans-serif"); other names give "".
func generic(name string) string {
	switch n := strings.ToLower(strings.TrimSpace(name)); n {
	case "sans-serif", "sans", "sans serif", "ui-sans-serif":
		return "sans-serif"
	case "serif", "ui-serif":
		return "serif"
	case "monospace", "mono", "ui-monospace":
		return "monospace"
	case "system-ui", "system ui", "ui":
		return "system-ui"
	case "emoji":
		return "emoji"
	case "math", "cursive", "fantasy", "fangsong", "ui-rounded":
		return n
	}
	return ""
}

// builtin is the platform's built-in preference list for a generic
// family, the last resort after the user's settings.
func builtin(goos, gen string) []string {
	switch gen {
	case "sans-serif", "system-ui":
		return sansFor(goos)
	case "monospace":
		return monoFor(goos)
	case "serif":
		switch goos {
		case "darwin", "ios":
			return []string{"Times New Roman", "Times", "New York", "Georgia"}
		case "windows":
			return []string{"Times New Roman", "Cambria", "Georgia"}
		}
		return []string{"Noto Serif", "DejaVu Serif", "Liberation Serif", "Source Serif 4", "FreeSerif", "Times New Roman"}
	case "emoji":
		switch goos {
		case "darwin", "ios":
			return []string{"Apple Color Emoji"}
		case "windows":
			return []string{"Segoe UI Emoji", "Segoe UI Symbol"}
		}
		return []string{"Noto Color Emoji", "Twemoji", "JoyPixels", "Symbola"}
	}
	return nil
}

// Preferred returns the font families to try, best first, for family
// (a generic family such as "sans-serif", "serif", "monospace",
// "system-ui" or "emoji", or any family name) and text in lang (a BCP 47
// tag such as "ja" or "zh-TW"; empty means the user's locale, from
// FC_LANG, LC_ALL, LC_CTYPE or LANG). Pass it to Match for a default
// font, or to Index.Match for fallback per character. Generic names are
// not in the result, a family name given is (first, unless the
// configuration replaces it), and every list ends with the platform's
// built-in names for a generic family.
//
// On Linux and the BSDs it follows the user's settings, read once per
// process on first use (font/fontconfig, no cgo and no programs run):
// for "system-ui" and "monospace" the UI or monospace font chosen in the
// desktop's settings (GNOME through the settings portal, KDE from
// kdeglobals) comes first; then the families fontconfig's configuration
// (/etc/fonts/fonts.conf, its conf.d and the user's
// ~/.config/fontconfig) substitutes for the name and language, in its
// order. fontconfig's own matcher also ranks families the configuration
// binds weakly below language support, so for a CJK lang `fc-match` may
// name a font that comes later here; Index.Match, which skips fonts
// lacking a character, picks those per character. The first call may
// wait up to 2 seconds for an unresponsive session bus. On macOS and
// Windows it returns the built-in lists.
//
// The result is a fresh slice.
func Preferred(family, lang string) []string {
	return preferred(runtime.GOOS, family, lang)
}

func preferred(goos, family, lang string) []string {
	gen := generic(family)
	var out []string
	add := func(names ...string) {
		for _, n := range names {
			if n != "" && generic(n) == "" && !slices.ContainsFunc(out, func(s string) bool { return strings.EqualFold(s, n) }) {
				out = append(out, n)
			}
		}
	}
	if usesFontconfig(goos) {
		if lang == "" {
			lang = localeLang()
		}
		c := userConfig()
		hasConfig := c != nil && len(c.Files()) > 0
		if d := userDesktop(); d != nil {
			chosen := ""
			switch gen {
			case "system-ui":
				chosen = d.UI.Family
			case "monospace":
				chosen = d.Monospace.Family
			}
			if chosen != "" && hasConfig {
				// The chosen family and the configuration's names for it
				// (metric aliases such as Helvetica's), without the
				// fallback chain every unknown family gets: the generic's
				// own list follows below.
				pat := fontconfig.Pattern{Families: []string{chosen}, Lang: lang}
				base := c.Substitute(fontconfig.Pattern{Families: []string{"\x00"}, Lang: lang})
				for _, n := range c.Substitute(pat) {
					if strings.EqualFold(n, chosen) || !slices.ContainsFunc(base, func(b string) bool { return strings.EqualFold(b, n) }) {
						add(n)
					}
				}
			} else {
				add(chosen)
			}
		}
		if hasConfig {
			add(c.Substitute(fontconfig.Pattern{Families: []string{family}, Lang: lang})...)
		} else {
			add(family)
		}
	} else {
		add(family)
	}
	add(builtin(goos, gen)...)
	return out
}
