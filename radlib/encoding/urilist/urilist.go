// Package urilist reads and writes text/uri-list (RFC 2483, section 5),
// the format of dragged and copied files on Linux desktops, together with
// the clipboard formats file managers use to tell "cut" from "copy".
//
//	uris, err := urilist.Parse(data, nil)          // from a drop or the clipboard
//	path, err := urilist.FilePathWith(uris[0],     // "file:///home/me/a%20b.txt" -> "/home/me/a b.txt"
//		&urilist.PathOptions{LocalOnly: true}) // refuse file://server/... from an untrusted drop
//
// For copy and paste between file managers, Files bundles the paths and
// the cut flag and writes each format a clipboard owner should offer:
//
//	f := urilist.Files{Paths: []string{"/home/me/report.pdf"}, Cut: true}
//	list, _ := f.URIList()   // text/uri-list
//	gnome, _ := f.GNOME()    // x-special/gnome-copied-files (Nautilus, Nemo, Thunar)
//	kde := f.KDECut()        // application/x-kde-cutselection (Dolphin)
//
// and ParseClipboard reads them back, whichever the other program
// offered.
//
// File URIs follow RFC 8089: an absolute path, percent-encoded, with an
// empty host. "localhost" is accepted as the host when reading; a host
// with userinfo ("user@host") is refused. On
// Windows, drive paths become "file:///C:/dir/file" and UNC paths
// "file://server/share/file".
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Copy, cut and paste of files were checked both ways against Thunar
// 4.18, Nautilus 46 and Dolphin 23.08 on X11. Parse was compared with
// GLib 2.80's g_uri_list_extract_uris, FilePath with
// g_filename_from_uri and what FileURI writes is read back by it. The
// Windows mapping agrees with the cases of Wine's shlwapi tests, which
// are run on Windows, where both accept a URI, except that a drive
// letter after a server name stays a folder. It has not been run against
// Windows itself, and drag and drop with other programs has not been
// tried.
package urilist

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// MIME types of the formats this package reads and writes.
const (
	// MIMEType is text/uri-list (RFC 2483).
	MIMEType = "text/uri-list"
	// MIMEGNOME is GNOME's copied-files format: "copy" or "cut", then
	// one URI per line.
	MIMEGNOME = "x-special/gnome-copied-files"
	// MIMEKDECut is KDE's cut marker: "1" when the files were cut.
	MIMEKDECut = "application/x-kde-cutselection"
)

// DefaultMaxURIs is the most URIs Parse returns when Options.MaxURIs is
// zero.
const DefaultMaxURIs = 1 << 16

// Errors.
var (
	// ErrTooLarge is returned when a list has more than the allowed
	// number of URIs.
	ErrTooLarge = errors.New("urilist: too many URIs")
	// ErrInvalid is returned when a URI cannot be written in a list
	// (it is empty, starts with '#', has a space, tab or form feed at either
	// end, or contains a line break or NUL).
	ErrInvalid = errors.New("urilist: invalid URI")
	// ErrNotFile is returned by FilePath for a URI that is not a file
	// URI naming a local absolute path, and by FileURI for a relative
	// path.
	ErrNotFile = errors.New("urilist: not a local file")
)

// Options limits Parse and ParseClipboard. A nil *Options means all
// defaults.
type Options struct {
	// MaxURIs is the most URIs accepted. Zero means DefaultMaxURIs and
	// a negative value means no limit.
	MaxURIs int
}

// max returns the URI limit, or -1 for no limit.
func (o *Options) max() int {
	switch {
	case o == nil || o.MaxURIs == 0:
		return DefaultMaxURIs
	case o.MaxURIs < 0:
		return -1
	}
	return o.MaxURIs
}

// space is the white space trimmed from around a URI: what GLib trims.
const space = " \t\n\f\r"

// Parse returns the URIs in a text/uri-list, in order. Lines may end in
// CRLF, LF or CR; lines starting with '#' are comments, and blank lines
// and lines containing NUL are skipped; spaces, tabs and form feeds around a
// URI are trimmed, and so are NUL bytes at the end of b, with which some
// programs end their data. URIs are returned as written, without checking
// or unescaping them. It returns an error wrapping ErrTooLarge when there
// are more than the allowed number of URIs. The result does not alias b.
func Parse(b []byte, opt *Options) ([]string, error) {
	return parseLines(b, 0, opt.max())
}

func parseLines(b []byte, skip, max int) ([]string, error) {
	var out []string
	b = bytes.TrimRight(b, "\x00")
	for len(b) > 0 {
		line := b
		if i := bytes.IndexAny(b, "\r\n"); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			b = nil
		}
		line = bytes.Trim(line, space)
		if len(line) == 0 || line[0] == '#' || bytes.IndexByte(line, 0) >= 0 {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		if max >= 0 && len(out) == max {
			return nil, fmt.Errorf("urilist: more than %d URIs: %w", max, ErrTooLarge)
		}
		out = append(out, string(line))
	}
	return out, nil
}

