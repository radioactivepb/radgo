//go:build !unix

package tray

import "image"

// Tray is unavailable on this system.
type Tray struct{}

// New returns ErrUnavailable.
func New(*Options) (*Tray, error) { return nil, ErrUnavailable }

func (*Tray) Close() error                     { return nil }
func (*Tray) Poll()                            {}
func (*Tray) SetTitle(string)                  {}
func (*Tray) SetIcon(string)                   {}
func (*Tray) SetImage(image.Image, bool)       {}
func (*Tray) SetAttention(string, image.Image) {}
func (*Tray) SetTooltip(string)                {}
func (*Tray) SetStatus(Status)                 {}
func (*Tray) SetMenu([]*MenuItem)              {}
