package keyring

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// The macOS backend: generic password items in the user's default
// keychain, through the SecItem functions of Security.framework, with the
// query dictionaries built in CoreFoundation. Everything is called through
// sys/ffi; nothing here calls back into Go.

const (
	cfFramework  = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
	secFramework = "/System/Library/Frameworks/Security.framework/Security"

	kCFStringEncodingUTF8 = 0x08000100
	// Seconds from the Unix epoch to the CoreFoundation epoch (2001-01-01).
	kCFAbsoluteTimeIntervalSince1970 = 978307200

	errSecSuccess               = 0
	errSecUserCanceled          = -128
	errSecDuplicateItem         = -25299
	errSecItemNotFound          = -25300
	errSecAuthFailed            = -25293
	errSecInteractionNotAllowed = -25308
)

// cf holds the functions and constants, loaded once.
var cf struct {
	once sync.Once
	err  error

	// CoreFoundation functions.
	release, getTypeID                                    uintptr
	dictCreateMutable, dictSetValue, dictGetValue, dictID uintptr
	arrayGetCount, arrayGetValueAtIndex, arrayID          uintptr
	stringCreateWithBytes, stringGetLength, stringMaxSize uintptr
	stringGetCString, stringID                            uintptr
	dataCreate, dataGetLength, dataGetBytePtr, dataID     uintptr
	dateGetAbsoluteTime, dateID                           uintptr
	// CoreFoundation globals: the callback structs are passed by address,
	// kCFBooleanTrue by value.
	keyCallBacks, valueCallBacks, booleanTrue uintptr

	// Security functions.
	secItemAdd, secItemUpdate, secItemCopyMatching, secItemDelete, secCopyErrorMessage uintptr
	// Security constants (CFStringRef values).
	kSecClass, kSecClassGenericPassword, kSecAttrService, kSecAttrAccount, kSecAttrLabel,
	kSecAttrCreationDate, kSecAttrModificationDate, kSecValueData, kSecReturnData,
	kSecReturnAttributes, kSecMatchLimit, kSecMatchLimitOne, kSecMatchLimitAll uintptr
}

func loadCF() error {
	cf.once.Do(func() {
		cf.err = func() (err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("%w: %v", ErrUnavailable, r)
				}
			}()
			c, err := ffi.Open(cfFramework, ffi.RTLD_LAZY|ffi.RTLD_LOCAL)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			s, err := ffi.Open(secFramework, ffi.RTLD_LAZY|ffi.RTLD_LOCAL)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			fn := func(l ffi.Library, name string) uintptr { return l.MustSym(name) }
			val := func(l ffi.Library, name string) uintptr { return ffi.Deref(l.MustSym(name)) }

			cf.release = fn(c, "CFRelease")
			cf.getTypeID = fn(c, "CFGetTypeID")
			cf.dictCreateMutable = fn(c, "CFDictionaryCreateMutable")
			cf.dictSetValue = fn(c, "CFDictionarySetValue")
			cf.dictGetValue = fn(c, "CFDictionaryGetValue")
			cf.arrayGetCount = fn(c, "CFArrayGetCount")
			cf.arrayGetValueAtIndex = fn(c, "CFArrayGetValueAtIndex")
			cf.stringCreateWithBytes = fn(c, "CFStringCreateWithBytes")
			cf.stringGetLength = fn(c, "CFStringGetLength")
			cf.stringMaxSize = fn(c, "CFStringGetMaximumSizeForEncoding")
			cf.stringGetCString = fn(c, "CFStringGetCString")
			cf.dataCreate = fn(c, "CFDataCreate")
			cf.dataGetLength = fn(c, "CFDataGetLength")
			cf.dataGetBytePtr = fn(c, "CFDataGetBytePtr")
			cf.dateGetAbsoluteTime = fn(c, "CFDateGetAbsoluteTime")
			cf.dictID = ffi.Call(fn(c, "CFDictionaryGetTypeID"))
			cf.arrayID = ffi.Call(fn(c, "CFArrayGetTypeID"))
			cf.stringID = ffi.Call(fn(c, "CFStringGetTypeID"))
			cf.dataID = ffi.Call(fn(c, "CFDataGetTypeID"))
			cf.dateID = ffi.Call(fn(c, "CFDateGetTypeID"))
			cf.keyCallBacks = fn(c, "kCFTypeDictionaryKeyCallBacks")
			cf.valueCallBacks = fn(c, "kCFTypeDictionaryValueCallBacks")
			cf.booleanTrue = val(c, "kCFBooleanTrue")

			cf.secItemAdd = fn(s, "SecItemAdd")
			cf.secItemUpdate = fn(s, "SecItemUpdate")
			cf.secItemCopyMatching = fn(s, "SecItemCopyMatching")
			cf.secItemDelete = fn(s, "SecItemDelete")
			cf.secCopyErrorMessage = fn(s, "SecCopyErrorMessageString")
			cf.kSecClass = val(s, "kSecClass")
			cf.kSecClassGenericPassword = val(s, "kSecClassGenericPassword")
			cf.kSecAttrService = val(s, "kSecAttrService")
			cf.kSecAttrAccount = val(s, "kSecAttrAccount")
			cf.kSecAttrLabel = val(s, "kSecAttrLabel")
			cf.kSecAttrCreationDate = val(s, "kSecAttrCreationDate")
			cf.kSecAttrModificationDate = val(s, "kSecAttrModificationDate")
			cf.kSecValueData = val(s, "kSecValueData")
			cf.kSecReturnData = val(s, "kSecReturnData")
			cf.kSecReturnAttributes = val(s, "kSecReturnAttributes")
			cf.kSecMatchLimit = val(s, "kSecMatchLimit")
			cf.kSecMatchLimitOne = val(s, "kSecMatchLimitOne")
			cf.kSecMatchLimitAll = val(s, "kSecMatchLimitAll")
			return nil
		}()
	})
	return cf.err
}

