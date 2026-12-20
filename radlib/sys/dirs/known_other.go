//go:build !windows

package dirs

// knownFolder is only needed on Windows.
var knownFolder func(Folder) string
