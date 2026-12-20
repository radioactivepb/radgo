// Package charthook lets package widget/chart show a tooltip that
// follows the pointer, which package widget has no exported API for.
// Package widget fills the variables when it is initialised; nothing
// else may set them.
//
// The hooks exist because package widget is Stable and package chart
// is Experimental (API.md): new exported API in widget would be inside
// the compatibility promise at once. See also termhook.
package charthook

import "git.radon.win/radon/radgo/radui/gfx"

// ShowTip shows content (a widget.Widget that takes no input) in the
// tooltip bubble of owner's Root (owner is a widget.Widget), centred on
// window point at and above it, or below it where there is no room
// above. text is the content as plain text: the bubble's accessible
// name. Called again for the same owner it swaps the content and moves
// the bubble. The bubble closes as any tooltip does: on a press, a key,
// the pointer leaving owner, or owner leaving the tree. It does nothing
// when owner has no Root.
var ShowTip func(owner, content any, text string, at gfx.Point)

// Shown reports whether owner's bubble is up: false after the Root
// closed it.
var Shown func(owner any) bool

// HideTip hides the bubble if owner shows one.
var HideTip func(owner any)
