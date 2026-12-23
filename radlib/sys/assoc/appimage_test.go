package assoc

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestExecAppImage(t *testing.T) {
	testutil.CheckAppImageSelf(t, func() (string, error) { return App{}.exec()[0], nil })
}
