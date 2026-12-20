//go:build unix && !darwin

package launcher

import (
	"context"
	"errors"
	"hash/fnv"
	"strconv"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// The Unity LauncherEntry API: a signal, sent by the application, that
// launchers match on the interface alone.
const (
	unityIface = "com.canonical.Unity.LauncherEntry"
	unityPath  = "/com/canonical/unity/launcherentry/"
)

type unity struct {
	bus  *dbus.Client
	uri  string // application://ID.desktop
	path string
}

func newBackend(ctx context.Context, o *Options) (backend, error) {
	id, err := desktopID(o.DesktopID)
	if err != nil {
		return nil, err
	}
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, errors.Join(ErrUnavailable, err)
	}
	u := &unity{bus: bus, uri: "application://" + id + ".desktop"}
	// libunity names the object after a hash of the URI; launchers
	// match the interface, not the path.
	h := fnv.New32a()
	h.Write([]byte(u.uri))
	u.path = unityPath + strconv.FormatUint(uint64(h.Sum32()), 10)
	return u, nil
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

func (u *unity) apply(st state, _ field) error {
	return u.bus.Emit(u.path, unityIface, "Update", "sa{sv}", u.uri, props(st))
}

// close sends the cleared state whatever st was: the signal always
// carries the whole state, and the entry is the application's own.
func (u *unity) close(state) error {
	err := u.apply(initialState(), fieldAll)
	return errors.Join(err, u.bus.Close())
}
