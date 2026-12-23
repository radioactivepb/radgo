//go:build windows

package notify

// The WinRT toast backend: Windows.UI.Notifications through
// internal/wincom. Every WinRT call runs on one MTA thread (b.th); the
// event handlers Windows calls run on its thread pool and only update
// state under b.mu and emit.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// WinRT interface IDs.
var (
	iidToastManagerStatics  = wincom.MustGUID("{50AC103F-D235-4598-BBEF-98FE4D1A3AD4}")
	iidToastManagerStatics2 = wincom.MustGUID("{7AB93C52-0E48-4750-BA9D-1A4113981847}")
	iidToastFactory         = wincom.MustGUID("{04124B20-82C6-4229-B109-FD9ED4662B53}")
	iidToastNotification2   = wincom.MustGUID("{9DFB9FD1-143A-490E-90BF-B9FBA7132DE7}")
	iidToastNotification4   = wincom.MustGUID("{15154935-28EA-4727-88E9-C58680E2D118}")
	iidToastActivatedArgs   = wincom.MustGUID("{E3BF92F3-C197-436F-8265-0625824F8DAC}")
	iidXMLDocument          = wincom.MustGUID("{F7F3A506-1E87-42D6-BCFB-B8C809FA5494}")
	iidXMLDocumentIO        = wincom.MustGUID("{6CD0E74E-EE65-4489-9EBF-CA43E87BA637}")
	iidPropertyValueStatics = wincom.MustGUID("{629BDBC8-D932-4FF4-96B9-8D96C5C1E858}")
	iidReferenceDateTime    = wincom.ParameterizedIID(sigReferenceDateTime)
)

// Vtable slots, after IInspectable's six.
const (
	s0 = wincom.SlotFirstInspect

	slotCreateNotifierWithID = s0 + 1 // IToastNotificationManagerStatics
	slotGetHistory           = s0 + 0 // IToastNotificationManagerStatics2
	slotRemoveGroupWithID    = s0 + 1 // IToastNotificationHistory
	slotRemoveGroupedTagID   = s0 + 2 // IToastNotificationHistory
	slotShow                 = s0 + 0 // IToastNotifier
	slotHide                 = s0 + 1 // IToastNotifier
	slotGetSetting           = s0 + 2 // IToastNotifier
	slotCreateToast          = s0 + 0 // IToastNotificationFactory
	slotPutExpirationTime    = s0 + 1 // IToastNotification
	slotAddDismissed         = s0 + 3 // IToastNotification; remove is +1
	slotAddActivated         = s0 + 5
	slotAddFailed            = s0 + 7
	slotPutTag               = s0 + 0 // IToastNotification2
	slotPutGroup             = s0 + 2 // IToastNotification2
	slotPutPriority          = s0 + 3 // IToastNotification4
	slotGetArguments         = s0 + 0 // IToastActivatedEventArgs
	slotGetReason            = s0 + 0 // IToastDismissedEventArgs
	slotLoadXML              = s0 + 0 // IXmlDocumentIO
	slotCreateDateTime       = s0 + 15
)

// ToastDismissalReason values.
const (
	dismissedUser    = 0 // UserCanceled
	dismissedHidden  = 1 // ApplicationHidden
	dismissedTimeout = 2 // TimedOut
)

// NotificationSetting values. DisabledForApplication (1), ForUser (2)
// and ByGroupPolicy (3) are the user's or the administrator's choice:
// the backend is still used, and Windows shows nothing.
const (
	settingEnabled            = 0
	settingDisabledByManifest = 4
)

// toastPriorityHigh is ToastNotificationPriority.High.
const toastPriorityHigh = 1

// maxKept is how many toasts that timed out into Notification Center the
// backend keeps track of (for a later click there or Withdraw); Windows
// keeps 20 per app by default.
const maxKept = 20

// The handlers' COM interfaces, one vtable each for the process.
var (
	activatedHandler = &wincom.Interface{IID: wincom.ParameterizedIID(sigActivatedHandler), Methods: []any{onToastActivated}}
	dismissedHandler = &wincom.Interface{IID: wincom.ParameterizedIID(sigDismissedHandler), Methods: []any{onToastDismissed}}
	failedHandler    = &wincom.Interface{IID: wincom.ParameterizedIID(sigFailedHandler), Methods: []any{onToastFailed}}
)

