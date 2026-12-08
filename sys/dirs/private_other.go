//go:build !unix

package dirs

// checkPrivate has nothing to check where directories under the user's
// profile are private by default (Windows ACLs).
func checkPrivate(string) error { return nil }
