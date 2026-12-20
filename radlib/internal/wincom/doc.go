// Package wincom calls COM and WinRT from pure Go, and implements COM
// objects in Go, for radlib's Windows backends (sys/netmon, sys/notify).
// It is internal: its API may change with them.
//
// Call, Release and QueryInterface call methods of an object by vtable
// slot; Thread is an OS thread in the multithreaded apartment that runs
// functions; HString, ActivationFactory and ActivateInstance reach WinRT
// classes; NewObject makes a COM object whose methods are Go functions,
// for event handlers and callbacks. The parts that do not call Windows
// (GUID parsing, WinRT parameterized interface IDs, the object table)
// build everywhere so they are tested on every system.
//
// The older private copies of these helpers in sys/launcher, sys/trash
// and text/ocr are not folded in yet (a follow-up).
package wincom
