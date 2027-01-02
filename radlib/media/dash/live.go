package dash

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// This file follows live streams: the manifest as it changes, and the
// server's clock.

// load fetches the manifest.
func (r *Reader) load(ctx context.Context) error {
	r.mu.Lock()
	from := r.url
	r.mu.Unlock()
	sent := time.Now()
	a, err := r.get(ctx, part{url: from, length: -1}, maxManifest, nil)
	if err != nil {
		return err
	}
	m, err := parseManifest(a.Data, a.From)
	if err != nil {
		return err
	}
	if t, err := time.Parse(time.RFC1123, a.Head.Get("Date")); err == nil {
		m.date = t.Add(time.Second / 2).Sub(middle(sent)) // it has no fractions
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.man, r.asked = m, time.Now()
	if m.location != "" {
		r.url = m.location
	}
	return nil
}

func middle(sent time.Time) time.Time { return sent.Add(time.Since(sent) / 2) }

func (r *Reader) current() *manifest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.man
}

// leastUpdate is how often the manifest is asked for at most.
const leastUpdate = time.Second

// renewal returns how long the manifest m is good for yet.
func (r *Reader) renewal(m *manifest) time.Duration {
	if !m.dynamic || m.update < 0 {
		return maxTime
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return max(r.asked.Add(max(m.update, leastUpdate)).Sub(time.Now()), 0)
}

// manifest returns the manifest, asked for again if it is time to.
func (r *Reader) manifest(ctx context.Context) (*manifest, error) {
	m := r.current()
	if r.renewal(m) > 0 {
		return m, nil
	}
	return r.reload(ctx, m)
}

// reload asks for the manifest again, unless another stream has since old. If
// that fails the old one has to do for now.
func (r *Reader) reload(ctx context.Context, old *manifest) (*manifest, error) {
	select {
	case r.renew <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("dash: %w", ctx.Err())
	}
	defer func() { <-r.renew }()
	if m := r.current(); m != old {
		return m, nil
	}
	if err := r.load(ctx); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		r.mu.Lock()
		r.asked = time.Now()
		r.mu.Unlock()
	}
	return r.current(), nil
}

// syncClock finds out how far the server's clock is ahead of this computer's,
// from where the manifest says or else from the answer that it came with.
func (r *Reader) syncClock(ctx context.Context, m *manifest) {
	set := func(d time.Duration) {
		r.mu.Lock()
		r.ahead = d
		r.mu.Unlock()
	}
	for _, d := range m.timing {
		kind, ok := strings.CutPrefix(d.Scheme, "urn:mpeg:dash:utc:")
		if !ok {
			continue
		}
		kind, _, _ = strings.Cut(kind, ":")
		switch kind {
		case "direct":
			if t, err := parseTime(d.Value); err == nil {
				r.mu.Lock()
				asked := r.asked
				r.mu.Unlock()
				set(t.Sub(asked))
				return
			}
		case "http-head", "http-xsdate", "http-iso":
			for _, ref := range strings.Fields(d.Value) {
				if !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") {
					continue
				}
				// Such a server is often another one: it may not hold
				// things up.
				ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				sent := time.Now()
				a, err := r.get(ctx, part{url: ref, length: -1}, 64<<10, nil)
				cancel()
				if err != nil {
					continue
				}
				if kind == "http-head" {
					if t, err := time.Parse(time.RFC1123, a.Head.Get("Date")); err == nil {
						set(t.Add(time.Second / 2).Sub(middle(sent)))
						return
					}
				} else if t, err := parseTime(string(a.Data)); err == nil {
					set(t.Sub(middle(sent)))
					return
				}
			}
		}
	}
	// Good to about a second: no better than most clocks.
	if m.date > 2*time.Second || m.date < -2*time.Second {
		set(m.date)
	}
}

// now returns the time by the server's clock.
func (r *Reader) now() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Now().Add(r.ahead)
}

