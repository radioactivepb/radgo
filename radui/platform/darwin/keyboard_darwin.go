package darwin

import (
	"runtime"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// NSEvent modifier flags.
const (
	FlagCapsLock = 1 << 16
	FlagShift    = 1 << 17
	FlagControl  = 1 << 18
	FlagOption   = 1 << 19
	FlagCommand  = 1 << 20
	FlagNumPad   = 1 << 21
	FlagFunction = 1 << 23
)

// KeyTranslator turns virtual key codes into text with the current
// keyboard layout through UCKeyTranslate, keeping dead-key state between
// presses (Option-E then E types "é").
type KeyTranslator struct {
	deadState uint32
}

// Composing reports whether a dead key is waiting for the next key.
func (t *KeyTranslator) Composing() bool { return t.deadState != 0 }

// Reset drops a pending dead key.
func (t *KeyTranslator) Reset() { t.deadState = 0 }

// Translate returns the text typed by a key press with the given NSEvent
// modifier flags. ok is false when the layout could not be read; the
// caller should fall back to -[NSEvent characters]. An empty string with
// ok set means a dead key started composing.
func (t *KeyTranslator) Translate(keyCode uint16, flags uint64) (text string, ok bool) {
	return t.translate(keyCode, flags, 0)
}

func (t *KeyTranslator) translate(keyCode uint16, flags uint64, options uintptr) (text string, ok bool) {
	src := ffi.Call(Func("TISCopyCurrentKeyboardLayoutInputSource"))
	if src == 0 {
		return "", false
	}
	defer CFRelease(src)
	prop := Global("kTISPropertyUnicodeKeyLayoutData")
	data := ffi.Call(Func("TISGetInputSourceProperty"), src, uintptr(prop))
	if data == 0 {
		return "", false
	}
	layout := ffi.Call(Func("CFDataGetBytePtr"), data)
	if layout == 0 {
		return "", false
	}
	kbdType := ffi.Call(Func("LMGetKbdType")) & 0xff
	var carbon uint32
	if flags&FlagShift != 0 {
		carbon |= 1 << 9
	}
	if flags&FlagCapsLock != 0 {
		carbon |= 1 << 10
	}
	if flags&FlagOption != 0 {
		carbon |= 1 << 11
	}
	if flags&FlagControl != 0 {
		carbon |= 1 << 12
	}
	var buf [8]uint16
	var n uintptr
	f := new(ffi.Frame)
	f.Int(layout).Int(uintptr(keyCode)).Int(0 /* kUCKeyActionDown */).
		Int(uintptr(carbon >> 8 & 0xff)).Int(kbdType).Int(options).
		Ptr(unsafe.Pointer(&t.deadState)).Int(uintptr(len(buf))).
		Ptr(unsafe.Pointer(&n)).Ptr(unsafe.Pointer(&buf[0]))
	if err := f.Call(Func("UCKeyTranslate")); err != nil || int32(f.R0) != 0 {
		return "", false
	}
	runtime.KeepAlive(&buf)
	runtime.KeepAlive(&n)
	if n > uintptr(len(buf)) {
		n = uintptr(len(buf))
	}
	return string(utf16.Decode(buf[:n])), true
}

// TranslatePlain returns what the key types with no modifiers and without
// touching dead-key state, for naming the key in the current layout. It
// returns "" when unknown.
func (t *KeyTranslator) TranslatePlain(keyCode uint16) string {
	saved := t.deadState
	t.deadState = 0
	s, ok := t.translate(keyCode, 0, 1 /* kUCKeyTranslateNoDeadKeysMask */)
	t.deadState = saved
	if !ok {
		return ""
	}
	return s
}
