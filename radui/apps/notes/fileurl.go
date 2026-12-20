package main

import (
	"net/url"
	"runtime"
	"strings"
)

// fileURL returns the file: URL (RFC 8089) for the absolute path p,
// percent-encoding spaces, '#', '%' and the like. With windows set, p is
// a Windows path: a drive path C:\x becomes file:///C:/x (the leading
// slash before the drive letter is required) and a UNC path
// \\server\share\x becomes file://server/share/x.
func fileURL(p string, windows bool) string {
	u := url.URL{Scheme: "file"}
	if windows {
		p = strings.ReplaceAll(p, `\`, "/")
		if strings.HasPrefix(p, "//") {
			host, rest, _ := strings.Cut(p[2:], "/")
			u.Host, p = host, "/"+rest
		} else if len(p) >= 2 && p[1] == ':' {
			p = "/" + p
		}
	}
	u.Path = p
	return u.String()
}

// localFileURL is fileURL for the running platform.
func localFileURL(p string) string { return fileURL(p, runtime.GOOS == "windows") }