func openNative() (native, error) {
	if err := loadCF(); err != nil {
		return nil, err
	}
	return keychain{}, nil
}

// cfObjects collects CoreFoundation objects created for one operation and
// releases them together.
type cfObjects []uintptr

func (o *cfObjects) keep(ref uintptr) uintptr {
	if ref != 0 {
		*o = append(*o, ref)
	}
	return ref
}

func (o *cfObjects) release() {
	for _, r := range *o {
		ffi.Call(cf.release, r)
	}
	*o = nil
}

// Memory handed to C must not move while C uses it. The garbage collector
// does not move heap objects, but goroutine stacks are copied when they
// grow, and the Go calls between taking an address and reaching C can grow
// the stack. So every buffer and out-parameter given to C is forced onto
// the heap by storing it in a global once.
var sink any

//go:noinline
func escape(v any) { sink = v; sink = nil }

// cBytes returns a heap copy of b that C may read, never empty.
func cBytes(b []byte) []byte {
	out := make([]byte, max(len(b), 1))
	copy(out, b)
	escape(out)
	return out
}

// cOut returns a heap slot for a CoreFoundation out-parameter.
func cOut() *uintptr {
	p := new(uintptr)
	escape(p)
	return p
}

func (o *cfObjects) str(s string) (uintptr, error) {
	b := cBytes([]byte(s))
	f := new(ffi.Frame)
	f.Int(0).Ptr(unsafe.Pointer(&b[0])).Int(uintptr(len(s))).Int(kCFStringEncodingUTF8).Bool(false)
	if err := f.Call(cf.stringCreateWithBytes); err != nil {
		return 0, err
	}
	runtime.KeepAlive(b)
	if f.R0 == 0 {
		return 0, errors.New("keyring: CFStringCreateWithBytes failed")
	}
	return o.keep(f.R0), nil
}

func (o *cfObjects) data(b []byte) (uintptr, error) {
	buf := cBytes(b)
	r := ffi.Call(cf.dataCreate, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(b)))
	runtime.KeepAlive(buf)
	clear(buf)
	if r == 0 {
		return 0, errors.New("keyring: CFDataCreate failed")
	}
	return o.keep(r), nil
}

