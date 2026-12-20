package fontconfig

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// ErrNoDesktop reports that ReadDesktop found no desktop font settings:
// no KDE configuration and no settings portal on the session bus.
var ErrNoDesktop = errors.New("fontconfig: no desktop font settings")

// maxKDEFile bounds each kdeglobals file ReadDesktop reads.
const maxKDEFile = 1 << 20

// DesktopFont is a font the desktop's settings name.
type DesktopFont struct {
	Family string  // first family named, such as "Cantarell"; may be a fontconfig alias ("Sans")
	Size   float64 // in points; 0 when not given (or given in pixels)
}

// Desktop holds the font settings a Linux desktop keeps outside
// fontconfig: the fonts chosen in its settings app and its rendering
// choices. Fields the desktop does not set are zero.
type Desktop struct {
	// Source names where the settings came from: "kde" (kdeglobals) or
	// "portal" (the settings portal's org.gnome.desktop.interface
	// namespace, which GNOME and the desktops built on its settings
	// provide; on KDE, the org.kde.kdeglobals.General namespace).
	Source string
	// UI is the interface font (GNOME font-name, KDE font). Monospace is
	// the fixed-width font (monospace-font-name, fixed). Document is the
	// font for documents (GNOME document-font-name only).
	UI, Monospace, Document DesktopFont
	// Rendering is the antialiasing, hinting and subpixel choice (GNOME
	// font-antialiasing, font-hinting and font-rgba-order; KDE
	// XftAntialias, XftHintStyle and XftSubPixel).
	Rendering Rendering
	// TextScale is GNOME's text-scaling-factor (1 is normal); 0 when not
	// set.
	TextScale float64
}

// DesktopOptions control ReadDesktop. A nil *DesktopOptions means the
// defaults.
type DesktopOptions struct {
	// Getenv looks up XDG_CURRENT_DESKTOP, XDG_CONFIG_HOME,
	// XDG_CONFIG_DIRS and HOME. nil uses os.Getenv.
	Getenv func(string) string
	// FS, when set, is where kdeglobals is read from (for tests), as in
	// Options.FS. nil reads the real file system.
	FS fs.FS
	// Bus is the session bus connection to ask the portal on. nil
	// connects to the session bus for the call and closes it after.
	Bus *dbus.Client
}

// ReadDesktop reads the desktop's font settings. On KDE Plasma
// (XDG_CURRENT_DESKTOP names KDE) it reads the [General] group of
// kdeglobals ($XDG_CONFIG_HOME, then the $XDG_CONFIG_DIRS directories,
// as KDE cascades them; each file at most 1 MiB), and asks the settings
// portal only when those name no font. Elsewhere it asks the settings
// portal (org.freedesktop.portal.Settings) for the
// org.gnome.desktop.interface keys. It never runs a program and reads no
// dconf database. ctx bounds the whole read, which can take up to seven
// D-Bus calls one after another; when ctx has no deadline the whole read
// is bounded by 25 seconds (not 25 seconds per call). Pass a short
// deadline at program start.
//
// The org.freedesktop.appearance namespace has no font keys (it holds
// color-scheme, accent-color and contrast), so it is not read.
//
// When nothing is found the error wraps ErrNoDesktop (and the D-Bus
// error, if the portal could not be reached). On platforms other than
// Linux and the BSDs it returns an error matching errors.ErrUnsupported.
// The returned *Desktop is never nil.
func ReadDesktop(ctx context.Context, opt *DesktopOptions) (*Desktop, error) {
	if opt == nil {
		opt = &DesktopOptions{}
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, desktopReadTimeout)
		defer cancel()
	}
	return readDesktop(ctx, opt)
}

// desktopReadTimeout bounds a ReadDesktop whose ctx has no deadline, all
// of its calls together (2.1 review 2: seven calls could each wait).
const desktopReadTimeout = 25 * time.Second

// isKDE reports whether XDG_CURRENT_DESKTOP (a colon-separated list)
// names KDE.
func isKDE(getenv func(string) string) bool {
	for _, d := range strings.Split(getenv("XDG_CURRENT_DESKTOP"), ":") {
		if strings.EqualFold(strings.TrimSpace(d), "KDE") {
			return true
		}
	}
	return false
}

// kdeFiles lists the kdeglobals files from least to most specific, so
// later files override earlier ones.
func kdeFiles(getenv func(string) string) []string {
	var out []string
	dirs := getenv("XDG_CONFIG_DIRS")
	if dirs == "" {
		dirs = "/etc/xdg"
	}
	list := strings.Split(dirs, ":")
	for i := len(list) - 1; i >= 0; i-- { // first listed is most important
		if filepath.IsAbs(list[i]) {
			out = append(out, filepath.Join(list[i], "kdeglobals"))
		}
	}
	home := getenv("XDG_CONFIG_HOME")
	if home == "" || !filepath.IsAbs(home) {
		if h := getenv("HOME"); h != "" {
			home = filepath.Join(h, ".config")
		} else {
			home = ""
		}
	}
	if home != "" {
		out = append(out, filepath.Join(home, "kdeglobals"))
	}
	return out
}

