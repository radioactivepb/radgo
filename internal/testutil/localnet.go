package testutil

import (
	"os"
	"runtime"
	"testing"
)

// SkipIfNoLocalNetwork skips a test that needs link-local multicast (mDNS)
// on a GitHub-hosted macOS runner. macOS 15 and later gate multicast behind
// the Local Network privacy permission, which an unsigned test binary on a
// headless runner never gets, so the packets are dropped without an error.
// A real Mac asks the user once and the test runs.
func SkipIfNoLocalNetwork(tb testing.TB) {
	tb.Helper()
	if runtime.GOOS == "darwin" && os.Getenv("GITHUB_ACTIONS") == "true" {
		tb.Skip("macOS Local Network privacy blocks multicast on GitHub runners")
	}
}
