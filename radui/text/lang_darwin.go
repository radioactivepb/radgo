package text

import (
	"bytes"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// systemLanguages returns the languages of System Settings, or those
// chosen there for this app. It asks Core Foundation, which every Mac app
// has loaded, and returns none where a symbol is missing.
func systemLanguages() []string {
	const utf8Encoding = 0x08000100 // kCFStringEncodingUTF8
	cf, err := ffi.Open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", ffi.RTLD_LAZY|ffi.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	var fn [5]uintptr
	for i, name := range []string{"CFLocaleCopyPreferredLanguages", "CFArrayGetCount",
		"CFArrayGetValueAtIndex", "CFStringGetCString", "CFRelease"} {
		if fn[i], err = cf.Sym(name); err != nil {
			return nil
		}
	}
	copyLanguages, count, at, getCString, release := fn[0], fn[1], fn[2], fn[3], fn[4]
	list := ffi.Call(copyLanguages)
	if list == 0 {
		return nil
	}
	defer ffi.Call(release, list)
	var out []string
	for i := range int(ffi.Call(count, list)) {
		buf := make([]byte, 128) // far longer than a language tag
		var f ffi.Frame
		f.Int(ffi.Call(at, list, uintptr(i))).Ptr(unsafe.Pointer(&buf[0])).Int(uintptr(len(buf))).Int(utf8Encoding)
		if f.Call(getCString) != nil || f.R0&0xff == 0 {
			continue
		}
		if n := bytes.IndexByte(buf, 0); n > 0 {
			out = append(out, string(buf[:n]))
		}
	}
	return chosenLanguages(out)
}
