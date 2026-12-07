//go:build !darwin

package widget

import "git.radon.win/radon/radui-go/window"

// ModCommand is the platform's primary shortcut modifier: Command on
// macOS, Control elsewhere.
const ModCommand = window.ModCtrl

// ModWord is the modifier that makes arrow keys and Backspace work on
// words: Option on macOS, Control elsewhere.
const ModWord = window.ModCtrl

const macKeys = false
