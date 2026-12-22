//go:build unix && !linux && !darwin

package sound

import "net"

// writeWithCreds writes p. How a user ID is attached differs between the
// BSDs; the cookie, which PulseAudio puts in the home folder, lets the
// program in.
func writeWithCreds(c net.Conn, p []byte) (int, error) { return c.Write(p) }
