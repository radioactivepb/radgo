package lsp

import (
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// URI is a document URI as LSP sends it, such as
// "file:///home/me/src/main.go". Compare URIs from the server with ones
// the program made only after Normalize: servers differ in how they
// percent-encode and write Windows drive letters.
type URI string

// FileURI returns the file: URI of path, made absolute first. On Windows
// a drive path C:\a b\x.go becomes file:///C:/a%20b/x.go and a UNC path
// \\server\share\x.go becomes file://server/share/x.go.
func FileURI(path string) URI {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return fileURI(path, runtime.GOOS == "windows")
}

// fileURI is FileURI for the given system, without making path absolute.
func fileURI(path string, windows bool) URI {
	host := ""
	if windows {
		path = strings.ReplaceAll(path, `\`, "/")
		if strings.HasPrefix(path, "//") { // UNC: //server/share/...
			rest := path[2:]
			i := strings.IndexByte(rest, '/')
			if i < 0 {
				i = len(rest)
			}
			host, path = rest[:i], rest[i:]
		} else if len(path) >= 2 && path[1] == ':' {
			path = "/" + strings.ToUpper(path[:1]) + path[1:]
		}
	}
	if path == "" {
		path = "/"
	}
	u := url.URL{Scheme: "file", Host: host, Path: path}
	return URI(u.String())
}

// Path returns the local file path of a file: URI. Other schemes give an
// error wrapping ErrUnsupported.
//
// On Windows the path can name another computer or a device, such as
// \\server\share\x.go. Only looking at such a file connects to that
// computer and signs in there with the user's account, so check a path
// that comes from a server before using it: one on this computer starts
// with a drive, as in C:\x.go.
func (u URI) Path() (string, error) { return uriPath(u, runtime.GOOS == "windows") }

func uriPath(u URI, windows bool) (string, error) {
	p, err := url.Parse(string(u))
	if err != nil {
		return "", fmt.Errorf("lsp: uri %q: %w", string(u), err)
	}
	if !strings.EqualFold(p.Scheme, "file") {
		return "", fmt.Errorf("lsp: uri %q: %w", string(u), ErrUnsupported)
	}
	path := p.Path
	host := p.Host
	if strings.EqualFold(host, "localhost") {
		host = ""
	}
	if !windows {
		if host != "" {
			return "", fmt.Errorf("lsp: uri %q: a host is not supported here: %w", string(u), ErrUnsupported)
		}
		return path, nil
	}
	if host != "" {
		return `\\` + host + strings.ReplaceAll(path, "/", `\`), nil
	}
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = strings.ToUpper(path[1:2]) + path[2:]
	}
	return strings.ReplaceAll(path, "/", `\`), nil
}

// Normalize returns u in one canonical form, so that two URIs for the same
// file compare equal: a file: URI is decoded and encoded again the way
// FileURI does (so "file:///c%3A/x" and "file:///C:/x" agree); other
// URIs are returned as they are.
func (u URI) Normalize() URI {
	p, err := url.Parse(string(u))
	if err != nil || !strings.EqualFold(p.Scheme, "file") {
		return u
	}
	host := p.Host
	if strings.EqualFold(host, "localhost") {
		host = ""
	}
	path := p.Path
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = "/" + strings.ToUpper(path[1:2]) + path[2:]
	}
	if path == "" {
		path = "/"
	}
	n := url.URL{Scheme: "file", Host: host, Path: path}
	return URI(n.String())
}
