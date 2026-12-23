package privilege

import (
	"errors"
	"fmt"
)

// ErrHelperMode is the error of a package that writes to the user's
// folders when it is called inside a sys/elevate helper (SR0 I4). Those
// folders belong to the user, who can plant links there, and the helper
// runs with administrator rights.
var ErrHelperMode = errors.New("refusing to run inside a sys/elevate helper (call elevate.Serve first in main)")

// RefuseHelper returns an error naming pkg when this process is a
// sys/elevate helper, and nil otherwise.
func RefuseHelper(pkg string) error {
	if HelperMode() {
		return fmt.Errorf("%s: %w", pkg, ErrHelperMode)
	}
	return nil
}