// Format writes uris as a text/uri-list: each URI followed by CRLF, as
// RFC 2483 asks. It returns an error wrapping ErrInvalid for a URI that
// cannot be written as a line of the list.
func Format(uris []string) ([]byte, error) {
	var b bytes.Buffer
	for _, u := range uris {
		if err := checkLine(u); err != nil {
			return nil, err
		}
		b.WriteString(u)
		b.WriteString("\r\n")
	}
	return b.Bytes(), nil
}

func checkLine(u string) error {
	if strings.Trim(u, space) != u || u == "" || u[0] == '#' || strings.ContainsAny(u, "\r\n\x00") {
		return fmt.Errorf("urilist: %q: %w", u, ErrInvalid)
	}
	return nil
}

const windows = filepath.Separator == '\\'

// FileURI returns the file URI for an absolute path on this system,
// percent-encoding everything outside the URI path characters (spaces,
// '#', '?', '%', non-ASCII bytes). It returns an error wrapping
// ErrNotFile for a relative path, and on Windows for a device path
// (\\.\ or \\?\) or a UNC server name FilePath would refuse.
func FileURI(path string) (string, error) {
	return fileURI(path, windows)
}

func fileURI(path string, win bool) (string, error) {
	u := &url.URL{Scheme: "file"}
	if win {
		path = strings.ReplaceAll(path, `\`, "/")
		switch {
		case len(path) >= 3 && isLetter(path[0]) && path[1] == ':' && path[2] == '/':
			u.Path = "/" + path
		case strings.HasPrefix(path, "//") && len(path) > 2 && path[2] != '/':
			host, rest, _ := strings.Cut(path[2:], "/")
			if !uncHost(host) {
				return "", fmt.Errorf("%w: %q", ErrNotFile, path)
			}
			u.Host, u.Path = host, "/"+rest
		default:
			return "", fmt.Errorf("%w: %q", ErrNotFile, path)
		}
	} else {
		if !strings.HasPrefix(path, "/") {
			return "", fmt.Errorf("%w: %q", ErrNotFile, path)
		}
		u.Path = path
	}
	return u.String(), nil
}

func isLetter(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

// FilePath returns the local path a file URI names, unescaped. The
// scheme is matched without regard to case, and a query or fragment is
// ignored: a '?' or '#' in a file name has to be escaped. It returns an
// error wrapping ErrNotFile for another scheme, a host other than empty
// or "localhost", a URI with userinfo ("user@host"), a path that is not
// absolute, or an escaped "/" or NUL ("%2F", "%00"), which no file name
// holds and which would change what the path means. On Windows a host
// that can name an
// SMB server gives a UNC path ("file://server/share/f" is
// \\server\share\f); hosts that would make another kind of path, such
// as "." and "?" (device paths), a port or an IPv6 literal, are refused.
//
// Security: on Windows, opening or even stat-ing a UNC path makes the
// system connect to that host and offer the user's NTLM credentials. The
// host comes from whoever supplied the URI, and a drag source is not
// trusted, so callers handling untrusted URIs should refuse paths that
// start with \\ or use ParseClipboard, which skips non-local hosts, or
// FilePathWith with LocalOnly.
//
// Experimental: remote hosts may come to be refused unless allowed, as
// their UNC paths on Windows send the user's credentials.
func FilePath(uri string) (string, error) {
	return filePath(uri, windows, true)
}

// PathOptions configures FilePathWith. A nil *PathOptions means all
// defaults, which is what FilePath does.
//
// Experimental: remote hosts may come to be refused unless allowed, as
// their UNC paths on Windows send the user's credentials.
type PathOptions struct {
	// LocalOnly refuses a URI whose host is not empty or "localhost"
	// with ErrNotFile on every system, so the URI cannot choose a
	// server: on Windows the result is never a UNC (\\server\share) or
	// device path. It says nothing about where the path is stored: a
	// drive letter may be a mapped network drive, and a path may cross
	// a symlink, junction or mount to a network file system. On other
	// systems non-local hosts are refused anyway, so it changes
	// nothing there. Zero (false) allows UNC paths as FilePath does.
	LocalOnly bool
}

// FilePathWith is FilePath with options. Set LocalOnly for URIs from
// an untrusted source such as a drag, so the URI's host cannot name a
// server (see PathOptions.LocalOnly for what that does and does not
// cover). Errors are as for FilePath.
//
// Experimental: remote hosts may come to be refused unless allowed, as
// their UNC paths on Windows send the user's credentials.
func FilePathWith(uri string, opt *PathOptions) (string, error) {
	return filePathWith(uri, windows, opt)
}

// filePathWith is FilePathWith for Windows (win) or other systems, so
// tests can cover how the options reach filePath on every host.
func filePathWith(uri string, win bool, opt *PathOptions) (string, error) {
	var o PathOptions
	if opt != nil {
		o = *opt
	}
	return filePath(uri, win, !o.LocalOnly)
}

// filePath maps a file URI to a path for Windows (win) or other
// systems. unc allows a UNC path on Windows for a host that is not
// local; without it such URIs are refused.
func filePath(uri string, win, unc bool) (string, error) {
	notFile := fmt.Errorf("%w: %q", ErrNotFile, uri)
	// The query and fragment are no part of the path, whatever they hold.
	s := uri
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if strings.Contains(strings.ToLower(s), "%2f") {
		return "", notFile
	}
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") {
		return "", notFile
	}
	p := u.Path
	if strings.ContainsRune(p, 0) {
		return "", notFile
	}
	if u.User != nil { // file://server@evil/share must not become \\evil\share
		return "", notFile
	}
	local := u.Host == "" || strings.EqualFold(u.Host, "localhost")
	if !win {
		if !local {
			return "", notFile
		}
		return p, nil
	}
	if !local {
		if !unc || !uncHost(u.Host) {
			return "", notFile
		}
		return `\\` + u.Host + strings.ReplaceAll(p, "/", `\`), nil
	}
	if len(p) >= 3 && isLetter(p[1]) && p[2] == ':' && (len(p) == 3 || p[3] == '/') {
		p = p[1:]
		if len(p) == 2 {
			p += "/"
		}
		return strings.ReplaceAll(p, "/", `\`), nil
	}
	return "", notFile
}

// uncHost reports whether h can stand as the server name of a UNC path
// without changing what kind of path it is: not "." or "?" (\\.\ and
// \\?\ are device paths), not only dots, and with none of the
// characters Windows does not allow in names, no byte of 0x80 or more (invalid
// UTF-8, or lookalikes of ".", "/" and "?"), nor ':' (a port, or an
// IPv6 literal, which UNC paths spell differently), '[', ']', '%' or '@' (userinfo).
func uncHost(h string) bool {
	if strings.Trim(h, ".") == "" {
		return false
	}
	for i := 0; i < len(h); i++ {
		if c := h[i]; c < 0x20 || c >= 0x80 || c == 0x7f || strings.IndexByte(`\/:*?"<>|[]%@`, c) >= 0 {
			return false
		}
	}
	return true
}

