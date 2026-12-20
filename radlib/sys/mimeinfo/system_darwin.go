//go:build darwin

package mimeinfo

import (
	"mime"
	"path/filepath"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// macSystem answers from Uniform Type Identifiers.
type macSystem struct{}

func system() backend { return macSystem{} }

var (
	csOnce sync.Once
	csOK   bool
)

func loadCS() bool {
	csOnce.Do(func() { csOK = objc.Framework("CoreServices") == nil })
	return csOK
}

const (
	tagExt  = "public.filename-extension" // kUTTagClassFilenameExtension
	tagMIME = "public.mime-type"          // kUTTagClassMIMEType
)

// uti returns the identifier for a tag, autoreleased, or 0. Dynamic
// identifiers ("dyn.") that macOS makes up for unknown tags are 0 too.
func uti(class, tag string) objc.ID {
	r, _ := objc.CallFunc("UTTypeCreatePreferredIdentifierForTag", objc.String(class), objc.String(tag), objc.ID(0))
	if r == 0 {
		return 0
	}
	id := objc.ID(r).Send("autorelease")
	if strings.HasPrefix(id.GoString(), "dyn.") {
		return 0
	}
	return id
}

// copied turns a CoreFoundation "Copy" result into a Go string.
func copied(r uintptr) string {
	if r == 0 {
		return ""
	}
	s := objc.ID(r).GoString()
	objc.ID(r).Release()
	return s
}

func (macSystem) TypeOf(name string, head []byte) string {
	ext := strings.ToLower(filepath.Ext(baseName(name)))
	if len(ext) > 1 {
		if loadCS() {
			pool := objc.PoolPush()
			u := uti(tagExt, ext[1:])
			var t string
			if u != 0 {
				r, _ := objc.CallFunc("UTTypeCopyPreferredTagWithClass", u, objc.String(tagMIME))
				t = clean(copied(r))
			}
			objc.PoolPop(pool)
			if t != "" {
				return t
			}
		}
		if t := clean(mime.TypeByExtension(ext)); t != "" {
			return t
		}
	}
	return fallback(head)
}

func (macSystem) Comment(mt, _ string) string {
	m := clean(mt)
	if m == "" || strings.HasSuffix(m, "/*") || !loadCS() {
		return ""
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	u := uti(tagMIME, m)
	if u == 0 {
		return ""
	}
	r, _ := objc.CallFunc("UTTypeCopyDescription", u)
	return copied(r)
}

func (macSystem) IconNames(mt string) []string {
	m := clean(mt)
	if m == "" || strings.HasSuffix(m, "/*") {
		return nil
	}
	return derivedIcons(m)
}

func (macSystem) IsA(mt, parent string) bool {
	m, p := clean(mt), clean(parent)
	if m == "" || p == "" {
		return false
	}
	if genericIsA(m, p) {
		return true
	}
	if strings.HasSuffix(p, "/*") || !loadCS() {
		return false
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	a, b := uti(tagMIME, m), uti(tagMIME, p)
	if a == 0 || b == 0 {
		return false
	}
	r, _ := objc.CallFunc("UTTypeConformsTo", a, b)
	return r&0xff != 0
}

func (macSystem) MagicSize() int { return textSniffSize }
