package airplay

import (
	"cmp"
	"context"
	"fmt"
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
// left out. Browse needs multicast, which net/mdns does not have on Windows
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
	b := &browser{found: map[string]Device{}, seen: map[string]int{}, out: out}
	ctx, cancel := context.WithCancel(ctx)
	var wg group
	defer close(out)
	defer wg.Wait()
	defer cancel()
	slots := make(chan struct{}, 8)
	for ev := range events {
		n, ok := b.note(ev.Instance)
		if !ok {
			continue
		}
		if ev.Removed {
			b.set(ev.Instance, n, nil)
			continue
		}
		wg.Go(func() {
			for wait := time.Second; ctx.Err() == nil && wait < time.Minute; wait *= 2 {
				slots <- struct{}{}
				c, cancel := context.WithTimeout(ctx, 6*time.Second)
				s, err := resolve(c, ev.Instance, ev.Service)
				cancel()
				<-slots
				if err == nil {
					d := parseDevice(s)
					b.set(ev.Instance, n, &d)
					return
				}
				select {
				case <-ctx.Done():
				case <-time.After(wait):
				}
			}
		})
	}
}

type browser struct {
	mu    sync.Mutex
	found map[string]Device // by instance name
	seen  map[string]int    // events per instance; a late lookup is dropped
	out   chan []Device
}

// note counts an event. It is false for one device too many.
func (b *browser) note(instance string) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.seen[instance]; !ok && len(b.seen) >= maxDevices {
		return 0, false
	}
	b.seen[instance]++
	return b.seen[instance], true
}

func (b *browser) set(instance string, n int, d *Device) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.seen[instance] != n {
		return
	}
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
	d := Device{Name: s.Instance, Addrs: s.Addrs, Port: s.Port}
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
