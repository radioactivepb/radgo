//go:build unix

package staging

import "git.radon.win/radon/radgo/radui/platform/wayland"

// The bindings of xdg-activation-v1 and xdg-dialog-v1 have graduated.
// These names stay for code written against them.
type (
	// Activation is [wayland.Activation].
	//
	// Deprecated: use [wayland.Activation] instead.
	Activation = wayland.Activation
	// ActivationToken is [wayland.ActivationToken].
	//
	// Deprecated: use [wayland.ActivationToken] instead.
	ActivationToken = wayland.ActivationToken
	// WmDialog is [wayland.WmDialog].
	//
	// Deprecated: use [wayland.WmDialog] instead.
	WmDialog = wayland.WmDialog
	// Dialog is [wayland.Dialog].
	//
	// Deprecated: use [wayland.Dialog] instead.
	Dialog = wayland.Dialog
)
