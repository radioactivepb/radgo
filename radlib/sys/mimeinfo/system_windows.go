//go:build windows

package mimeinfo

import (
	"mime"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// winSystem answers from the registry's file type keys.
type winSystem struct{}

func system() backend { return winSystem{} }

func regString(key, value string) string {
	s, err := win32.RegString(win32.HKEY_CLASSES_ROOT, key, value)
	if err != nil {
		return ""
	}
	return s
}

func (winSystem) TypeOf(name string, head []byte) string {
	ext := strings.ToLower(filepath.Ext(baseName(name)))
	if ext != "" && validExt(ext) {
		if t := clean(regString(ext, "Content Type")); t != "" {
			return t
		}
		if t := clean(mime.TypeByExtension(ext)); t != "" {
			return t
		}
		if strings.EqualFold(regString(ext, "PerceivedType"), "text") {
			return textPlain
		}
	}
	return fallback(head)
}

// validExt keeps registry key names to a plain ".ext".
func validExt(ext string) bool {
	return len(ext) > 1 && len(ext) <= 64 && !strings.ContainsAny(ext[1:], `.\/*?"<>|:`)
}

// Comment returns the friendly name of the type's file type: the
// default value of the ProgID that the type's extension names.
func (winSystem) Comment(mt, _ string) string {
	m := clean(mt)
	if m == "" || strings.HasSuffix(m, "/*") {
		return ""
	}
	ext := strings.ToLower(regString(`MIME\Database\Content Type\`+m, "Extension"))
	if !validExt(ext) {
		ext = ""
		if exts, _ := mime.ExtensionsByType(m); len(exts) > 0 {
			ext = exts[0]
		}
	}
	if ext == "" || !validExt(ext) {
		return ""
	}
	prog := regString(ext, "")
	if prog == "" || strings.ContainsAny(prog, `\/`) {
		return ""
	}
	s := regString(prog, "")
	if strings.HasPrefix(s, "@") { // an indirect resource string
		return ""
	}
	return s
}

func (winSystem) IconNames(mt string) []string {
	m := clean(mt)
	if m == "" || strings.HasSuffix(m, "/*") {
		return nil
	}
	return derivedIcons(m)
}

func (winSystem) IsA(mt, parent string) bool {
	m, p := clean(mt), clean(parent)
	return m != "" && p != "" && genericIsA(m, p)
}

func (winSystem) MagicSize() int { return textSniffSize }
