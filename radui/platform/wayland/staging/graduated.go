//go:build unix

package staging

import "git.radon.win/radon/radgo/radui/platform/wayland"

// The bindings of xdg-activation-v1 and xdg-dialog-v1 have graduated.
// These names stay for code written against them.
type (
	// Activation is [wayland.Activation].
	Activation = wayland.Activation
	// ActivationToken is [wayland.ActivationToken].
	ActivationToken = wayland.ActivationToken
	// WmDialog is [wayland.WmDialog].
	WmDialog = wayland.WmDialog
	// Dialog is [wayland.Dialog].
	Dialog = wayland.Dialog
)
