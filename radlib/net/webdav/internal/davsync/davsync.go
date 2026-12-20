// Package davsync runs the sync-collection loop shared by the caldav and
// carddav packages. It is not API.
package davsync

import (
	"context"
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/webdav"
)

// Limits on one Collect, so a server that truncates forever cannot keep
// it running or growing.
const (
	MaxRounds  = 1000
	MaxChanges = 1000000
)

// Collect calls Sync on collection coll from token until the answer is
// not truncated, and returns the members changed and removed since
// token, each Path once, in the order of their last change. A member
// changed on one page and removed on a later one (or the reverse) is
// reported only in its final state.
func Collect(ctx context.Context, dav *webdav.Client, coll, token string) (changed, removed []string, newToken string, err error) {
	state := map[string]bool{} // path -> removed
	var order []string
	newToken = token
	for round := 0; ; round++ {
		if round == MaxRounds {
			return nil, nil, "", fmt.Errorf("sync of %s: more than %d truncated answers: %w", coll, MaxRounds, webdav.ErrTooLarge)
		}
		r, err := dav.Sync(ctx, coll, newToken, nil)
		if err != nil {
			return nil, nil, "", err
		}
		note := func(p string, gone bool) {
			if _, ok := state[p]; !ok {
				order = append(order, p)
			}
			state[p] = gone
		}
		for _, x := range r.Changed {
			if !x.Collection {
				note(x.Path, false)
			}
		}
		for _, p := range r.Removed {
			note(p, true)
		}
		if len(order) > MaxChanges {
			return nil, nil, "", fmt.Errorf("sync of %s: more than %d changes: %w", coll, MaxChanges, webdav.ErrTooLarge)
		}
		if r.Truncated && r.Token == newToken {
			return nil, nil, "", fmt.Errorf("sync of %s: %w: truncated answer without a new token", coll, webdav.ErrBadResponse)
		}
		newToken = r.Token
		if !r.Truncated {
			break
		}
	}
	for _, p := range order {
		if state[p] {
			removed = append(removed, p)
		} else {
			changed = append(changed, p)
		}
	}
	return changed, removed, newToken, nil
}
