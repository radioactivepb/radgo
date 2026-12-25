// Package metal draws with Metal on Macs with Apple silicon. It calls the
// system's libraries through package objc, inside the app. It implements
// package device.
//
// The shaders are in the directory shaders. The system compiles them when
// the device is opened, and keeps the result.
package metal
