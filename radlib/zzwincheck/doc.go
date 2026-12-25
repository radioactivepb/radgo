// Package zzwincheck is a throwaway set of checks, run as Windows tests,
// for parts of radgo that had not been run on a real Windows PC. It has
// no code of its own and is not meant to be committed.
//
// Run on Windows 11, in a logged-in, unlocked desktop session:
//
//	set RADUI_E2E=1
//	go test -v -count=1 -timeout 60m ./radlib/zzwincheck/
//
// RADUI_E2E=1 allows the tests that open windows; without it they skip.
// Every test runs in a process of its own (the test binary started again
// for that one test), so a hang, a deadlock or a crash fails that test
// only.
package zzwincheck
