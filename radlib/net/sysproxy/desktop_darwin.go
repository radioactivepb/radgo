//go:build darwin

package sysproxy

import (
	"context"
	"net/url"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// macDesktop reads the system proxy settings through CFNetwork on every
// request, as Windows' are read: CFNetwork answers from configd's cache.
type macDesktop struct{}

func openDesktop(ctx context.Context, getenv func(string) string, timeout time.Duration) desktop {
	if objc.Framework("CFNetwork") != nil || objc.Func("CFNetworkCopySystemProxySettings") == 0 {
		return nil
	}
	return macDesktop{}
}

// settings copies the CFDictionary CFNetworkCopySystemProxySettings
// returns (toll-free bridged, so read as an NSDictionary).
func (macDesktop) settings() macSettings {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	r, err := objc.CallFunc("CFNetworkCopySystemProxySettings")
	if err != nil || r == 0 {
		return macSettings{}
	}
	dict := objc.ID(r)
	defer dict.Release() // a Copy function's result
	nsString, nsNumber, nsArray := objc.Class("NSString"), objc.Class("NSNumber"), objc.Class("NSArray")
	get := func(key string, cls objc.ID) objc.ID {
		v := dict.Send("objectForKey:", objc.String(key))
		if v == 0 || !v.SendBool("isKindOfClass:", cls) {
			return 0
		}
		return v
	}
	str := func(key string) string { return get(key, nsString).GoString() }
	num := func(key string) int {
		v := get(key, nsNumber)
		if v == 0 {
			return 0
		}
		return int(int32(v.Send("intValue")))
	}
	m := macSettings{
		httpOn: num("HTTPEnable") != 0, httpHost: str("HTTPProxy"), httpPort: num("HTTPPort"),
		httpsOn: num("HTTPSEnable") != 0, httpsHost: str("HTTPSProxy"), httpsPort: num("HTTPSPort"),
		socksOn: num("SOCKSEnable") != 0, socksHost: str("SOCKSProxy"), socksPort: num("SOCKSPort"),
		excludeSimple: num("ExcludeSimpleHostnames") != 0,
		pacOn:         num("ProxyAutoConfigEnable") != 0, pacURL: str("ProxyAutoConfigURLString"),
		wpad: num("ProxyAutoDiscoveryEnable") != 0,
	}
	if list := get("ExceptionsList", nsArray); list != 0 {
		n := min(list.Count(), macMaxExceptions)
		var hosts []string
		for i := range n {
			if s := list.Index(i); s != 0 && s.SendBool("isKindOfClass:", nsString) {
				hosts = append(hosts, s.GoString())
			}
		}
		m.exceptions = macExceptions(hosts)
	}
	return m
}

func (d macDesktop) proxy(ctx context.Context, u *url.URL) (*url.URL, bool) {
	m := d.settings()
	return m.proxy(u)
}

func (d macDesktop) status() Status {
	m := d.settings()
	return m.status()
}

func (macDesktop) close() {}