var winrtCaps = []string{"actions", "body", "icon-static", "persistence"}

// aumidKey is where New registers the AppUserModelID, under
// HKEY_CURRENT_USER.
const aumidKey = `Software\Classes\AppUserModelId\`

// winrt is the toast backend.
type winrt struct {
	th    *wincom.Thread
	appID string
	group string
	emit  func(Event)

	// activator: clicks come through the COM class of activate_windows.go
	// (Options.StartOnClick), and toasts outlive the Notifier.
	activator bool

	// Used on th only.
	classCookie                        uint32
	serving                            bool
	notifier, history, factory, values uintptr

	mu     sync.Mutex
	live   map[string]*toastEntry // by ID: showing or in Notification Center
	kept   []*toastEntry          // live entries whose close was reported, oldest first
	dead   []*toastEntry          // finished entries for th to release
	closed bool

	fileMu      sync.Mutex
	dir         string // temporary folder for pictures, made at first use
	filesClosed bool
}

// toastEntry is one toast shown.
type toastEntry struct {
	b         *winrt
	id        string
	obj       uintptr  // IToastNotification
	tokens    [3]int64 // event registrations: Activated, Dismissed, Failed
	added     [3]bool
	image     string // temporary picture file, or ""
	transient bool
	keep      bool // the picture outlives the entry: the toast may stay without it

	// Under b.mu.
	reported bool // its close was reported; it may still be in Notification Center
	done     bool // no more events; waiting in b.dead
	forget   bool // remove it from Notification Center when released

	// replacing is set while a toast that is to replace this one is
	// being shown; missed holds the first event that came meanwhile, so
	// restore can report it if the replacement fails.
	replacing bool
	missed    *missedEvent
}

// missedEvent is an event end or timedOut saw during a replacement.
type missedEvent struct {
	action  string
	reason  CloseReason
	forget  bool
	timeout bool // the popup timed out (timedOut, not end)
	expired bool // an end event that came after a timeout
}

// The add_ slots of the three events, in toastEntry.tokens order.
var toastEventSlots = [3]int{slotAddActivated, slotAddDismissed, slotAddFailed}

// openWinRT registers o.DesktopEntry as an AppUserModelID and starts the
// toast backend for it. It fails, wrapping ErrUnavailable, when the ID is
// not usable, WinRT does not start, or Windows refuses the registration.
// It does not fail when the user or an administrator turned the app's
// notifications off: falling back to the balloon would get round that.
func openWinRT(ctx context.Context, o Options, emit func(Event)) (*winrt, error) {
	id := o.DesktopEntry
	if !validAppID(id) {
		return nil, fmt.Errorf("notify: %q cannot be an AppUserModelID (use 1 to 128 letters, digits, '.', '-' and '_'): %w", id, ErrUnavailable)
	}
	name := o.AppName
	if name == "" {
		name = id
	}
	icon := ""
	if registryIcon(o.AppIcon) {
		icon = o.AppIcon
	}
	if err := registerAppID(id, name, icon); err != nil {
		return nil, fmt.Errorf("notify: registering %s: %w", id, err)
	}
	activator, err := prepareActivator(&o)
	if err != nil {
		return nil, fmt.Errorf("notify: registering the activator of %s: %w", id, err)
	}
	var g [8]byte
	_, _ = rand.Read(g[:])
	th, err := wincom.StartThread(true)
	if err != nil {
		return nil, fmt.Errorf("notify: %w: %w", ErrUnavailable, err)
	}
	b := &winrt{th: th, appID: id, group: "radlib-" + hex.EncodeToString(g[:]), emit: emit, live: map[string]*toastEntry{}}
	if activator {
		b.activator, b.group = true, activatorGroup
	}
	actx, cancel := attempt(ctx, o)
	defer cancel()
	var setting int32
	err = th.Run(actx, func() error { return b.openOn(&setting) })
	if err == nil && setting == settingDisabledByManifest {
		// Windows does not take the registration: toasts would not show.
		err = fmt.Errorf("notify: Windows does not accept %s as a toast app: %w", id, ErrUnavailable)
	}
	if err != nil {
		// openOn may still be running if actx ended: release what it
		// made after it returns, without waiting for it here.
		go func() {
			_ = th.Run(context.Background(), func() error { b.releaseOn(); return nil })
			th.Close()
		}()
		return nil, err
	}
	return b, nil
}

// openOn makes the notifier, history and factories.
func (b *winrt) openOn(setting *int32) error {
	statics, err := wincom.ActivationFactory("Windows.UI.Notifications.ToastNotificationManager", &iidToastManagerStatics)
	if err != nil {
		return fmt.Errorf("notify: %w: %w", ErrUnavailable, err)
	}
	defer wincom.Release(statics)
	app, err := wincom.NewHString(b.appID)
	if err != nil {
		return err
	}
	defer app.Free()
	if hr := wincom.Call(statics, slotCreateNotifierWithID, uintptr(app), uintptr(unsafe.Pointer(&b.notifier))); hr < 0 {
		return fmt.Errorf("notify: CreateToastNotifier: %w: %w", ErrUnavailable, hr)
	}
	// The setting can fail to read for an unpackaged app whose toasts
	// still show (toolkits ignore the failure), so a failure counts as
	// Enabled. The real-machine smoke (T1) checks that toasts then show.
	if hr := wincom.Call(b.notifier, slotGetSetting, uintptr(unsafe.Pointer(setting))); hr < 0 {
		*setting = settingEnabled
	}
	statics2, err := wincom.QueryInterface(statics, &iidToastManagerStatics2)
	if err != nil {
		return fmt.Errorf("notify: toast history: %w", err)
	}
	defer wincom.Release(statics2)
	if hr := wincom.Call(statics2, slotGetHistory, uintptr(unsafe.Pointer(&b.history))); hr < 0 {
		return fmt.Errorf("notify: toast history: %w", hr)
	}
	if b.factory, err = wincom.ActivationFactory("Windows.UI.Notifications.ToastNotification", &iidToastFactory); err != nil {
		return err
	}
	// Only for ExpirationTime; toasts work without it.
	b.values, _ = wincom.ActivationFactory("Windows.Foundation.PropertyValue", &iidPropertyValueStatics)
	if b.activator {
		// Last: a click that started the program is waiting for this.
		return b.serveActivator()
	}
	return nil
}

// releaseOn releases what openOn made.
func (b *winrt) releaseOn() {
	b.revokeActivator()
	for _, p := range []*uintptr{&b.notifier, &b.history, &b.factory, &b.values} {
		wincom.Release(*p)
		*p = 0
	}
}

func (b *winrt) send(ctx context.Context, id string, n *Notification) error {
	logo, pic := "", ""
	if n.Image != nil {
		p, err := b.writePicture(n.Image)
		if err != nil {
			return fmt.Errorf("notify: writing the picture: %w", err)
		}
		logo, pic = fileURI(p), p
	} else if toastLogo(n.Icon) {
		logo = fileURI(n.Icon)
	}
	doc := toastXML(id, n, logo)
	e := &toastEntry{b: b, id: id, image: pic, transient: n.Transient}
	timeout, critical := n.Timeout, n.Urgency == Critical
	// sendOn owns the picture file. If ctx ends before sendOn starts, the
	// file stays until Close removes the folder.
	return b.call(ctx, func() error { return b.sendOn(e, doc, timeout, critical) })
}

// writePicture writes img as a PNG file in the backend's temporary
// folder and returns its path.
func (b *winrt) writePicture(img image.Image) (string, error) {
	b.fileMu.Lock()
	defer b.fileMu.Unlock()
	if b.filesClosed {
		return "", ErrClosed
	}
	if b.dir == "" {
		var d string
		var err error
		if b.activator {
			d, err = openPictures(b.appID)
		} else {
			d, err = os.MkdirTemp("", "radlib-notify-")
		}
		if err != nil {
			return "", err
		}
		b.dir = d
	}
	f, err := os.CreateTemp(b.dir, "*.png")
	if err != nil {
		return "", err
	}
	err = png.Encode(f, toastPicture(img))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// sendOn makes and shows the toast for e.
func (b *winrt) sendOn(e *toastEntry, doc string, timeout time.Duration, critical bool) error {
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		removeFile(e.image)
		return ErrClosed
	}
	obj, err := b.createOn(doc)
	if err != nil {
		removeFile(e.image)
		return err
	}
	e.obj = obj
	if err := b.setupOn(e, timeout, critical); err != nil {
		b.releaseEntryOn(e)
		return err
	}
	// A toast with the same ID, tag and group is replaced in place:
	// forget the old one before Show, so that an event Windows raises
	// for it meanwhile is not reported, and without removing it from
	// Notification Center (it is the new one now).
	b.mu.Lock()
	old := b.live[e.id]
	if old != nil {
		b.dropLocked(old, false)
		old.replacing = true
	}
	b.mu.Unlock()
	if hr := wincom.Call(b.notifier, slotShow, e.obj); hr < 0 {
		b.releaseEntryOn(e)
		if old != nil {
			b.restore(old)
		}
		return fmt.Errorf("notify: showing the toast: %w", hr)
	}
	e.keep = b.activator
	b.mu.Lock()
	if old != nil {
		old.replacing, old.missed = false, nil
	}
	if !e.done && !b.closed {
		b.live[e.id] = e
	}
	b.mu.Unlock()
	b.cleanOn()
	return nil
}

// createOn makes a ToastNotification from doc.
func (b *winrt) createOn(doc string) (uintptr, error) {
	insp, err := wincom.ActivateInstance("Windows.Data.Xml.Dom.XmlDocument")
	if err != nil {
		return 0, err
	}
	defer wincom.Release(insp)
	xio, err := wincom.QueryInterface(insp, &iidXMLDocumentIO)
	if err != nil {
		return 0, err
	}
	defer wincom.Release(xio)
	h, err := wincom.NewHString(doc)
	if err != nil {
		return 0, err
	}
	defer h.Free()
	if hr := wincom.Call(xio, slotLoadXML, uintptr(h)); hr < 0 {
		return 0, fmt.Errorf("notify: loading the toast XML: %w", hr)
	}
	xd, err := wincom.QueryInterface(insp, &iidXMLDocument)
	if err != nil {
		return 0, err
	}
	defer wincom.Release(xd)
	var obj uintptr
	if hr := wincom.Call(b.factory, slotCreateToast, xd, uintptr(unsafe.Pointer(&obj))); hr < 0 {
		return 0, fmt.Errorf("notify: CreateToastNotification: %w", hr)
	}
	if obj == 0 {
		return 0, errors.New("notify: CreateToastNotification gave no toast")
	}
	return obj, nil
}

// setupOn sets the toast's tag, group, expiration and priority and
// registers its event handlers.
func (b *winrt) setupOn(e *toastEntry, timeout time.Duration, critical bool) error {
	t2, err := wincom.QueryInterface(e.obj, &iidToastNotification2)
	if err != nil {
		return err
	}
	defer wincom.Release(t2)
	for _, kv := range []struct {
		slot int
		s    string
	}{{slotPutTag, toastTag(e.id)}, {slotPutGroup, b.group}} {
		h, err := wincom.NewHString(kv.s)
		if err != nil {
			return err
		}
		hr := wincom.Call(t2, kv.slot, uintptr(h))
		h.Free()
		if hr < 0 {
			return fmt.Errorf("notify: toast tag: %w", hr)
		}
	}
	if timeout > 0 {
		b.expireOn(e.obj, time.Now().Add(timeout))
	}
	if critical {
		if t4, err := wincom.QueryInterface(e.obj, &iidToastNotification4); err == nil {
			wincom.Call(t4, slotPutPriority, toastPriorityHigh)
			wincom.Release(t4)
		}
	}
	for i, itf := range []*wincom.Interface{activatedHandler, dismissedHandler, failedHandler} {
		if itf == activatedHandler && b.activator {
			continue // the class reports the click; one report is enough
		}
		h, err := wincom.NewObject(itf, e)
		if err != nil {
			return err
		}
		var token int64
		hr := wincom.Call(e.obj, toastEventSlots[i], h, uintptr(unsafe.Pointer(&token)))
		wincom.Release(h)
		if hr < 0 {
			if itf == failedHandler {
				continue // reports only failures; not needed to show
			}
			return fmt.Errorf("notify: toast events: %w", hr)
		}
		e.tokens[i], e.added[i] = token, true
	}
	return nil
}

// expireOn sets the toast's ExpirationTime to t, when it can.
func (b *winrt) expireOn(obj uintptr, t time.Time) {
	if b.values == 0 {
		return
	}
	// A DateTime counts 100 ns intervals since 1601-01-01 UTC. (Not
	// UnixNano, which overflows after the year 2262.)
	ticks := t.Unix()*10000000 + int64(t.Nanosecond())/100 + 116444736000000000
	var ref uintptr
	var hr win32.HRESULT
	if unsafe.Sizeof(uintptr(0)) == 8 {
		hr = wincom.Call(b.values, slotCreateDateTime, uintptr(ticks), uintptr(unsafe.Pointer(&ref)))
	} else {
		hr = wincom.Call(b.values, slotCreateDateTime, uintptr(uint32(ticks)), uintptr(uint32(uint64(ticks)>>32)), uintptr(unsafe.Pointer(&ref)))
	}
	if hr < 0 || ref == 0 {
		return
	}
	defer wincom.Release(ref)
	dt, err := wincom.QueryInterface(ref, &iidReferenceDateTime)
	if err != nil {
		return
	}
	wincom.Call(obj, slotPutExpirationTime, dt)
	wincom.Release(dt)
}

// callInt64 calls a method whose only argument is a 64-bit value (an
// EventRegistrationToken), passed in two words on 386.
func callInt64(obj uintptr, slot int, v int64) win32.HRESULT {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		return wincom.Call(obj, slot, uintptr(v))
	}
	return wincom.Call(obj, slot, uintptr(uint32(v)), uintptr(uint32(uint64(v)>>32)))
}

// releaseEntryOn removes e's handlers, releases its toast and deletes its
// picture; with e.forget it first removes the toast from Notification
// Center.
func (b *winrt) releaseEntryOn(e *toastEntry) {
	if e.obj != 0 {
		if e.forget && b.history != 0 {
			b.removeTagOn(e.id)
		}
		for i, added := range e.added {
			if added {
				callInt64(e.obj, toastEventSlots[i]+1, e.tokens[i])
				e.added[i] = false
			}
		}
		wincom.Release(e.obj)
		e.obj = 0
	}
	if !e.keep || e.forget {
		removeFile(e.image)
	}
	e.image = ""
}

// removeTagOn removes the toast with notification ID id from
// Notification Center.
func (b *winrt) removeTagOn(id string) {
	hs := make([]wincom.HString, 0, 3)
	defer func() {
		for _, h := range hs {
			h.Free()
		}
	}()
	for _, s := range []string{toastTag(id), b.group, b.appID} {
		h, err := wincom.NewHString(s)
		if err != nil {
			return
		}
		hs = append(hs, h)
	}
	wincom.Call(b.history, slotRemoveGroupedTagID, uintptr(hs[0]), uintptr(hs[1]), uintptr(hs[2]))
}

// cleanOn releases the finished entries.
func (b *winrt) cleanOn() {
	b.mu.Lock()
	dead := b.dead
	b.dead = nil
	b.mu.Unlock()
	for _, e := range dead {
		b.releaseEntryOn(e)
	}
}

// cleanSoon has th release the finished entries.
func (b *winrt) cleanSoon() {
	go func() { _ = b.th.Run(context.Background(), func() error { b.cleanOn(); return nil }) }()
}

// dropLocked finishes e: no more events, and th releases it. With forget
// it also leaves Notification Center.
func (b *winrt) dropLocked(e *toastEntry, forget bool) {
	e.done, e.forget = true, forget
	if b.live[e.id] == e {
		delete(b.live, e.id)
	}
	b.kept = slices.DeleteFunc(b.kept, func(k *toastEntry) bool { return k == e })
	b.dead = append(b.dead, e)
}

// restore undoes dropLocked for old, which a toast that failed to show
// was to replace. It runs on th, so old is not released yet. Events
// Windows raised for old meanwhile are lost.
func (b *winrt) restore(old *toastEntry) {
	b.mu.Lock()
	m := old.missed
	old.replacing, old.missed = false, nil
	i := slices.Index(b.dead, old)
	if i < 0 || b.closed || b.live[old.id] != nil {
		b.mu.Unlock()
		return
	}
	if m != nil && m.timeout && old.transient {
		m = &missedEvent{reason: ClosedExpired, forget: true}
	}
	if m != nil && !m.timeout {
		// It ended meanwhile: leave it finished and report it now.
		old.forget = m.forget
		report := !old.reported
		b.mu.Unlock()
		if report && m.expired {
			// It timed out first, then ended (a click in Notification
			// Center): the order end and timedOut would have reported.
			b.emit(Event{ID: old.id, Closed: true, Reason: ClosedExpired})
			report = false
		}
		if m.action != "" {
			b.emit(Event{ID: old.id, Action: m.action})
		}
		if report {
			b.emit(Event{ID: old.id, Closed: true, Reason: m.reason})
		}
		return
	}
	b.dead = slices.Delete(b.dead, i, i+1)
	old.done, old.forget = false, false
	b.live[old.id] = old
	expired := m != nil && !old.reported
	if old.reported || expired {
		old.reported = true
		b.kept = append(b.kept, old)
	}
	b.mu.Unlock()
	if expired {
		b.emit(Event{ID: old.id, Closed: true, Reason: ClosedExpired})
	}
}

// end finishes e after an event: it reports action, if any, then the
// close with reason unless one was reported already.
func (b *winrt) end(e *toastEntry, action string, reason CloseReason, forget bool) {
	b.mu.Lock()
	if e.replacing && (e.missed == nil || e.missed.timeout) {
		e.missed = &missedEvent{action: action, reason: reason, forget: forget, expired: e.missed != nil}
	}
	if e.done || b.closed {
		b.mu.Unlock()
		return
	}
	report := !e.reported
	b.dropLocked(e, forget)
	b.mu.Unlock()
	if action != "" {
		b.emit(Event{ID: e.id, Action: action})
	}
	if report {
		b.emit(Event{ID: e.id, Closed: true, Reason: reason})
	}
	b.cleanSoon()
}

// timedOut reports e closed when its popup timed out. It stays in
// Notification Center, where a click still reports its action, unless it
// is transient.
func (b *winrt) timedOut(e *toastEntry) {
	if e.transient {
		b.end(e, "", ClosedExpired, true)
		return
	}
	b.mu.Lock()
	if e.replacing && e.missed == nil {
		e.missed = &missedEvent{timeout: true}
	}
	if e.done || e.reported || b.closed {
		b.mu.Unlock()
		return
	}
	e.reported = true
	b.kept = append(b.kept, e)
	evicted := false
	for len(b.kept) > maxKept {
		b.dropLocked(b.kept[0], false)
		evicted = true
	}
	b.mu.Unlock()
	b.emit(Event{ID: e.id, Closed: true, Reason: ClosedExpired})
	if evicted {
		b.cleanSoon()
	}
}

func onToastActivated(this, sender, args uintptr) uintptr {
	e, _ := wincom.ObjectState(this).(*toastEntry)
	if e == nil {
		return 0
	}
	action := DefaultAction
	if args != 0 {
		if a, err := wincom.QueryInterface(args, &iidToastActivatedArgs); err == nil {
			var h wincom.HString
			if wincom.Call(a, slotGetArguments, uintptr(unsafe.Pointer(&h))) >= 0 {
				if id, act, ok := parseToastArgs(h.String()); ok && id == e.id {
					action = act
				}
				h.Free()
			}
			wincom.Release(a)
		}
	}
	e.b.end(e, action, ClosedDismissed, false)
	return 0
}

func onToastDismissed(this, sender, args uintptr) uintptr {
	e, _ := wincom.ObjectState(this).(*toastEntry)
	if e == nil || args == 0 {
		return 0
	}
	var reason int32 = -1
	wincom.Call(args, slotGetReason, uintptr(unsafe.Pointer(&reason)))
	switch reason {
	case dismissedUser:
		e.b.end(e, "", ClosedDismissed, false)
	case dismissedHidden:
		e.b.end(e, "", ClosedWithdrawn, false)
	case dismissedTimeout:
		e.b.timedOut(e)
	default:
		e.b.end(e, "", ClosedUnknown, false)
	}
	return 0
}

func onToastFailed(this, sender, args uintptr) uintptr {
	if e, _ := wincom.ObjectState(this).(*toastEntry); e != nil {
		e.b.end(e, "", ClosedUnknown, false)
	}
	return 0
}

func (b *winrt) withdraw(ctx context.Context, id string) error {
	return b.call(ctx, func() error {
		b.mu.Lock()
		e := b.live[id]
		if e == nil || b.closed {
			earlier := b.activator && !b.closed
			b.mu.Unlock()
			if earlier {
				b.removeTagOn(id) // perhaps a toast of an earlier run
				return nil
			}
			return ErrUnknownID
		}
		report := !e.reported
		b.dropLocked(e, true)
		b.mu.Unlock()
		if e.obj != 0 {
			wincom.Call(b.notifier, slotHide, e.obj)
		}
		b.cleanOn()
		if report {
			b.emit(Event{ID: id, Closed: true, Reason: ClosedWithdrawn})
		}
		return nil
	})
}

func (*winrt) capabilities(context.Context) ([]string, error) {
	return append([]string(nil), winrtCaps...), nil
}

// call runs f on th.
func (b *winrt) call(ctx context.Context, f func() error) error {
	err := b.th.Run(ctx, f)
	if err == wincom.ErrClosed {
		return ErrClosed
	}
	return err
}

func (b *winrt) close() error {
	_ = b.th.Run(context.Background(), func() error { b.closeOn(); return nil })
	b.th.Close()
	b.fileMu.Lock()
	b.filesClosed = true
	dir := b.dir
	b.fileMu.Unlock()
	if dir != "" && !b.activator {
		return os.RemoveAll(dir)
	}
	return nil
}

// closeOn hides the toasts, removes the Notifier's group from
// Notification Center (nothing would answer a click there once the
// program exits) and releases everything. With the activator a click does
// get an answer, so only transient toasts go.
func (b *winrt) closeOn() {
	b.revokeActivator() // first: a later click starts the program again
	b.mu.Lock()
	b.closed = true
	all := b.dead
	for _, e := range b.live {
		all = append(all, e)
	}
	b.live, b.kept, b.dead = nil, nil, nil
	b.mu.Unlock()
	for _, e := range all {
		if e.obj != 0 && b.notifier != 0 && (!b.activator || e.transient && !e.done) {
			wincom.Call(b.notifier, slotHide, e.obj)
			if b.activator {
				b.removeTagOn(e.id)
			}
		}
	}
	if b.history != 0 && !b.activator {
		if g, err := wincom.NewHString(b.group); err == nil {
			if a, err := wincom.NewHString(b.appID); err == nil {
				wincom.Call(b.history, slotRemoveGroupWithID, uintptr(g), uintptr(a))
				a.Free()
			}
			g.Free()
		}
	}
	for _, e := range all {
		e.forget = false
		b.releaseEntryOn(e)
	}
	b.releaseOn()
}

// removeFile deletes a temporary picture; an empty path is ignored.
func removeFile(path string) {
	if path != "" {
		os.Remove(path)
	}
}

// registerAppID writes the AppUserModelID's display name and icon where
// Windows looks for an unpackaged app's toast identity, when they are
// missing or different.
func registerAppID(id, name, icon string) error {
	key := aumidKey + id
	set := func(value, data string) error {
		if cur, err := win32.RegString(win32.HKEY_CURRENT_USER, key, value); err == nil && cur == data {
			return nil
		}
		return win32.RegSetString(win32.HKEY_CURRENT_USER, key, value, data)
	}
	if err := set("DisplayName", name); err != nil {
		return err
	}
	if icon != "" {
		return set("IconUri", icon)
	}
	// An IconUri this code would not write (a UNC path from an earlier
	// version or another writer) makes Windows open it: remove it.
	// One that cannot be read as a string (another type, too long) is
	// removed too.
	cur, err := win32.RegString(win32.HKEY_CURRENT_USER, key, "IconUri")
	if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) || (err == nil && registryIcon(cur)) {
		return nil
	}
	if err := win32.RegDeleteValue(win32.HKEY_CURRENT_USER, key, "IconUri"); err != nil && !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return err
	}
	return nil
}

// idPrefix starts the IDs Send makes up. With the activator a toast can
// outlive the program, so the next run must not make up the same ID.
func (b *winrt) idPrefix() string {
	if !b.activator {
		return "n"
	}
	var r [6]byte
	_, _ = rand.Read(r[:])
	return "n" + hex.EncodeToString(r[:]) + "-"
}

// unregister removes the key registerAppID wrote, with all its values,
// and what StartOnClick left.
func unregister(id string) error {
	if !validAppID(id) {
		return fmt.Errorf("notify: %q is not an AppUserModelID", id)
	}
	if err := errors.Join(removeActivator(id), removePictureFolder(id)); err != nil {
		return fmt.Errorf("notify: unregistering %s: %w", id, err)
	}
	err := win32.RegDeleteTree(win32.HKEY_CURRENT_USER, aumidKey+id)
	if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("notify: unregistering %s: %w", id, err)
	}
	return nil
}
