// Package xkb parses XKB keymaps, the text format Wayland compositors send
// with wl_keyboard.keymap, and turns key codes plus modifier state into
// keysyms and text. It is written from scratch; libxkbcommon is the
// reference for behaviour.
//
// Supported: keycodes and aliases, key types with map and preserve,
// virtual modifiers resolved through interprets and modifier_map (or given
// explicitly), automatic type selection, multiple groups with wrap, clamp
// and redirect, multi-keysym levels, Caps Lock and Control transformations,
// and keysym names, Unicode keysyms and keysym-to-text conversion. Actions
// are not interpreted: on Wayland the compositor runs the modifier state
// machine and sends the resulting masks, which State.UpdateMask applies.
//
// Keycodes are XKB keycodes: Linux evdev codes plus 8.
package xkb
