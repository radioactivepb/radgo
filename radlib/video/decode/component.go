package decode

import (
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radlib/media"
)

// Component is a decoder that is neither part of this module nor of the
// system: a library that the user's computer gets by itself, under a licence
// that asks something of the apps that use it. Open uses one only where
// nothing else decodes the video and [Options].Allow says so.
//
// An app that allows one has to
//
//   - let its user turn it on and off, and show Credit next to that switch,
//   - show License where it shows its other licences,
//   - leave the library out of its own package and its downloads: the user
//     installs it from the system's package manager.
//
// The library runs in a process of its own, so a fault in it doesn't end the app.
//
// The switch may be on from the start. Read License yourself: it has more, as
// that it is for personal use and for uses that nobody is paid for.
//
// Which components there are depends on the system and will change. An app that
// makes its settings from Components keeps working then; without any it has
// nothing to show.
//
// OpenH264's fees are paid only for the library that Cisco gives out, as
// Fedora's package from the repository fedora-cisco-openh264 is. Other
// distributions build it themselves; what applies there is between them, their
// users and the owners of the patents. This package can't tell the two apart.
type Component struct {
	ID      string   // to keep in the app's settings
	Name    string   // to show to the user
	Codecs  []string // what it decodes
	Credit  string   // to show next to the switch
	License string   // to show with the app's licences

	check func() error
	open  func(media.Track, Options) (backend, error)
}

// Components returns the components that there are for this system, installed or
// not. It is empty on most.
func Components() []Component {
	var out []Component
	for _, c := range components() {
		c.Codecs = slices.Clone(c.Codecs)
		out = append(out, c)
	}
	return out
}

// Check returns nil if the component is installed and works, and otherwise an
// error that says what to install. It loads the library, which takes a few
// milliseconds.
func (c Component) Check() error {
	if c.check == nil {
		return fmt.Errorf("%w: no component", ErrUnsupported)
	}
	return c.check()
}

// openComponent opens the track with the first component that is allowed and
// can. why is what the other decoders said.
func openComponent(t media.Track, o Options, why error) (backend, error) {
	for _, c := range components() {
		if !slices.Contains(c.Codecs, t.Codec) {
			continue
		}
		if o.Allow == nil || !o.Allow(c.ID) {
			why = fmt.Errorf("%w; %s, which could decode it, is not turned on", why, c.Name)
			continue
		}
		b, err := c.open(t, o)
		if err == nil {
			return b, nil
		}
		why = errors.Join(why, err)
	}
	return nil, why
}