// window returns from when to when a live stream has segments, about.
func (r *Reader) window(m *manifest) (oldest, newest time.Duration) {
	// Within what times can be reckoned with, whatever the clocks say.
	newest = max(min(r.now().Sub(m.start), maxTime), -maxTime)
	if m.depth < 0 {
		return m.periods[0].start, newest
	}
	return max(newest-m.depth, m.periods[0].start), newest
}

// liveStart returns where to begin in a live stream.
func (r *Reader) liveStart(m *manifest) (time.Duration, error) {
	_, newest := r.window(m)
	if early := m.periods[0].start - newest; early > time.Minute {
		return 0, errUnsupported(fmt.Sprintf("the stream begins in %v", early.Round(time.Second)))
	}
	_, to := r.reach(m)
	return to, nil
}

// reach returns from where to where a live stream can be played: its newest
// moment is not the last one, or playing would have to wait for the next.
func (r *Reader) reach(m *manifest) (from, to time.Duration) {
	oldest, newest := r.window(m)
	length := time.Duration(0) // of a segment
	for i := min(m.period(newest), len(m.periods)-1); i >= 0; i-- {
		p := m.periods[i]
		v := r.any(p)
		if v == nil {
			continue
		}
		edge := min(newest, p.end())
		if n, listed := v.known(); listed {
			if n <= 0 {
				continue // the period has only been announced
			}
			edge = min(p.start+n+r.stale(m), p.end(), newest+v.early+v.length())
		}
		newest, length = edge, v.length()
		break
	}
	// A manifest may list less than it says that the server keeps.
	for _, p := range m.periods {
		v := r.any(p)
		if v == nil || p.end() <= oldest {
			continue
		}
		if t, ok := v.begins(); ok {
			oldest = max(oldest, p.start+t)
		}
		break
	}
	delay := r.opt.LiveDelay
	if delay <= 0 {
		delay = m.delay
	}
	if delay <= 0 {
		delay = max(3*length, m.buffer)
	}
	first := m.periods[0].start
	if m.depth >= 0 {
		oldest += length // it may be gone before it is asked for
	}
	from = max(min(oldest, newest-length), first)
	return from, max(newest-delay, from)
}

// stale returns for how long the manifest hasn't been asked for although it was
// time to, as while nobody reads packets: the server has gone on since.
func (r *Reader) stale(m *manifest) time.Duration {
	if !m.dynamic || m.update < 0 {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return max(time.Since(r.asked.Add(max(m.update, leastUpdate))), 0)
}

// any returns a representation that tells where the segments of p are.
func (r *Reader) any(p *period) *rep {
	if all, _ := r.pictures(p, ""); len(all) > 0 {
		return all[0]
	}
	v, _ := r.sound(p, nil, 0)
	return v
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(max(d, time.Millisecond))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("dash: %w", ctx.Err())
	case <-t.C:
		return nil
	}
}

// grow waits for a live stream's manifest to have more than m, where v, if not
// nil, is what is played.
func (p *producer) grow(ctx context.Context, m *manifest, v *rep) error {
	length := 2 * time.Second
	if v != nil && v.length() > 0 {
		length = v.length()
	}
	if p.idle > max(6*length, 30*time.Second) {
		return fmt.Errorf("%w: a live stream that stopped growing", ErrFormat)
	}
	pause := min(max(length/2, leastUpdate/2), 5*time.Second)
	if err := sleep(ctx, pause); err != nil {
		return err
	}
	p.idle += pause
	_, err := p.r.reload(ctx, m)
	return err
}

// lost waits for a segment that the server doesn't have, though it should, or
// goes on to the next one. err is what the server said.
func (p *producer) lost(ctx context.Context, seg segment, per *period, err error) error {
	length := seg.end - seg.start
	pause := min(max(length/4, 250*time.Millisecond), 2*time.Second)
	if p.missing++; time.Duration(p.missing)*pause <= max(2*length, 2*time.Second) {
		return sleep(ctx, pause)
	}
	if p.missing, p.skipped = 0, p.skipped+1; p.skipped > 5 {
		return err
	}
	p.at, p.exact = per.start+seg.end, false
	return nil
}