func (o *cfObjects) dict() (uintptr, error) {
	r := ffi.Call(cf.dictCreateMutable, 0, 0, cf.keyCallBacks, cf.valueCallBacks)
	if r == 0 {
		return 0, errors.New("keyring: CFDictionaryCreateMutable failed")
	}
	return o.keep(r), nil
}

func set(dict, key, value uintptr) { ffi.Call(cf.dictSetValue, dict, key, value) }

// query builds a generic-password query for service and account; either
// may be left out.
func (o *cfObjects) query(service, account string, hasService, hasAccount bool) (uintptr, error) {
	q, err := o.dict()
	if err != nil {
		return 0, err
	}
	set(q, cf.kSecClass, cf.kSecClassGenericPassword)
	if hasService {
		s, err := o.str(service)
		if err != nil {
			return 0, err
		}
		set(q, cf.kSecAttrService, s)
	}
	if hasAccount {
		a, err := o.str(account)
		if err != nil {
			return 0, err
		}
		set(q, cf.kSecAttrAccount, a)
	}
	return q, nil
}

func typeOf(ref uintptr) uintptr { return ffi.Call(cf.getTypeID, ref) }

// goString copies a CFString; ok is false for a non-string.
func goString(ref uintptr) (string, bool) {
	if ref == 0 || typeOf(ref) != cf.stringID {
		return "", false
	}
	n := ffi.Call(cf.stringGetLength, ref)
	max := ffi.Call(cf.stringMaxSize, n, kCFStringEncodingUTF8)
	if int(max) < 0 || max > 1<<30 {
		return "", false
	}
	buf := make([]byte, max+1)
	escape(buf)
	f := new(ffi.Frame)
	f.Int(ref).Ptr(unsafe.Pointer(&buf[0])).Int(uintptr(len(buf))).Int(kCFStringEncodingUTF8)
	err := f.Call(cf.stringGetCString)
	runtime.KeepAlive(buf)
	if err != nil || f.R0&0xff == 0 {
		return "", false
	}
	for i, c := range buf {
		if c == 0 {
			return string(buf[:i]), true
		}
	}
	return "", false
}

// goBytes copies a CFData.
func goBytes(ref uintptr) ([]byte, bool) {
	if ref == 0 || typeOf(ref) != cf.dataID {
		return nil, false
	}
	n := int(ffi.Call(cf.dataGetLength, ref))
	if n < 0 || n > 1<<30 {
		return nil, false
	}
	out := make([]byte, n)
	if n > 0 {
		p := ffi.Call(cf.dataGetBytePtr, ref)
		if p == 0 {
			return nil, false
		}
		copy(out, unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n))
	}
	return out, true
}

func goTime(ref uintptr) time.Time {
	if ref == 0 || typeOf(ref) != cf.dateID {
		return time.Time{}
	}
	f := new(ffi.Frame)
	f.Int(ref)
	if f.Call(cf.dateGetAbsoluteTime) != nil {
		return time.Time{}
	}
	t := f.F[0] + kCFAbsoluteTimeIntervalSince1970
	if math.IsNaN(t) || math.Abs(t) > 1<<40 {
		return time.Time{}
	}
	sec, frac := math.Modf(t)
	return time.Unix(int64(sec), int64(frac*1e9))
}

func status(r uintptr) int32 { return int32(uint32(r)) }

// secError turns an OSStatus into an error.
func secError(st int32) error {
	switch st {
	case errSecSuccess:
		return nil
	case errSecItemNotFound:
		return ErrNotFound
	case errSecUserCanceled, errSecAuthFailed:
		return ErrDismissed
	}
	e := &Error{Name: fmt.Sprintf("OSStatus %d", st)}
	if st == errSecInteractionNotAllowed {
		e.Message = "the keychain is locked and the user cannot be asked"
	}
	if msg := ffi.Call(cf.secCopyErrorMessage, uintptr(uint32(st)), 0); msg != 0 {
		if s, ok := goString(msg); ok && e.Message == "" {
			e.Message = s
		}
		ffi.Call(cf.release, msg)
	}
	return e
}

