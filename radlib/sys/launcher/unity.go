//go:build unix && !darwin

package launcher

import (
	"context"
	"errors"
	"hash/fnv"
	"strconv"
	"sync"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// The Unity LauncherEntry API: a signal, sent by the application, that
// launchers match on the interface alone.
const (
	unityIface = "com.canonical.Unity.LauncherEntry"
	unityPath  = "/com/canonical/unity/launcherentry/"
)

// unityIcon is the icon of one desktop ID. A launcher takes each signal
// for the icon's whole state and forgets it with the connection that
// sent it, so the Entries of one ID share the connection and the state:
// each changes its own part of it.
type unityIcon struct {
	bus  *dbus.Client
	uri  string // application://ID.desktop
	path string
	refs int // Entries; guarded by unityIcons

	mu    sync.Mutex
	st    state
	setBy [3]*unity // the Entry that last set each field, in field order
}

// unityIcons are the icons that have Entries, by URI.
var unityIcons = struct {
	sync.Mutex
	m map[string]*unityIcon
}{m: map[string]*unityIcon{}}

// unity is one Entry's hold on an icon.
type unity struct{ icon *unityIcon }

func newBackend(ctx context.Context, o *Options) (backend, error) {
	id, err := desktopID(o.DesktopID)
	if err != nil {
		return nil, err
	}
	uri := "application://" + id + ".desktop"
	if u := shareIcon(uri, nil); u != nil {
		return u, nil
	}
	// Connect without the lock, which Entries of other IDs need too.
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, errors.Join(ErrUnavailable, err)
	}
	// libunity names the object after a hash of the URI; launchers
	// match the interface, not the path.
	h := fnv.New32a()
	h.Write([]byte(uri))
	u := shareIcon(uri, &unityIcon{bus: bus, uri: uri,
		path: unityPath + strconv.FormatUint(uint64(h.Sum32()), 10), st: initialState()})
	if u.icon.bus != bus {
		bus.Close() // another New was first
	}
	return u, nil
}

// shareIcon takes a hold on the icon of uri, on mine when there is none
// that is still connected. It returns nil when there is none and mine is
// nil.
func shareIcon(uri string, mine *unityIcon) *unity {
	unityIcons.Lock()
	defer unityIcons.Unlock()
	ic := unityIcons.m[uri]
	if ic != nil {
		select {
		case <-ic.bus.Done():
			ic = nil // the bus went away: start over
		default:
		}
	}
	if ic == nil {
		if mine == nil {
			return nil
		}
		ic = mine
		unityIcons.m[uri] = ic
	}
	ic.refs++
	return &unity{ic}
}

// props is the Update signal's property dictionary for st: the whole
// state each time, so a launcher that starts late catches up with the
// next change.
func props(st state) map[string]any {
	return map[string]any{
		"count":            int64(st.count),
		"count-visible":    st.count > 0,
		"progress":         max(st.progress, 0),
		"progress-visible": st.progress >= 0,
		"urgent":           st.urgent,
	}
}

// send signals st, and keeps it when that worked. ic.mu is held.
func (ic *unityIcon) send(st state) error {
	if err := ic.bus.Emit(ic.path, unityIface, "Update", "sa{sv}", ic.uri, props(st)); err != nil {
		return err
	}
	ic.st = st
	return nil
}

// take copies the fields of from named by what into st.
func take(st *state, from state, what field) {
	if what&fieldCount != 0 {
		st.count = from.count
	}
	if what&fieldProgress != 0 {
		st.progress = from.progress
	}
	if what&fieldUrgent != 0 {
		st.urgent = from.urgent
	}
}

func (u *unity) apply(st state, what field) error {
	ic := u.icon
	ic.mu.Lock()
	defer ic.mu.Unlock()
	next := ic.st
	take(&next, st, what)
	if err := ic.send(next); err != nil {
		return err
	}
	for i := range ic.setBy {
		if what&(1<<i) != 0 {
			ic.setBy[i] = u
		}
	}
	return nil
}

// close takes away what this Entry set last. The last Entry of an icon
// sends the cleared state whatever it set: the signal always carries the
// whole state, and the icon is the application's own.
func (u *unity) close(state) error {
	unityIcons.Lock()
	defer unityIcons.Unlock()
	ic := u.icon
	ic.mu.Lock()
	defer ic.mu.Unlock()
	ic.refs--
	if ic.refs == 0 {
		if unityIcons.m[ic.uri] == ic {
			delete(unityIcons.m, ic.uri)
		}
		err := ic.send(initialState())
		return errors.Join(err, ic.bus.Close())
	}
	var mine field
	for i, by := range ic.setBy {
		if by == u {
			mine |= 1 << i
			ic.setBy[i] = nil
		}
	}
	next := ic.st
	take(&next, initialState(), mine)
	if next == ic.st {
		return nil
	}
	return ic.send(next)
}
