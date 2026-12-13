// Package run386 holds no code. Its test runs the sys/ffi/dynlink tests
// on linux/386 in a child go test, because a test binary that links
// dynlink is dynamically linked against 32-bit glibc and cannot even
// start (so cannot skip itself) on a machine without the i386 loader
// /lib/ld-linux.so.2. Here the test skips with a clear message instead.
//
// dynlink's own test files build on linux/386 only with -tags dynlink386,
// which this test adds; use that tag directly to pass -run or -count:
//
//	GOARCH=386 go test -tags dynlink386 -count=3 -run Signal ./sys/ffi/dynlink/
//
// Environment:
//
//   - RADLIB_REQUIRE_386_GLIBC=1 turns the skip into a failure (CI sets it,
//     so a broken install cannot pass silently);
//   - RADLIB_386_LOADER=/path/to/ld-linux.so.2 uses another i386 loader,
//     such as /usr/lib32/ld-linux.so.2 where libc6-i386 does not install
//     /lib/ld-linux.so.2 (Ubuntu 24.04).
package run386
