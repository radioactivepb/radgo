//go:build darwin

package a11y

import (
	"math"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// What a text element says about its text. VoiceOver reads the letter
// the caret moved to by asking for the string of a range
// (accessibilityStringForRange:), and NSAccessibilityElement has only
// properties to set, none for the methods that take an argument. The
// class of an element with text (axText in its mask) therefore
// implements them with ffi callbacks: AppKit calls them on the main
// thread, which waits while a goroutine answers from the text the
// element was last given. The answers come from axTexts alone, so a
// handler never needs the main thread or an Adapter.
//
// A password field has no such class and no entry in axTexts.

// axShown is the text an element answers from. It does not change once
// stored.
type axShown struct {
	text   *Text
	bounds gfx.Rect // the element's, in the window's content area
	// canSelect and canSet are whether an assistive technology may set
	// the selection and the text (canSelectText, canSetText).
	canSelect, canSet bool
	// links are the elements of the text's links, by node ID.
	links map[uint64]darwin.ID
}

var (
	axTexts sync.Map // the element (darwin.ID) -> *axShown

	axTextOnce    sync.Once
	axTextMethods []axTextMethod
)

type axTextMethod struct {
	sel, types string
	cb         *ffi.Callback
}

const (
	encRange = "{_NSRange=QQ}"
	encPoint = "{CGPoint=dd}"
	encRect  = "{CGRect={CGPoint=dd}{CGSize=dd}}"
)

// textMethods makes the callbacks once and keeps them for the life of
// the process, as the classes that use them are.
func textMethods() []axTextMethod {
	axTextOnce.Do(func() {
		add := func(sel, types string, fn func(self darwin.ID, s *axShown, a *ffi.CallbackArgs)) {
			first := 0
			if strings.HasPrefix(types, encRect) && runtime.GOARCH == "amd64" {
				first = 1 // the result's address comes before self
			}
			cb, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
				self := darwin.ID(a.Ints[first])
				if v, ok := axTexts.Load(self); ok {
					fn(self, v.(*axShown), a)
				} else {
					fn(0, &axShown{text: &Text{}}, a) // released
				}
			})
			if err != nil {
				return // the method is left out
			}
			axTextMethods = append(axTextMethods, axTextMethod{sel, types, cb})
		}
		str := func(attributed bool) func(self darwin.ID, s *axShown, a *ffi.CallbackArgs) {
			return func(self darwin.ID, s *axShown, a *ffi.CallbackArgs) {
				r := argRange(a, 2)
				t, ok := axString(s.text, r)
				switch {
				case !ok:
				case attributed:
					lo, hi, _ := r.bytes(s.text.Value)
					a.R0 = uintptr(axReturned.attributed(s, t, lo, hi))
				default:
					a.R0 = uintptr(axReturned.string(t))
				}
			}
		}
		add("accessibilityStringForRange:", "@@:"+encRange, str(false))
		add("accessibilityAttributedStringForRange:", "@@:"+encRange, str(true))
		rng := func(a *ffi.CallbackArgs, r axRange, ok bool) {
			if !ok {
				r = axRange{math.MaxInt, 0} // NSNotFound
			}
			a.R0, a.R1 = uintptr(r.loc), uintptr(r.n)
		}
		add("accessibilityRangeForLine:", encRange+"@:q", func(self darwin.ID, s *axShown, a *ffi.CallbackArgs) {
			r, ok := axLineRange(s.text, int(a.Ints[2]))
			rng(a, r, ok)
		})
		add("accessibilityRangeForIndex:", encRange+"@:q", func(self darwin.ID, s *axShown, a *ffi.CallbackArgs) {
			r, ok := axCharRange(s.text, int(a.Ints[2]))
			rng(a, r, ok)
		})
		add("accessibilityLineForIndex:", "q@:q", func(self darwin.ID, s *axShown, a *ffi.CallbackArgs) {
			a.R0 = uintptr(lineIndex(s.text, byteAt16(s.text.Value, max(0, int(a.Ints[2])))))
		})
		add("accessibilityRangeForPosition:", encRange+"@:"+encPoint, func(self darwin.ID, s *axShown, a *ffi.CallbackArgs) {
			o := s.origin(self)
			b := offsetAt(s.text, a.Floats[0]-o.X, o.Y-a.Floats[1])
			if b < 0 {
				rng(a, axRange{}, false)
				return
			}
			r, ok := axCharRange(s.text, utf16Len(s.text.Value, b))
			rng(a, r, ok)
		})
		add("accessibilityFrameForRange:", encRect+"@:"+encRange, func(self darwin.ID, s *axShown, a *ffi.CallbackArgs) {
			at := 2
			if runtime.GOARCH == "amd64" {
				at = 3
			}
			var out [4]float64
			if b, ok := axBounds(s.text, argRange(a, at)); ok {
				o := s.origin(self)
				out = [4]float64{o.X + b.X, o.Y - b.Y - b.H, b.W, b.H}
			}
			if runtime.GOARCH == "amd64" {
				*(*[4]float64)(a.Ptr(0)) = out
				a.R0 = a.Ints[0]
				return
			}
			a.F = out
		})
		// Which attributes can be set. NSAccessibilityElement says none,
		// and then VoiceOver takes the field for text that is only
		// shown: it reads no letter as the caret moves and calls the
		// field "text", not "edit text".
		const allowed = "isAccessibilitySelectorAllowed:"
		setSelection, setValue := uintptr(darwin.Sel(selectSel)), uintptr(darwin.Sel(valueSel))
		super := ffi.Call(darwin.Func("class_getMethodImplementation"), uintptr(darwin.Class("NSAccessibilityElement")), uintptr(darwin.Sel(allowed)))
		add(allowed, boolType+"@::", func(self darwin.ID, s *axShown, a *ffi.CallbackArgs) {
			switch {
			case a.Ints[2] == setSelection:
				a.R0 = b2u(s.canSelect)
			case a.Ints[2] == setValue:
				a.R0 = b2u(s.canSet)
			case self != 0:
				a.R0 = ffi.Call(super, a.Ints[0], a.Ints[1], a.Ints[2])
			}
		})
	})
	return axTextMethods
}

