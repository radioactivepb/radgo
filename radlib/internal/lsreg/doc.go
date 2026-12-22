// Package lsreg registers macOS app bundles with Launch Services by path
// and by bundle identifier. sys/assoc uses it for the running program and
// app/install for a bundle it has just moved: after the move the running
// program's own NSBundle still names the old place and has no identifier,
// so nothing here asks the main bundle. It has code on macOS only.
package lsreg
