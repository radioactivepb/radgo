//go:build !unix

// Package portal is a client for the XDG desktop portal, which exists
// only on Unix desktops. On other systems the package is empty: guard its
// use with a build constraint (//go:build unix).
package portal