// readKDE merges the [General] groups of the kdeglobals files into d.
// found is false when no file had a font key.
func readKDE(opt *DesktopOptions, getenv func(string) string, d *Desktop) (found bool) {
	l := &loader{fsys: opt.FS, maxBytes: maxKDEFile}
	general := map[string]string{}
	for _, f := range kdeFiles(getenv) {
		l.nbytes = 0
		fi, err := l.stat(f)
		if err != nil {
			continue
		}
		data, err := l.readFile(f, fi)
		if err != nil {
			continue
		}
		parseKDEGeneral(data, general)
	}
	kdeSettings(general, d)
	return d.UI.Family != "" || d.Monospace.Family != ""
}

// parseKDEGeneral adds the keys of a KConfig file's [General] group to m.
// Keys with a locale ("font[de]") are ignored; KConfig flags such as
// "[$e]" are dropped.
func parseKDEGeneral(data []byte, m map[string]string) {
	s := bufio.NewScanner(bytes.NewReader(data))
	s.Buffer(nil, maxKDEFile)
	in := false
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			in = line == "[General]" || strings.HasPrefix(line, "[General][$")
			continue
		}
		if !in {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if i := strings.Index(k, "[$"); i >= 0 {
			k = k[:i]
		}
		if strings.ContainsAny(k, "[]") {
			continue
		}
		m[k] = strings.TrimSpace(v)
	}
}

// kdeSettings fills d from KDE [General] keys.
func kdeSettings(g map[string]string, d *Desktop) {
	if f, ok := parseQFont(g["font"]); ok {
		d.UI = f
	}
	if f, ok := parseQFont(g["fixed"]); ok {
		d.Monospace = f
	}
	switch strings.ToLower(g["XftAntialias"]) {
	case "true":
		d.Rendering.Antialias = On
	case "false":
		d.Rendering.Antialias = Off
	}
	switch g["XftHintStyle"] {
	case "hintnone":
		d.Rendering.HintStyle, d.Rendering.Hinting = HintNone, Off
	case "hintslight":
		d.Rendering.HintStyle, d.Rendering.Hinting = HintSlight, On
	case "hintmedium":
		d.Rendering.HintStyle, d.Rendering.Hinting = HintMedium, On
	case "hintfull":
		d.Rendering.HintStyle, d.Rendering.Hinting = HintFull, On
	}
	if s, ok := subpixels[g["XftSubPixel"]]; ok {
		d.Rendering.Subpixel = s
	}
}

var subpixels = map[string]Subpixel{"none": SubpixelNone, "rgb": SubpixelRGB, "bgr": SubpixelBGR, "vrgb": SubpixelVRGB, "vbgr": SubpixelVBGR}

// parseQFont reads a QFont::toString value, "Noto Sans,10,-1,5,400,0,...":
// the family, then the size in points (-1 when given in pixels).
func parseQFont(s string) (DesktopFont, bool) {
	fields := strings.Split(s, ",")
	fam := strings.TrimSpace(fields[0])
	if fam == "" {
		return DesktopFont{}, false
	}
	f := DesktopFont{Family: fam}
	if len(fields) > 1 {
		if pt, err := strconv.ParseFloat(strings.TrimSpace(fields[1]), 64); err == nil && pt > 0 && pt < 1000 {
			f.Size = pt
		}
	}
	return f, true
}

// pangoStyleWords are the words a Pango font description may put after
// the family names (pango_font_description_from_string).
var pangoStyleWords = map[string]bool{
	"normal": true, "roman": true, "oblique": true, "italic": true,
	"small-caps": true, "all-small-caps": true, "petite-caps": true, "all-petite-caps": true,
	"unicase": true, "title-caps": true,
	"thin": true, "ultra-light": true, "ultralight": true, "extra-light": true, "extralight": true,
	"light": true, "semi-light": true, "semilight": true, "demi-light": true, "demilight": true,
	"book": true, "regular": true, "medium": true, "semi-bold": true, "semibold": true,
	"demi-bold": true, "demibold": true, "bold": true, "ultra-bold": true, "ultrabold": true,
	"extra-bold": true, "extrabold": true, "heavy": true, "black": true, "ultra-heavy": true,
	"ultraheavy": true, "extra-heavy": true,
	"ultra-condensed": true, "extra-condensed": true, "condensed": true, "semi-condensed": true,
	"semi-expanded": true, "expanded": true, "extra-expanded": true, "ultra-expanded": true,
	"not-rotated": true, "south": true, "upside-down": true, "north": true,
	"rotated-left": true, "east": true, "rotated-right": true, "west": true,
}

