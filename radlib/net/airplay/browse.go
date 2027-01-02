package airplay

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/net/mdns"
)

const service = "_airplay._tcp"

// maxDevices bounds what a noisy network can make Browse keep.
const maxDevices = 256

// maxAddrs bounds how many addresses of a device are tried.
const maxAddrs = 16

// Browse looks for speakers until ctx ends. The channel gets all that are
// there, sorted by name, whenever that changes; a list that was not received
// is replaced by the next one. It is closed when ctx ends or the network fails.
//
// The halves of a stereo pair are one Device, and what can't play sound is
// left out. Names and addresses are what the network says: anyone on it can
// claim any. Browse needs multicast, which net/mdns does not have on Windows
// yet.
func Browse(ctx context.Context) (<-chan []Device, error) {
	events, err := mdns.Browse(ctx, service, nil)
	if err != nil {
		return nil, fmt.Errorf("airplay: %w", err)
	}
	out := make(chan []Device, 1)
	go browse(ctx, events, out, func(ctx context.Context, instance, service string) (mdns.Service, error) {
		return mdns.ResolveService(ctx, instance, service, nil)
	})
	return out, nil
}

// browse is Browse with the network as arguments.
func browse(ctx context.Context, events <-chan mdns.BrowseEvent, out chan []Device, resolve func(context.Context, string, string) (mdns.Service, error)) {
	b := &browser{found: map[string]Device{}, seen: map[string]event{}, out: out}
	ctx, cancel := context.WithCancel(ctx)
	var wg group
	defer close(out)
	defer wg.Wait()
	defer cancel()
	slots := make(chan struct{}, 32)
	for ev := range events {
		look, n, ok := b.note(ctx, ev.Instance)
		if !ok {
			continue
		}
		if ev.Removed {
			b.set(ev.Instance, n, nil)
			continue
		}
		wg.Go(func() {
			// Names that nobody answers for must not hold up the others for
			// long, so the first tries are short.
			for wait := time.Second; wait < time.Minute; wait *= 2 {
				select {
				case slots <- struct{}{}:
				case <-look.Done():
					return
				}
				c, cancel := context.WithTimeout(look, min(2*wait, 6*time.Second))
				s, err := resolve(c, ev.Instance, ev.Service)
				cancel()
				<-slots
				if err == nil {
					d := parseDevice(s)
					b.set(ev.Instance, n, &d)
					return
				}
				select {
				case <-look.Done():
					return
				case <-time.After(wait):
				}
			}
		})
	}
}

type browser struct {
	mu    sync.Mutex
	found map[string]Device // by instance name
	seen  map[string]event  // the last one of each instance
	count int               // events
	out   chan []Device
}

type event struct {
	n    int
	stop context.CancelFunc // of its lookup
}

// note counts an event and ends the lookup of the instance's last one. It is
// false for one device too many.
func (b *browser) note(ctx context.Context, instance string) (look context.Context, n int, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	old, ok := b.seen[instance]
	if ok {
		old.stop()
	} else if len(b.seen) >= maxDevices {
		return nil, 0, false
	}
	b.count++ // never one that a late lookup has
	look, stop := context.WithCancel(ctx)
	b.seen[instance] = event{b.count, stop}
	return look, b.count, true
}

func (b *browser) set(instance string, n int, d *Device) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.seen[instance]
	if e.n != n {
		return // a late lookup
	}
	e.stop()
	if d == nil {
		delete(b.found, instance)
		delete(b.seen, instance)
	} else {
		b.found[instance] = *d
	}
	select {
	case <-b.out: // not received: replace it
	default:
	}
	b.out <- list(b.found) // only set sends, so there is room
}

// list is the playable devices by name. The halves of a stereo pair are
// one entry, its leader, which has the other one play along.
func list(found map[string]Device) []Device {
	var out []Device
	pairs := map[string]int{}
	for _, d := range found {
		if !d.playable() {
			continue
		}
		if d.pair != "" {
			if i, ok := pairs[d.pair]; ok {
				if d.Flags&flagStereoFirst != 0 {
					out[i] = d
				}
				continue
			}
			pairs[d.pair] = len(out)
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Device) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	return out
}

func parseDevice(s mdns.Service) Device {
	d := Device{Name: s.Instance, Port: s.Port}
	for _, a := range s.Addrs {
		// No speaker is there, but maybe a program of this computer.
		if u := a.Unmap(); !u.IsLoopback() && !u.IsUnspecified() && !u.IsMulticast() && u != netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			d.Addrs = append(d.Addrs, a)
		}
	}
	group := ""
	for _, t := range s.Text {
		k, v, _ := strings.Cut(t, "=")
		switch strings.ToLower(k) {
		case "deviceid":
			d.ID = strings.ToUpper(v)
		case "model":
			d.Model = v
		case "features":
			d.Features = parseFeatures(v)
		case "flags":
			d.Flags = hex(v)
		case "tsid":
			d.pair = v
		case "gpn":
			group = v
		}
	}
	if d.pair != "" && group != "" {
		d.Name = group
	}
	return d
}

// parseFeatures reads "0x1234" or "0x<low 32 bits>,0x<high 32 bits>".
func parseFeatures(s string) uint64 {
	lo, hi, _ := strings.Cut(s, ",")
	return hex(lo) | hex(hi)<<32
}

func hex(s string) uint64 {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	v, _ := strconv.ParseUint(s, 16, 64)
	return v
}
