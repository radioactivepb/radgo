//go:build !darwin

package widget

import "git.radon.win/radon/radui-go/v2/window"

// ModCommand is the platform's primary shortcut modifier: Command on
// macOS, Control elsewhere.
//
// Deprecated: use window.ModPrimary, which it equals.
const ModCommand = window.ModPrimary

// ModWord is the modifier that makes arrow keys and Backspace work on
// words: Option on macOS, Control elsewhere.
const ModWord = window.ModCtrl

const macKeys = false

// dragCopyMod is the key that makes a drag copy rather than move.
const dragCopyMod = window.ModCtrl
