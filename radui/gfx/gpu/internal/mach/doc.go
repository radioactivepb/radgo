// Package mach connects an app on macOS with a process that it starts: the
// two share memory and hand each other Mach ports, which stand for things
// that can't go through a pipe, such as an IOSurface.
//
// The app opens a [Door] and gives its name to the process, which knocks.
// The app then has a [Port] to send to, and the process an [Inbox].
package mach
