//go:build !unix && !windows

package tray

import (
	"context"
	"image"
)

// Tray is unavailable on this system.
type Tray struct{}

// New returns ErrUnavailable.
func New(context.Context, *Options) (*Tray, error) { return nil, ErrUnavailable }

func (*Tray) Close() error                     { return nil }
func (*Tray) Poll()                            {}
func (*Tray) SetTitle(string)                  {}
func (*Tray) SetIcon(string)                   {}
func (*Tray) SetImage(image.Image, bool)       {}
func (*Tray) SetAttention(string, image.Image) {}
func (*Tray) SetTooltip(string)                {}
func (*Tray) SetStatus(Status)                 {}
func (*Tray) SetMenu([]*MenuItem)              {}

// CloseMenu does nothing: there is no menu.
//
// Experimental: new in 0.6.
func (*Tray) CloseMenu() {}
