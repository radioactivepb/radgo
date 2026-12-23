package assoc

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestExecAppImage(t *testing.T) {
	testutil.CheckAppImageSelf(t, func() (string, error) {
		c, err := App{}.exec()
		if err != nil {
			return "", err
		}
		return c[0], nil
	})
}
