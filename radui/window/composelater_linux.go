package window

import "git.radon.win/radon/radgo/radui/platform/wayland/xkb/compose"

// composing is the state of a Compose sequence. Its table, a file of
// thousands of lines, is read while the first window comes up, which
// doesn't need it; the first key waits for what is left.
type composing struct {
	loaded chan *compose.State // nil until load
	state  *compose.State      // nil without a Compose table
}

// loadCompose is compose.Load. A variable for tests.
var loadCompose = compose.Load

// load starts reading the table, the first time.
func (c *composing) load() {
	if c.loaded != nil {
		return
	}
	ch := make(chan *compose.State, 1)
	c.loaded = ch
	load := loadCompose
	go func() {
		defer close(ch)
		if t, err := load(); err == nil {
			ch <- t.NewState()
		}
	}()
}

// Feed is compose.State's.
func (c *composing) Feed(sym uint32) (compose.Result, string) {
	if c.state == nil && c.loaded != nil {
		c.state = <-c.loaded // nil at once where there was no table
	}
	return c.state.Feed(sym)
}

// Active is compose.State's: false while nothing was fed.
func (c *composing) Active() bool { return c.state.Active() }

// Reset is compose.State's.
func (c *composing) Reset() { c.state.Reset() }
