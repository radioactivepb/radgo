//go:build windows

package netmon

import (
	"context"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	clsidNetworkListManager = wincom.MustGUID("{DCB00C01-570F-4A9B-8D69-199FDBA5723B}")
	iidINetworkListManager  = wincom.MustGUID("{DCB00000-570F-4A9B-8D69-199FDBA5723B}")
	iidINetworkCostManager  = wincom.MustGUID("{DCB00008-570F-4A9B-8D69-199FDBA5723B}")

	iphlpapi                  = win32.NewDLL("iphlpapi.dll")
	procNotifyIpInterfaceChg  = iphlpapi.Proc("NotifyIpInterfaceChange")
	procCancelMibChangeNotif2 = iphlpapi.Proc("CancelMibChangeNotify2")
)

// Vtable slots: INetworkListManager is an IDispatch (7 slots before its
// own); INetworkCostManager an IUnknown.
const (
	slotGetConnectivity = 13 // INetworkListManager::GetConnectivity
	slotGetCost         = 3  // INetworkCostManager::GetCost
	afUnspec            = 0  // AF_UNSPEC
)

// openSource uses the Network List Manager on a COM thread, or the
// interface poll when it cannot be created.
func openSource(ctx context.Context) (source, error) {
	th, err := wincom.StartThread(false)
	if err != nil {
		return pollSource{}, nil
	}
	s := &nlmSource{th: th}
	err = th.Run(ctx, func() error {
		nlm, err := wincom.CoCreateInstance(&clsidNetworkListManager, &iidINetworkListManager)
		if err != nil {
			return err
		}
		s.nlm = nlm
		// Cost is optional: without it Metered stays false.
		s.cost, _ = wincom.QueryInterface(nlm, &iidINetworkCostManager)
		return nil
	})
	if err != nil {
		// close runs on th after the function above, if that still
		// runs (ctx ended while CoCreateInstance hung), and releases
		// what it made. It waits for that function, so not here.
		go s.close()
		return pollSource{}, nil
	}
	return s, nil
}

// nlmSource reads the Network List Manager. Its objects live on th, and
// nlm and cost are used only by functions th runs, one at a time.
type nlmSource struct {
	th   *wincom.Thread
	nlm  uintptr // INetworkListManager; 0 once released
	cost uintptr // INetworkCostManager, or 0
	once sync.Once
}

func (s *nlmSource) status(ctx context.Context) (Status, error) {
	// The result comes back through a channel, not a shared variable:
	// when ctx ends first, the function may still run afterwards.
	res := make(chan Status, 1)
	err := s.th.Run(ctx, func() error {
		if s.nlm == 0 {
			return wincom.ErrClosed
		}
		var conn, cost uint32
		if hr := wincom.Call(s.nlm, slotGetConnectivity, uintptr(unsafe.Pointer(&conn))); hr < 0 {
			return hr
		}
		if s.cost != 0 {
			if hr := wincom.Call(s.cost, slotGetCost, uintptr(unsafe.Pointer(&cost)), 0); hr < 0 {
				cost = 0
			}
		}
		res <- nlmStatus(conn, cost)
		return nil
	})
	if err != nil {
		return Status{}, err
	}
	return <-res, nil
}

// watch asks for IP interface changes (NotifyIpInterfaceChange). Its
// callback only kicks the monitor, which reads the status from its own
// goroutine; the Monitor's 30-second re-check covers cost changes.
func (s *nlmSource) watch(changed func()) (func(), error) {
	return watchIPInterfaces(changed)
}

func (s *nlmSource) close() {
	s.once.Do(func() {
		// Runs after any status function already queued, and makes
		// those queued later fail instead of calling a released object.
		s.th.Run(context.Background(), func() error {
			wincom.Release(s.cost)
			wincom.Release(s.nlm)
			s.cost, s.nlm = 0, 0
			return nil
		})
		s.th.Close()
	})
}

// The NotifyIpInterfaceChange callback is made once per process
// (syscall.NewCallback callbacks are never freed); its context argument
// is a key into watchers.
var (
	notifyOnce sync.Once
	notifyCB   uintptr
	watchersMu sync.Mutex
	watchers           = map[uintptr]func(){}
	nextWatch  uintptr = 1
)

func ipInterfaceChanged(callerContext, row, notificationType uintptr) uintptr {
	watchersMu.Lock()
	f := watchers[callerContext]
	watchersMu.Unlock()
	if f != nil {
		f()
	}
	return 0
}

func watchIPInterfaces(changed func()) (func(), error) {
	if err := procNotifyIpInterfaceChg.Find(); err != nil {
		return func() {}, nil // the 30-second re-check remains
	}
	notifyOnce.Do(func() { notifyCB = syscall.NewCallback(ipInterfaceChanged) })
	watchersMu.Lock()
	key := nextWatch
	nextWatch++
	watchers[key] = changed
	watchersMu.Unlock()
	var h uintptr
	r, _, _ := procNotifyIpInterfaceChg.Call(afUnspec, notifyCB, key, 0, uintptr(unsafe.Pointer(&h)))
	if r != 0 {
		watchersMu.Lock()
		delete(watchers, key)
		watchersMu.Unlock()
		return func() {}, nil
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			// CancelMibChangeNotify2 waits for a callback that is
			// running; it is never called from inside one.
			procCancelMibChangeNotif2.Call(h)
			watchersMu.Lock()
			delete(watchers, key)
			watchersMu.Unlock()
		})
	}, nil
}

// pollSource reads the interfaces; the monitor polls it. It is the
// fallback when the Network List Manager cannot be created.
type pollSource struct{}

func (pollSource) status(context.Context) (Status, error) { return ifaceStatus(), nil }
func (pollSource) watch(func()) (func(), error)           { return func() {}, nil }
func (pollSource) close()                                 {}
