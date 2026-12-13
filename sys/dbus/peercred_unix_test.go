//go:build unix

package dbus

import "testing"

func TestPeerUIDSocketpair(t *testing.T) {
	a, _ := socketPair(t)
	checkPeerUID(t, &Conn{conn: a})
}
