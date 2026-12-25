package mach

// userInteractive is QOS_CLASS_USER_INTERACTIVE, which AppKit's main thread
// has.
const userInteractive = 0x21

// Urgent has macOS run this thread as readily as one that draws a window:
// one that nobody sees can be put on a slow core. The goroutine must be
// locked to its thread.
func Urgent() error { return call("pthread_set_qos_class_self_np", userInteractive, 0) }
