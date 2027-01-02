package dlna

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Found is what Find has found, each sorted by name.
type Found struct {
	Servers   []*Server
	Renderers []*Renderer
}

const (
	ssdpGroup      = "239.255.255.250:1900"
	maxAnswer      = 8 << 10
	maxLocations   = 64 // descriptions read by one Find
	maxPerHost     = 4  // of them from one machine
	maxAtOnce      = 8
	describeWithin = 5 * time.Second
)

// Find asks the local network for media servers and renderers, and reads the
// descriptions of those that answer. It takes Options.Wait, and up to 5
// seconds more if one is slow to describe itself. A device that fails to is
// left out. If ctx ends, Find returns what it has and ctx's error.
func Find(ctx context.Context, o *Options) (Found, error) {
	if o == nil {
		o = &Options{}
	}
	wait := o.Wait
	if wait <= 0 {
		wait = 3 * time.Second
	}
	group := o.group
	if group == "" {
		group = ssdpGroup
	}
	to, err := net.ResolveUDPAddr("udp4", group)
	if err != nil {
		return Found{}, fmt.Errorf("dlna: %w", err)
	}
	conns, err := listen(o)
	if err != nil {
		return Found{}, err
	}

	var (
		mu      sync.Mutex
		seen    = map[string]bool{} // locations
		perHost = map[netip.Addr]int{}
		ids     = map[string]bool{}
		found   Found
		wg      sync.WaitGroup
		slots   = make(chan struct{}, maxAtOnce)
	)
	// Descriptions are read as the answers come, and all have to be read
	// soon after the listening ends.
	reading, done := context.WithTimeout(ctx, wait+describeWithin)
	defer done()
	read := func(location string) {
		defer wg.Done()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-reading.Done():
			return
		}
		within, cancel := context.WithTimeout(reading, describeWithin)
		defer cancel()
		d, err := describe(within, location, o)
		if err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		// One device can answer on several networks.
		if s := d.server; s != nil && (s.ID == "" || !ids["s"+s.ID]) {
			ids["s"+s.ID] = true
			found.Servers = append(found.Servers, s)
		}
		if r := d.renderer; r != nil && (r.ID == "" || !ids["r"+r.ID]) {
			ids["r"+r.ID] = true
			found.Renderers = append(found.Renderers, r)
		}
	}

	listening, stop := context.WithTimeout(ctx, wait)
	defer stop()
	var readers sync.WaitGroup
	for _, c := range conns {
		deadline, _ := listening.Deadline()
		c.c.SetReadDeadline(deadline)
		// Closing ends the read when ctx ends first.
		release := context.AfterFunc(listening, func() { c.c.Close() })
		readers.Add(1)
		go func() {
			defer readers.Done()
			defer release()
			defer c.c.Close()
			buf := make([]byte, maxAnswer)
			for failed := 0; failed < 100; {
				n, from, err := c.c.ReadFromUDPAddrPort(buf)
				if err != nil {
					var ne net.Error
					if errors.Is(err, net.ErrClosed) || errors.As(err, &ne) && ne.Timeout() {
						return
					}
					failed++ // such as a port that was closed, reported by Windows
					continue
				}
				src := from.Addr().Unmap()
				location := answered(buf[:n], src, c.local)
				if location == "" {
					continue
				}
				mu.Lock()
				ok := !seen[location] && len(seen) < maxLocations && perHost[src] < maxPerHost
				if ok {
					seen[location] = true
					perHost[src]++
					wg.Add(1)
				}
				mu.Unlock()
				if ok {
					go read(location)
				}
			}
		}()
	}

	// Asked twice, as a datagram can be lost.
	var sent bool
	var failed error
	ask := func() {
		for _, c := range conns {
			for _, st := range []string{deviceServer, deviceRenderer} {
				_, err := fmt.Fprintf(datagram{c.c, to}, "M-SEARCH * HTTP/1.1\r\nHOST: %s\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: %s1\r\n\r\n", ssdpGroup, st)
				if err == nil {
					sent = true
				} else {
					failed = err
				}
			}
		}
	}
	ask()
	again := time.NewTimer(min(wait/3, 500*time.Millisecond))
	defer again.Stop()
	select {
	case <-again.C:
		ask()
	case <-listening.Done():
	}
	readers.Wait()
	wg.Wait()

	slices.SortFunc(found.Servers, func(a, b *Server) int { return byName(&a.Device, &b.Device) })
	slices.SortFunc(found.Renderers, func(a, b *Renderer) int { return byName(&a.Device, &b.Device) })
	if err := ctx.Err(); err != nil {
		return found, err
	}
	if !sent && failed != nil {
		return found, fmt.Errorf("dlna: can't search: %w", failed)
	}
	return found, nil
}

func byName(a, b *Device) int {
	if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// datagram writes each Write as one datagram.
type datagram struct {
	c  *net.UDPConn
	to *net.UDPAddr
}

func (d datagram) Write(p []byte) (int, error) { return d.c.WriteToUDP(p, d.to) }

// conn is a socket that searches from one local address.
type conn struct {
	c     *net.UDPConn
	local netip.Prefix // of that address
}

func listen(o *Options) ([]conn, error) {
	var locals []netip.Prefix
	if o.local != nil {
		for _, ip := range o.local {
			a, _ := netip.AddrFromSlice(ip.To4())
			locals = append(locals, netip.PrefixFrom(a, 32))
		}
	} else {
		ifs := o.Interfaces
		if ifs == nil {
			all, err := net.Interfaces()
			if err != nil {
				return nil, fmt.Errorf("dlna: %w", err)
			}
			for _, i := range all {
				if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagMulticast != 0 {
					ifs = append(ifs, i)
				}
			}
		}
		for _, i := range ifs {
			addrs, err := i.Addrs()
			if err != nil {
				continue // gone since
			}
			for _, a := range addrs {
				ipn, ok := a.(*net.IPNet)
				if !ok || ipn.IP.To4() == nil {
					continue
				}
				ip, _ := netip.AddrFromSlice(ipn.IP.To4())
				ones, _ := ipn.Mask.Size()
				locals = append(locals, netip.PrefixFrom(ip, ones))
			}
		}
	}
	var conns []conn
	var first error
	for _, p := range locals {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: p.Addr().AsSlice()})
		if err != nil {
			first = cmpErr(first, err)
			continue
		}
		sendFrom(c, p.Addr()) // if it fails, the system chooses
		conns = append(conns, conn{c, p})
	}
	if len(conns) == 0 {
		if first == nil {
			first = errors.New("no network to search")
		}
		return nil, fmt.Errorf("dlna: %w", first)
	}
	return conns, nil
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// answered returns the address of the description that a datagram from src
// names, if it may be read: it has to be on the machine that sent the
// datagram, and that machine on a local network.
func answered(data []byte, src netip.Addr, local netip.Prefix) string {
	if !src.IsValid() || !(src.IsPrivate() || src.IsLinkLocalUnicast() || src.IsLoopback() ||
		local.Bits() > 0 && local.Contains(src)) {
		return ""
	}
	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(data)), nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		return ""
	}
	resp.Body.Close()
	location := resp.Header.Get("Location")
	if len(location) > maxAddress {
		return ""
	}
	u, err := url.Parse(location)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil {
		return ""
	}
	host, err := netip.ParseAddr(u.Hostname())
	if err != nil || host.Unmap() != src {
		return ""
	}
	return location
}
