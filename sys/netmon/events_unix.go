//go:build unix

package netmon

import "os"

// readEvents calls changed for every message read from f (a netlink or
// routing socket) until the returned function closes it.
func readEvents(f *os.File, changed func()) func() {
	go func() {
		buf := make([]byte, 16<<10)
		for {
			if _, err := f.Read(buf); err != nil {
				return
			}
			changed()
		}
	}()
	return func() { f.Close() }
}
