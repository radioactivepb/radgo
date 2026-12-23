// Package termtest runs terminal code against a real pty whose output
// feeds a text/vt screen, so tests can type keys and check what a user
// would see. It is for tests only, on Linux and macOS (it is empty
// elsewhere).
package termtest