type keychain struct{}

func (keychain) set(label, service, account string, secret []byte) error {
	var o cfObjects
	defer o.release()
	q, err := o.query(service, account, true, true)
	if err != nil {
		return err
	}
	l, err := o.str(label)
	if err != nil {
		return err
	}
	d, err := o.data(secret)
	if err != nil {
		return err
	}
	// Try to add; if the item exists, update its secret and label.
	add, err := o.query(service, account, true, true)
	if err != nil {
		return err
	}
	set(add, cf.kSecAttrLabel, l)
	set(add, cf.kSecValueData, d)
	st := status(ffi.Call(cf.secItemAdd, add, 0))
	if st != errSecDuplicateItem {
		return secError(st)
	}
	upd, err := o.dict()
	if err != nil {
		return err
	}
	set(upd, cf.kSecAttrLabel, l)
	set(upd, cf.kSecValueData, d)
	return secError(status(ffi.Call(cf.secItemUpdate, q, upd)))
}

func (keychain) search(service, account string, hasService, hasAccount bool) ([]Item, error) {
	var o cfObjects
	defer o.release()
	q, err := o.query(service, account, hasService, hasAccount)
	if err != nil {
		return nil, err
	}
	set(q, cf.kSecReturnAttributes, cf.booleanTrue)
	set(q, cf.kSecMatchLimit, cf.kSecMatchLimitAll)
	out := cOut()
	st := status(ffi.Call(cf.secItemCopyMatching, q, uintptr(unsafe.Pointer(out))))
	res := *out
	if st == errSecItemNotFound {
		return nil, nil
	}
	if err := secError(st); err != nil {
		if res != 0 {
			ffi.Call(cf.release, res)
		}
		return nil, err
	}
	o.keep(res)
	var dicts []uintptr
	switch typeOf(res) {
	case cf.arrayID:
		n := int(ffi.Call(cf.arrayGetCount, res))
		for i := 0; i < n; i++ {
			dicts = append(dicts, ffi.Call(cf.arrayGetValueAtIndex, res, uintptr(i)))
		}
	case cf.dictID:
		dicts = []uintptr{res}
	default:
		return nil, badReply("SecItemCopyMatching")
	}
	items := make([]Item, 0, len(dicts))
	for _, d := range dicts {
		if typeOf(d) != cf.dictID {
			continue
		}
		get := func(key uintptr) uintptr { return ffiDictGet(d, key) }
		svc, _ := goString(get(cf.kSecAttrService))
		acct, _ := goString(get(cf.kSecAttrAccount))
		label, _ := goString(get(cf.kSecAttrLabel))
		items = append(items, Item{
			Label:      label,
			Attributes: map[string]string{"service": svc, "username": acct},
			Created:    goTime(get(cf.kSecAttrCreationDate)),
			Modified:   goTime(get(cf.kSecAttrModificationDate)),
		})
	}
	return items, nil
}

func (keychain) secret(service, account string) ([]byte, error) {
	var o cfObjects
	defer o.release()
	q, err := o.query(service, account, true, true)
	if err != nil {
		return nil, err
	}
	set(q, cf.kSecReturnData, cf.booleanTrue)
	set(q, cf.kSecMatchLimit, cf.kSecMatchLimitOne)
	out := cOut()
	st := status(ffi.Call(cf.secItemCopyMatching, q, uintptr(unsafe.Pointer(out))))
	res := *out
	if err := secError(st); err != nil {
		if res != 0 {
			ffi.Call(cf.release, res)
		}
		return nil, err
	}
	o.keep(res)
	b, ok := goBytes(res)
	if !ok {
		return nil, badReply("SecItemCopyMatching")
	}
	return b, nil
}

func (keychain) delete(service, account string) error {
	var o cfObjects
	defer o.release()
	q, err := o.query(service, account, true, true)
	if err != nil {
		return err
	}
	return secError(status(ffi.Call(cf.secItemDelete, q)))
}

func ffiDictGet(d, key uintptr) uintptr { return ffi.Call(cf.dictGetValue, d, key) }
