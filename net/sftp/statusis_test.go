package sftp

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"
)

// TestStatusErrorIs: status codes match the standard errors, so callers
// can write errors.Is(err, fs.ErrNotExist) (api-review/radlib.md).
func TestStatusErrorIs(t *testing.T) {
	for _, tc := range []struct {
		code   uint32
		target error
		want   bool
	}{
		{StatusNoSuchFile, fs.ErrNotExist, true},
		{StatusPermissionDenied, fs.ErrPermission, true},
		{StatusOpUnsupported, errors.ErrUnsupported, true},
		{StatusFailure, fs.ErrNotExist, false},
		{StatusNoSuchFile, fs.ErrPermission, false},
	} {
		err := fmt.Errorf("op: %w", &StatusError{Code: tc.code, Msg: "m"})
		if got := errors.Is(err, tc.target); got != tc.want {
			t.Errorf("status %d is %v: %v, want %v", tc.code, tc.target, got, tc.want)
		}
	}
}
