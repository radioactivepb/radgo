//go:build (!unix && !windows) || darwin

package screenshot

import (
	"context"
	"image"
)

func screen(context.Context, *Options) (*Shot, error)                { return nil, ErrUnsupported }
func area(context.Context, image.Rectangle, *Options) (*Shot, error) { return nil, ErrUnsupported }
func window(context.Context, uintptr, *Options) (*Shot, error)       { return nil, ErrUnsupported }
func pick(context.Context, *Options) (*Shot, error)                  { return nil, ErrUnsupported }
func monitors(context.Context) ([]Monitor, error)                    { return nil, ErrUnsupported }
func hasPermission() bool                                            { return true }
func requestPermission() bool                                        { return true }