// parsePango reads a Pango font description such as "Cantarell 11",
// "Noto Sans Bold Italic 10" or "DejaVu Sans Mono, Monospace 12": the
// first family and the size in points (a size in "px" is dropped).
func parsePango(s string) (DesktopFont, bool) {
	// "[FAMILY-LIST] [STYLE-OPTIONS] [SIZE] [VARIATIONS]"
	words := strings.Fields(strings.ReplaceAll(s, ",", " , "))
	for i, w := range words {
		if strings.HasPrefix(w, "@") { // variations, such as "@wght=200"
			words = words[:i]
			break
		}
	}
	var f DesktopFont
	if n := len(words); n > 0 {
		last := words[n-1]
		if px, ok := strings.CutSuffix(last, "px"); ok {
			if _, err := strconv.ParseFloat(px, 64); err == nil {
				words = words[:n-1]
			}
		} else if pt, err := strconv.ParseFloat(last, 64); err == nil {
			if pt > 0 && pt < 1000 {
				f.Size = pt
			}
			words = words[:n-1]
		}
	}
	for len(words) > 0 && pangoStyleWords[strings.ToLower(words[len(words)-1])] {
		words = words[:len(words)-1]
	}
	var fam []string
	for _, w := range words {
		if w == "," {
			if len(fam) > 0 {
				break
			}
			continue
		}
		fam = append(fam, w)
	}
	if len(fam) == 0 {
		return DesktopFont{}, false
	}
	f.Family = strings.Join(fam, " ")
	return f, true
}

// gnomeSetting applies one org.gnome.desktop.interface key's value.
func gnomeSetting(key string, v any, d *Desktop) {
	s, _ := v.(string)
	switch key {
	case "font-name":
		d.UI, _ = parsePango(s)
	case "monospace-font-name":
		d.Monospace, _ = parsePango(s)
	case "document-font-name":
		d.Document, _ = parsePango(s)
	case "font-antialiasing":
		switch s {
		case "none":
			d.Rendering.Antialias = Off
		case "grayscale":
			d.Rendering.Antialias, d.Rendering.Subpixel = On, SubpixelNone
		case "rgba":
			d.Rendering.Antialias = On
			if d.Rendering.Subpixel == SubpixelUnset || d.Rendering.Subpixel == SubpixelNone {
				d.Rendering.Subpixel = SubpixelRGB
			}
		}
	case "font-hinting":
		switch s {
		case "none":
			d.Rendering.Hinting, d.Rendering.HintStyle = Off, HintNone
		case "slight":
			d.Rendering.Hinting, d.Rendering.HintStyle = On, HintSlight
		case "medium":
			d.Rendering.Hinting, d.Rendering.HintStyle = On, HintMedium
		case "full":
			d.Rendering.Hinting, d.Rendering.HintStyle = On, HintFull
		}
	case "font-rgba-order":
		// Applies only with rgba antialiasing, which is read first.
		if sp, ok := subpixels[s]; ok && sp != SubpixelNone && d.Rendering.Subpixel != SubpixelNone {
			d.Rendering.Subpixel = sp
		}
	case "text-scaling-factor":
		if f, ok := v.(float64); ok && f > 0 && f < 100 {
			d.TextScale = f
		}
	}
}

// gnomeKeys are read in this order (antialiasing before rgba order).
var gnomeKeys = []string{"font-name", "monospace-font-name", "document-font-name",
	"font-antialiasing", "font-hinting", "font-rgba-order", "text-scaling-factor"}

// portalReader reads one setting; settings returns it.
type portalReader func(ctx context.Context, namespace, key string) (any, error)

// readPortal fills d from the portal. found reports whether any key
// was read; err is the first error that was not "no such setting".
func readPortal(ctx context.Context, read portalReader, kde bool, d *Desktop) (found bool, err error) {
	if kde {
		for _, key := range []string{"font", "fixed"} {
			v, e := read(ctx, "org.kde.kdeglobals.General", key)
			if e != nil {
				if !notFound(e) {
					return found, e
				}
				continue
			}
			s, _ := v.(string)
			if f, ok := parseQFont(s); ok {
				found = true
				if key == "font" {
					d.UI = f
				} else {
					d.Monospace = f
				}
			}
		}
		return found, nil
	}
	for _, key := range gnomeKeys {
		v, e := read(ctx, "org.gnome.desktop.interface", key)
		if e != nil {
			if !notFound(e) {
				return found, e
			}
			continue
		}
		found = true
		gnomeSetting(key, v, d)
	}
	return found, nil
}

// notFound reports a portal's answer for a setting it does not have.
func notFound(err error) bool {
	var ce *dbus.CallError
	return errors.As(err, &ce) && ce.Name == "org.freedesktop.portal.Error.NotFound"
}
