//go:build unix

package netmon

import (
	"io"
	"os"
	"syscall"
	"testing"
)

// scriptReader returns the given errors in turn (nil means a message),
// then io.EOF.
type scriptReader struct{ errs []error }

func (r *scriptReader) Read(p []byte) (int, error) {
	if len(r.errs) == 0 {
		return 0, io.EOF
	}
	err := r.errs[0]
	r.errs = r.errs[1:]
	if err != nil {
		return 0, err
	}
	return 1, nil
}

func (r *scriptReader) Close() error { return nil }

// A receive buffer overflow (ENOBUFS) must not stop the event reader. (Before
// the fix the reader stopped at the ENOBUFS and this test hung until the
// go test timeout.)
func TestReadEventsOverflow(t *testing.T) {
	enobufs := &os.PathError{Op: "read", Path: "netlink", Err: syscall.ENOBUFS}
	r := &scriptReader{errs: []error{nil, enobufs, nil, nil}}
	calls := make(chan struct{}, 10)
	stop := readEvents(r, func() { calls <- struct{}{} })
	defer stop()
	for i := 0; i < 4; i++ {
		<-calls
	}
}
