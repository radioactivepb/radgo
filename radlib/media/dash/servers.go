package dash

import (
	"context"
	"errors"
	"time"

	"git.radon.win/radon/radgo/radlib/media/internal/webget"
	"git.radon.win/radon/radgo/radlib/net/retry"
)

const (
	// avoid is how long a server that failed is tried after the others.
	avoid = 5 * time.Minute
	// patience is how long a server may say nothing while there is another.
	patience = 8 * time.Second
	// maxFailed bounds what is remembered of servers.
	maxFailed = 1000
)

// ask fetches p, of which q has the rest. If the manifest names several servers
// they are tried in turn, once each, and only then again as the program's retry
// policy says.
func (r *Reader) ask(ctx context.Context, p part, q webget.Request) (webget.Answer, error) {
	q.Off, q.Length = p.off, p.length
	all := r.order(p.servers())
	var again string // the first whose error may pass
	var first error
	if len(all) > 1 {
		quick := r.web
		quick.Retry = &retry.Options{MaxAttempts: 1}
		if quick.Idle <= 0 || quick.Idle > patience {
			quick.Idle = patience
		}
		for i, s := range all {
			q.URL = s.url
			a, err := quick.Get(ctx, q)
			if err == nil {
				// What the ones before don't have, this one has.
				r.fail(all[:i])
				return a, nil
			}
			if ctx.Err() != nil || errors.Is(err, webget.ErrTooLarge) {
				return a, wrap(err)
			}
			var status *webget.StatusError
			if lasting := errors.As(err, &status); again == "" && !lasting {
				again = s.url
			}
			if first == nil {
				first = err
			}
		}
		// All of them: then it isn't the servers.
		if again == "" {
			return webget.Answer{}, wrap(first)
		}
		if r.opt.Retry != nil && r.opt.Retry.MaxAttempts == 1 {
			return webget.Answer{}, wrap(first)
		}
		q.URL = again
	} else {
		q.URL = all[0].url
	}
	a, err := r.web.Get(ctx, q)
	return a, wrap(err)
}

// order puts the servers that failed of late behind the others.
func (r *Reader) order(all []server) []server {
	if len(all) == 1 {
		return all
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var good, bad []server
	for _, s := range all {
		if t, ok := r.failed[s.name]; ok && time.Since(t) < avoid {
			bad = append(bad, s)
		} else {
			good = append(good, s)
		}
	}
	return append(good, bad...)
}

// fail notes servers that didn't have what another one had.
func (r *Reader) fail(s []server) {
	if len(s) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.failed) > maxFailed {
		clear(r.failed)
	}
	for _, s := range s {
		r.failed[s.name] = time.Now()
	}
}
