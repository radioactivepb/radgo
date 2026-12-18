//go:build windows

package sysproxy

import (
	"context"
	"net/url"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

var (
	winhttp                   = win32.NewDLL("winhttp.dll")
	procGetIEProxyConfig      = winhttp.Proc("WinHttpGetIEProxyConfigForCurrentUser")
	procWinHttpOpen           = winhttp.Proc("WinHttpOpen")
	procWinHttpGetProxyForUrl = winhttp.Proc("WinHttpGetProxyForUrl")
	procWinHttpSetTimeouts    = winhttp.Proc("WinHttpSetTimeouts")
	procWinHttpCloseHandle    = winhttp.Proc("WinHttpCloseHandle")
)

const (
	winhttpAccessTypeNoProxy    = 1
	winhttpAccessTypeNamedProxy = 3
	autoProxyAutoDetect         = 0x1
	autoProxyConfigURL          = 0x2
	autoDetectTypeDHCP          = 0x1
	autoDetectTypeDNSA          = 0x2
)

// WINHTTP_CURRENT_USER_IE_PROXY_CONFIG
type ieProxyConfig struct {
	autoDetect    int32
	autoConfigURL *uint16
	proxy         *uint16
	proxyBypass   *uint16
}

// WINHTTP_AUTOPROXY_OPTIONS
type autoProxyOptions struct {
	flags           uint32
	autoDetectFlags uint32
	autoConfigURL   *uint16
	reserved        uintptr
	reserved2       uint32
	autoLogon       int32
}

// WINHTTP_PROXY_INFO
type proxyInfo struct {
	accessType  uint32
	proxy       *uint16
	proxyBypass *uint16
}

// takeString copies and frees a string WinHTTP allocated.
func takeString(p *uint16) string {
	if p == nil {
		return ""
	}
	s := win32.UTF16PtrToString(p)
	win32.GlobalFree(win32.Handle(unsafe.Pointer(p)))
	return s
}

type ieSettings struct {
	autoDetect    bool
	autoConfigURL string
	proxy, bypass string
}

func (s ieSettings) auto() bool { return s.autoDetect || s.autoConfigURL != "" }

func readIE() (ieSettings, bool) {
	var c ieProxyConfig
	if r, _, _ := procGetIEProxyConfig.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return ieSettings{}, false
	}
	return ieSettings{
		autoDetect:    c.autoDetect != 0,
		autoConfigURL: takeString(c.autoConfigURL),
		proxy:         takeString(c.proxy),
		bypass:        takeString(c.proxyBypass),
	}, true
}

type winDesktop struct {
	timeout uint32 // milliseconds, for WinHTTP's own downloads

	mu      sync.RWMutex // held for reading around uses of session
	session uintptr
	closed  bool
}

func openDesktop(ctx context.Context, getenv func(string) string, timeout time.Duration) desktop {
	return &winDesktop{timeout: uint32(timeout.Milliseconds())}
}

// openSession opens the WinHTTP session for PAC look-ups on first use.
func (d *winDesktop) openSession() uintptr {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session != 0 || d.closed {
		return d.session
	}
	agent, _ := syscall.UTF16PtrFromString("radlib sysproxy")
	h, _, _ := procWinHttpOpen.Call(uintptr(unsafe.Pointer(agent)), winhttpAccessTypeNoProxy, 0, 0, 0)
	if h != 0 {
		t := uintptr(d.timeout)
		procWinHttpSetTimeouts.Call(h, t, t, t, t)
	}
	d.session = h
	return h
}

// autoProxy asks WinHTTP to evaluate the PAC script or WPAD for u. It
// runs on its own goroutine so ctx can end the wait; WinHTTP's own
// timeouts end the call.
func (d *winDesktop) autoProxy(ctx context.Context, ie ieSettings, u *url.URL) (*url.URL, bool) {
	if d.openSession() == 0 {
		return nil, false
	}
	type result struct {
		p  *url.URL
		ok bool
	}
	ch := make(chan result, 1)
	target := requestURL(u)
	go func() {
		d.mu.RLock()
		defer d.mu.RUnlock()
		if d.session == 0 {
			ch <- result{}
			return
		}
		var o autoProxyOptions
		var cfg *uint16
		if ie.autoConfigURL != "" {
			cfg, _ = syscall.UTF16PtrFromString(ie.autoConfigURL)
			o.flags |= autoProxyConfigURL
			o.autoConfigURL = cfg
		}
		if ie.autoDetect {
			o.flags |= autoProxyAutoDetect
			o.autoDetectFlags = autoDetectTypeDHCP | autoDetectTypeDNSA
		}
		o.autoLogon = 1
		t, err := syscall.UTF16PtrFromString(target)
		if err != nil {
			ch <- result{}
			return
		}
		var info proxyInfo
		r, _, _ := procWinHttpGetProxyForUrl.Call(d.session, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(&o)), uintptr(unsafe.Pointer(&info)))
		if r == 0 {
			ch <- result{}
			return
		}
		list, bypassList := takeString(info.proxy), takeString(info.proxyBypass)
		if info.accessType != winhttpAccessTypeNamedProxy || parseBypass(bypassList).match(u) {
			ch <- result{nil, true}
			return
		}
		ch <- result{winProxy(list, u), true}
	}()
	select {
	case r := <-ch:
		return r.p, r.ok
	case <-ctx.Done():
		return nil, false
	}
}

func (d *winDesktop) proxy(ctx context.Context, u *url.URL) (*url.URL, bool) {
	ie, ok := readIE()
	if !ok {
		return nil, false
	}
	if ie.auto() {
		if p, ok := d.autoProxy(ctx, ie, u); ok {
			return p, true
		}
	}
	if ie.proxy == "" {
		return nil, false
	}
	if parseBypass(ie.bypass).match(u) {
		return nil, true
	}
	return winProxy(ie.proxy, u), true
}

func (d *winDesktop) status() Status {
	if ie, ok := readIE(); ok && (ie.auto() || ie.proxy != "") {
		return Status{Source: SourceWindows}
	}
	return Status{}
}

func (d *winDesktop) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session != 0 {
		procWinHttpCloseHandle.Call(d.session)
		d.session = 0
	}
	d.closed = true
}