// Files is a set of local files on the clipboard, and whether they were
// cut (to be moved on paste) or copied.
type Files struct {
	// Paths are absolute local paths.
	Paths []string
	// Cut reports that the files are to be moved, not copied.
	Cut bool
}

// URIList returns Paths as a text/uri-list (MIMEType). It returns an
// error wrapping ErrNotFile for a relative path.
func (f Files) URIList() ([]byte, error) {
	uris, err := f.uris()
	if err != nil {
		return nil, err
	}
	return Format(uris)
}

// GNOME returns the x-special/gnome-copied-files payload (MIMEGNOME):
// "copy" or "cut", then one file URI per line, LF separated and with no
// final newline, as Nautilus writes it. Errors are as for URIList.
func (f Files) GNOME() ([]byte, error) {
	uris, err := f.uris()
	if err != nil {
		return nil, err
	}
	head := "copy"
	if f.Cut {
		head = "cut"
	}
	return []byte(strings.Join(append([]string{head}, uris...), "\n")), nil
}

// KDECut returns the application/x-kde-cutselection payload
// (MIMEKDECut): "1" when Cut is set and "0" otherwise.
func (f Files) KDECut() []byte {
	if f.Cut {
		return []byte("1")
	}
	return []byte("0")
}

func (f Files) uris() ([]string, error) {
	out := make([]string, len(f.Paths))
	for i, p := range f.Paths {
		u, err := FileURI(p)
		if err != nil {
			return nil, err
		}
		out[i] = u
	}
	return out, nil
}

// ParseClipboard reads files from whichever clipboard formats another
// program offered; pass nil for a format that was not offered. Paths
// come from uriList when it names any local file, and otherwise from
// gnome. Cut is set when kdeCut begins with "1", as KDE reads it, or
// gnome starts with "cut".
// URIs that are not local files (web links, and file URIs with a host
// other than empty or "localhost") are skipped; on Windows this skips
// UNC paths too, so a paste never reaches a network share on its own.
// To accept UNC paths, use Parse and FilePath.
// It returns an error wrapping ErrTooLarge as Parse does.
func ParseClipboard(uriList, gnome, kdeCut []byte, opt *Options) (Files, error) {
	var f Files
	g := bytes.TrimLeft(gnome, " \t\r\n")
	if len(g) > 0 {
		head := g
		if i := bytes.IndexByte(g, '\n'); i >= 0 {
			head = g[:i]
		}
		f.Cut = string(bytes.Trim(head, space+"\x00")) == "cut"
	}
	if len(kdeCut) > 0 && kdeCut[0] == '1' {
		f.Cut = true
	}
	uris, err := Parse(uriList, opt)
	if err != nil {
		return Files{}, err
	}
	f.Paths = localPaths(uris)
	if len(f.Paths) == 0 && len(g) > 0 {
		uris, err := parseLines(g, 1, opt.max())
		if err != nil {
			return Files{}, err
		}
		f.Paths = localPaths(uris)
	}
	return f, nil
}

func localPaths(uris []string) []string {
	var out []string
	for _, u := range uris {
		if p, err := filePath(u, windows, false); err == nil {
			out = append(out, p)
		}
	}
	return out
}
