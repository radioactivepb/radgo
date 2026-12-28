// Package openh264 decodes H.264 with OpenH264, Cisco's C library, where the
// user's Linux has it.
//
// The library isn't part of this module and must not become part of it, or of
// an app's package: Cisco pays the patent fees only for the copy that it made
// and that the user's computer got from it by itself. LICENSE.txt has the
// conditions; package decode passes them on to apps.
//
// The library runs in a process of its own (internal/chelper). So the app
// stays a static program without C, and a video that makes the library crash
// ends that process and not the app.
//
// Nothing outside radlib/video/decode imports this package, and its names are
// in no public API: another decoder can take its place.
//
// # What it decodes
//
// Baseline, Main and High with 8 bits and 4:2:0. Not interlaced video, 10 bits,
// 4:2:2, 4:4:4 or gray, and not slice groups or data partitioning.
//
// It isn't exact. Version 2.6.0 makes small mistakes in B frames with blocks of
// 16x8 and 8x16, which most files have; 2.7.0 makes far fewer. The decoder uses
// one thread: with more, versions before 2.7.0 can hang.
package openh264

import (
	_ "embed"
	"errors"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// License is the text that comes with Cisco's library, which an app that uses
// it has to show.
//
//go:embed LICENSE.txt
var License string

// Credit is what an app has to show where its user can turn the library on and
// off.
const Credit = "OpenH264 Video Codec provided by Cisco Systems, Inc."

var (
	// ErrMissing is wrapped by the errors of Open if the library isn't
	// installed, or only the empty one that stands in for it on Fedora.
	ErrMissing = errs.Unsupported("OpenH264 isn't installed")
	// ErrOld is wrapped by the errors of Open for a library with known
	// security holes.
	ErrOld = errs.Unsupported("OpenH264 is too old")
	// ErrData is wrapped by the errors for damaged packets.
	ErrData = errors.New("openh264: damaged video")
	// ErrLost is wrapped by the errors after which the decoder is of no more
	// use.
	ErrLost = errors.New("openh264: the decoder is lost")
)