func argRange(a *ffi.CallbackArgs, i int) axRange {
	return axRange{int(a.Ints[i]), int(a.Ints[i+1])}
}

// origin is where the window content's top left is on the screen, y up,
// from where the element is. It asks AppKit off the main thread, which
// waits for the answer meanwhile.
func (s *axShown) origin(self darwin.ID) gfx.Point {
	f := self.SendRect("accessibilityFrame")
	return gfx.Point{X: f.Origin.X - s.bounds.X, Y: f.Origin.Y + f.Size.H + s.bounds.Y}
}

// addTextMethods adds the text methods to cls, an element class of ours.
func addTextMethods(cls darwin.ID) {
	for _, m := range textMethods() {
		ty := ffi.CString(m.types)
		ffi.Call(darwin.Func("class_addMethod"), uintptr(cls), uintptr(darwin.Sel(m.sel)), m.cb.Addr(), uintptr(unsafe.Pointer(&ty[0])))
		runtime.KeepAlive(ty)
	}
}

// returnedStrings keeps the last strings the text methods returned. The
// caller of a method that returns an object does not own it, and an
// autorelease pool belongs to one thread, not the handler's: so each
// string is kept until several more have been asked for. A call is
// answered whole before the main thread makes the next one.
type returnedStrings struct {
	mu   sync.Mutex
	last [8]darwin.ID
	next int
}

var axReturned returnedStrings

func (r *returnedStrings) string(s string) darwin.ID {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	return r.keep(darwin.String(s).Retain())
}

// attributed is str, the bytes from lo to hi of s's text, as an
// NSAttributedString that says how it is formatted and where its links
// are.
func (r *returnedStrings) attributed(s *axShown, str string, lo, hi int) darwin.ID {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	id := darwin.Class("NSMutableAttributedString").Send("alloc").Send("initWithString:", darwin.String(str))
	// A range past the end raises an exception nothing catches, and the
	// count of a string with invalid UTF-8 is not ours.
	length := int(id.SendUint("length"))
	for _, st := range axStyles(s.text, lo, hi) {
		n := min(st.r.n, length-st.r.loc)
		if st.r.loc < 0 || n <= 0 {
			continue
		}
		at := darwin.Range{Loc: uint64(st.r.loc), Len: uint64(n)}
		add := func(key string, value darwin.ID) {
			id.Send("addAttribute:value:range:", axKey(key), value, at)
		}
		yes := func() darwin.ID { return darwin.Class("NSNumber").Send("numberWithBool:", true) }
		if st.Attrs&(TextBold|TextItalic|TextCode) != 0 {
			font := darwin.Class("NSMutableDictionary").Send("dictionary")
			set := func(key string, value darwin.ID) { font.Send("setObject:forKey:", value, axKey(key)) }
			if st.Attrs&TextBold != 0 {
				set("NSAccessibilityFontBoldAttribute", yes())
			}
			if st.Attrs&TextItalic != 0 {
				set("NSAccessibilityFontItalicAttribute", yes())
			}
			if st.Attrs&TextCode != 0 {
				set("NSAccessibilityFontFamilyKey", darwin.String("monospace"))
			}
			add("NSAccessibilityFontTextAttribute", font)
		}
		if st.Attrs&TextStrikethrough != 0 {
			add("NSAccessibilityStrikethroughTextAttribute", yes())
		}
		if st.Attrs&TextMisspelled != 0 {
			add("NSAccessibilityMarkedMisspelledTextAttribute", yes())
		}
		if e := s.links[st.Link]; st.Link != 0 && e != 0 {
			add("NSAccessibilityLinkTextAttribute", e)
		}
	}
	return r.keep(id)
}

// axKeyNames are the values of AppKit's constants, used if one of the
// symbols is not exported.
var axKeyNames = map[string]string{
	"NSAccessibilityFontTextAttribute":             "AXFont",
	"NSAccessibilityFontBoldAttribute":             "AXFontBold",
	"NSAccessibilityFontItalicAttribute":           "AXFontItalic",
	"NSAccessibilityFontFamilyKey":                 "AXFontFamily",
	"NSAccessibilityStrikethroughTextAttribute":    "AXStrikethrough",
	"NSAccessibilityMarkedMisspelledTextAttribute": "AXMarkedMisspelled",
	"NSAccessibilityLinkTextAttribute":             "AXLink",
}

// axKey is the NSString constant of AppKit named name.
func axKey(name string) darwin.ID {
	if k := darwin.Global(name); k != 0 {
		return k
	}
	return darwin.String(axKeyNames[name])
}

// keep holds id, which the caller owns, until several more have been
// asked for.
func (r *returnedStrings) keep(id darwin.ID) darwin.ID {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last[r.next].Release()
	r.last[r.next] = id
	r.next = (r.next + 1) % len(r.last)
	return id
}
