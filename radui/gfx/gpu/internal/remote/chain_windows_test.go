package remote

import (
	"errors"
	"image"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

func init() {
	if Wanted() && os.Getenv(fakeVariable) == "chain" {
		Serve(System{
			Open:  func(o Options) (device.Device, error) { return chainFake{&fake{Options: o}}, nil },
			Order: Chains{}.Order,
		})
	}
}

// chainFake can't make chains, and needs long to say so.
type chainFake struct{ *fake }

func (chainFake) NewChain(uintptr, image.Point, func()) (device.WindowChain, error) {
	time.Sleep(300 * time.Millisecond)
	return nil, errors.New("no chain")
}

// A chain that nobody waited for and that then couldn't be made is gone, and
// the window free again.
func TestChainLateInVain(t *testing.T) {
	t.Setenv(fakeVariable, "chain")
	d, err := Open(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.mu.Lock()
	d.lim.texture = 50 * time.Millisecond
	d.mu.Unlock()
	c, err := d.NewChain(0, image.Pt(10, 10), func() {})
	if !errors.Is(err, device.ErrBusy) {
		t.Fatal(err)
	}
	if !c.Late() {
		t.Error("not late")
	}
	c.Close()
	select {
	case <-c.Gone():
	case <-time.After(5 * time.Second):
		t.Error("not gone")
	}
	if err := d.Err(); err != nil {
		t.Errorf("the device is lost: %v", err)
	}
}
