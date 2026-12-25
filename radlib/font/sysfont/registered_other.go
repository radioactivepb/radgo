//go:build !windows

package sysfont

// registeredFiles lists the font files the system names apart from its font
// directories: only Windows has such a list. A variable for tests.
var registeredFiles = func() []string { return nil }
