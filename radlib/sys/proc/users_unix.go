//go:build linux || darwin

package proc

import (
	"os/user"
	"strconv"
)

// userNames caches UID to name lookups for one listing.
type userNames map[int]string

func (u userNames) name(uid int) string {
	if n, ok := u[uid]; ok {
		return n
	}
	n := strconv.Itoa(uid)
	if us, err := user.LookupId(n); err == nil {
		n = us.Username
	}
	u[uid] = n
	return n
}
