package instance_test

import (
	"errors"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radlib/internal/privilege"
)

// TestRefuseInHelper: inside a sys/elevate helper the package must not
// touch the user's folders (SR0 I4).
func TestRefuseInHelper(t *testing.T) {
	old := os.Args
	os.Args = []string{old[0], privilege.HelperArg}
	defer func() { os.Args = old }()
	_, err := instance.Lock("org.example.HelperTest", &instance.Options{Dir: t.TempDir()})
	if !errors.Is(err, privilege.ErrHelperMode) {
		t.Fatalf("in helper mode: %v", err)
	}
	if err := instance.Send(t.Context(), "org.example.HelperTest", &instance.Options{Dir: t.TempDir()}, instance.Message{}); !errors.Is(err, privilege.ErrHelperMode) {
		t.Fatalf("Send in helper mode: %v", err)
	}
}
