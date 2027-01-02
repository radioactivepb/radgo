package sysfont

import (
	"cmp"
	"context"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/deskfont"
	"git.radon.win/radon/radgo/radlib/font/fontconfig"
	"git.radon.win/radon/radgo/radlib/font/internal/fchook"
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
			// macOS sets LC_CTYPE=UTF-8, also on the machines ssh goes to.
			if v := os.Getenv(k); v != "" && !strings.EqualFold(v, "UTF-8") {
				v, _, _ = strings.Cut(v, ":")
				if l := fontconfig.NormalizeLang(v); configLang(l) != "" {
					return l
				}
				break // C, POSIX or no language
			}
		}
		return "en" // as fontconfig has it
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

func init() {
	deskfont.Warm = func() {
		if usesFontconfig(runtime.GOOS) {
			langLetters("en")
			userDesktop()
		}
	}
	deskfont.Monospace = func() string {
		if d := userDesktop(); d != nil {
			return d.Monospace.Family
		}
		return ""
	}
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
// FC_LANG, LC_ALL, LC_CTYPE or LANG, or English where that is C or not
// set). Pass it to Match for a default
// font, or to Index.Match for fallback per character. Generic names are
// not in the result, a family name given is (first, unless the
// configuration replaces it), and the platform's built-in names for a
// generic family follow the user's.
//
// On Linux and the BSDs it follows the user's settings, read once per
// process on first use (font/fontconfig, no cgo and no programs run):
// for "system-ui" and "monospace" the UI or monospace font chosen in the
// desktop's settings (GNOME through the settings portal, KDE from
// kdeglobals) comes first, and after a UI font that is not installed its
// substitutes in fontconfig's order, as `fc-match` picks them; then the families fontconfig's configuration
// (/etc/fonts/fonts.conf, its conf.d and the user's
// ~/.config/fontconfig) substitutes for the name and language, in the
// order fontconfig's own matcher (`fc-match`) ranks them: strongly bound
// families, then weakly bound ones (most of them) and the built-in names,
// and last those of these whose installed fonts lack the letters of
// lang, the ones that have at least the Latin letters first. So a font that a rule adds for Arabic is not the
// default for English text, and for "ja" a Japanese font comes before a
// Latin one. Whether a font has the letters is judged by the common
// letters of the language's script, not by every letter of the language.
//
// For that it looks into the fonts the last Scan without arguments
// found, and scans once itself if there was none; calling Scan first
// saves that. The first call may also wait up to 2 seconds for an
// unresponsive session bus. On macOS and Windows it returns the built-in
// lists. On Windows the monospace list has Cascadia Mono only where it is
// installed in a font directory: where just an app package shares it, it
// is used when asked for by name. Asking for that list looks at the fonts
// of the last Scan without arguments too, or scans once itself.
//
// The result is a fresh slice.
func Preferred(family, lang string) []string {
	return preferred(runtime.GOOS, family, lang)
}

func preferred(goos, family, lang string) []string {
	gen := generic(family)
	var out []string
	seen := map[string]bool{}
	add := func(names ...string) {
		for _, n := range names {
			if k := foldKey(n); n != "" && generic(n) == "" && !seen[k] {
				seen[k] = true
				out = append(out, n)
			}
		}
	}
	letters := "" // of lang, to rank fonts by; none where it is empty
	var latin, last []string
	// addRanked adds names, but those installed without the language's
	// letters at the end of the list: first those that have at least the
	// Latin ones, which interfaces use in every language. So a font for
	// one other script is not the default where no font has the language.
	addRanked := func(names []string) {
		for _, n := range names {
			switch {
			case letters == "" || generic(n) != "" || seen[foldKey(n)] || !installedFonts().lacks(n, letters):
				add(n)
			case !installedFonts().lacks(n, scriptLetters["Latn"]):
				latin = append(latin, n)
			default:
				last = append(last, n)
			}
		}
	}
	if usesFontconfig(goos) {
		if lang = fontconfig.NormalizeLang(lang); lang == "" {
			lang = localeLang()
		}
		c := userConfig()
		hasConfig := c != nil && len(c.Files()) > 0
		if hasConfig && gen != "emoji" { // emoji fonts have no letters
			// The second for a tag that is malformed after its language.
			letters = cmp.Or(langLetters(lang), langLetters(configLang(lang)))
		}
		lang = cmp.Or(configLang(lang), lang)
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
				base := map[string]bool{}
				for _, n := range c.Substitute(fontconfig.Pattern{Families: []string{"\x00"}, Lang: lang}) {
					base[foldKey(n)] = true
				}
				strong, weak := fchook.Substitute(c, []string{chosen}, lang)
				if gen == "system-ui" && !installedFonts().has(chosen) {
					// Qt and fc-match draw a font that is not installed in
					// its best substitute, so the fallback chain counts too.
					// (A monospace font's would lead to proportional ones.)
					clear(base)
				}
				other := func(n string) bool { return !strings.EqualFold(n, chosen) && base[foldKey(n)] }
				add(slices.DeleteFunc(strong, other)...)
				addRanked(slices.DeleteFunc(weak, other))
			} else {
				add(chosen)
			}
		}
		if hasConfig {
			strong, weak := fchook.Substitute(c, []string{family}, lang)
			add(strong...)
			addRanked(weak)
		} else {
			add(family)
		}
	} else {
		add(family)
	}
	addRanked(builtin(goos, gen))
	if goos == "windows" && gen == "monospace" && !installedFonts().inFolders(cascadiaMono) {
		// Finding the fonts of app packages is not to change the
		// default on a machine that has Windows Terminal (#525).
		out = slices.DeleteFunc(out, func(n string) bool { return n == cascadiaMono })
	}
	add(latin...)
	add(last...)
	return out
}

// Rendering returns the desktop's text rendering settings for family (a
// generic family such as "system-ui" or "monospace", or any family
// name; empty means none in particular): antialiasing, hinting, hint
// style, subpixel order and LCD filter. Each is taken from the desktop
// environment's settings (GNOME through the settings portal, KDE from
// kdeglobals) and, where those do not set it, from fontconfig's
// configuration as it applies to family in the user's locale. A field
// neither sets is zero (see fontconfig.Rendering). Systems without
// fontconfig, such as macOS and Windows, get the zero Rendering.
//
// It uses the settings Preferred reads, once per process, so a change in
// the system's settings applies at the next start. Its first call in a
// process has the cost SansSerif's has, without the font scan.
//
// Experimental: its result is a type of font/fontconfig, which is
// experimental.
func Rendering(family string) fontconfig.Rendering {
	return rendering(runtime.GOOS, family)
}

func rendering(goos, family string) fontconfig.Rendering {
	if !usesFontconfig(goos) {
		return fontconfig.Rendering{}
	}
	var r fontconfig.Rendering
	if d := userDesktop(); d != nil {
		r = d.Rendering
	}
	if c := userConfig(); c != nil {
		lang := localeLang()
		p := fontconfig.Pattern{Lang: cmp.Or(configLang(lang), lang)}
		if family != "" {
			p.Families = []string{family}
		}
		r = r.Or(c.Rendering(p, family))
	}
	return r
}
