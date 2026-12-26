// Package thumbnail reads and writes the shared desktop thumbnail cache of
// the freedesktop.org Thumbnail Managing Standard, so a file manager, a
// photo viewer and a notes app reuse each other's thumbnails instead of
// making their own, and makes thumbnails of images.
//
//	c, err := thumbnail.New(&thumbnail.Options{App: "myviewer-1.0"})
//	if err != nil {
//		return err
//	}
//	// When only saving fails, there is an img beside the error.
//	img, err := c.Thumbnail(ctx, "/home/me/Pictures/cat.jpg", thumbnail.Large)
//	// img is at most 256×256: from the cache when a valid thumbnail is
//	// there, otherwise made, saved for every program, and returned.
//
// For finer control, Load and Find look a thumbnail up, Save stores one,
// Failed and SaveFailure record files no thumbnail can be made of, and
// Delete drops a file's thumbnails when the file is deleted.
//
// # The cache
//
// On Linux and the other Unixes the cache is $XDG_CACHE_HOME/thumbnails
// (default ~/.cache/thumbnails), shared with GNOME, KDE, Xfce and every
// other program that follows the standard. Thumbnails of each size live in
// their own folder: normal (128 pixels), large (256), x-large (512) and
// xx-large (1024). A thumbnail's name is the MD5 of the file's URI in
// lower-case hex plus ".png". Its PNG tEXt chunks Thumb::URI and
// Thumb::MTime (the file's modification time in whole seconds) say which
// file and which version of it the thumbnail shows; a thumbnail whose
// URI or time does not match the file is out of date and is not used.
// When the thumbnail has Thumb::Size (written by Save when the size is
// known) the file's size in bytes must match too, as GIO checks it. The
// values may be in tEXt, zTXt or iTXt chunks (KDE compresses long ones),
// and a time with a fraction of a second (Tumbler) is read to the second.
//
// Save writes the thumbnail atomically (a temporary file renamed over the
// old one, through sys/atomicfile) with permissions 0600 in folders made
// with 0700, as the standard asks, and writes Thumb::URI, Thumb::MTime,
// Thumb::Size, Thumb::Mimetype (when known) and Software (Options.App).
// Failures are recorded in fail/<App>/ with the same name, as a 1×1 PNG
// with the same chunks, so the program does not try that version of the
// file again.
//
// On macOS and Windows there is no shared cache, so the same layout is
// kept in a folder of the program's own: <cache>/<App>/thumbnails, where
// <cache> is ~/Library/Caches or %LocalAppData% (sys/dirs). App usually
// holds the program's version, so set Options.Dir there to keep one cache
// across versions. Where the default folder is on macOS and Windows may
// change.
//
// # URIs
//
// FileURI turns a path into the URI the cache uses. Thumbnails are found
// by the MD5 of that exact text, so it must be written as other programs
// write it: FileURI escapes as GLib's g_filename_to_uri does (letters,
// digits and -_.!~*'()/&=:@+$, are kept, every other byte becomes
// %XX in upper-case hex), so Nautilus, Thunar and other GLib programs
// find the same files. This differs from net/url and encoding/urilist,
// which escape ! ' ( ) * and keep ;. Paths are made absolute and cleaned
// but symbolic links are not resolved, as GLib does.
//
// KDE leaves ; [ and ] unescaped in the URI, so it names the thumbnails of
// a file with one of them differently. Load, Find and Thumbnail look under
// KDE's name too and Delete removes it; Save writes GLib's name only, so
// KDE then makes a thumbnail of its own.
//
// # Making thumbnails
//
// Make decodes an image with the image package's registered decoders
// (this package registers image/jpeg, image/png and image/gif; import
// others, such as image/webp from this module, to add them), turns it
// upright using its EXIF Orientation (image/meta, image/exif), and
// shrinks it to fit the size with an area filter (image/gfx). Images are
// never enlarged. The file's size and pixel count are bounded
// (DefaultMaxFileBytes, DefaultMaxPixels).
//
// A Cache holds no open files or mutable state and is safe for use by
// several goroutines. Two programs saving the same thumbnail at once is
// harmless: each rename is atomic and either result is valid.
//
// Not done: thumbnailer programs (.thumbnailer files), the D-Bus
// thumbnailer service, shared repositories on removable media, and
// moving thumbnails when a file is renamed (Delete them instead; the
// standard allows that).
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// On Ubuntu 24.04 the cache was shared with Tumbler 4.18.1 (Xfce), KDE
// Frameworks 5.115 (KIO::PreviewJob) and GIO 2.80 (the check that GNOME's
// file manager and GTK make), over names with spaces, # % ? brackets and
// non-ASCII, a symbolic link, EXIF rotation and a file that cannot be
// decoded: the thumbnails Tumbler and KIO made were found by this package,
// and KIO and GIO took the ones it saved. Tumbler makes anew every
// thumbnail whose Thumb::MTime has no fraction of a second, whoever saved
// it, and GIO does not accept Tumbler's; this package reads both. Not
// tried: the file managers themselves on a running desktop, and shared
// repositories. The macOS and Windows private cache is tested on GitHub's
// machines, the macOS one on a real Mac (Apple silicon, macOS 27) and the
// Windows one on a PC too.
package thumbnail

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// Size is a thumbnail size: the longest side in pixels.
type Size int

// The sizes of the standard. A thumbnail of a size is at most that many
// pixels wide and high.
const (
	Normal  Size = 128
	Large   Size = 256
	XLarge  Size = 512
	XXLarge Size = 1024
)

// sizes lists the sizes from smallest to largest.
var sizes = [...]Size{Normal, Large, XLarge, XXLarge}

// folder returns the size's folder name, or "" for a size that is not
// one of the four.
func (s Size) folder() string {
	switch s {
	case Normal:
		return "normal"
	case Large:
		return "large"
	case XLarge:
		return "x-large"
	case XXLarge:
		return "xx-large"
	}
	return ""
}

// Errors. Functions wrap them with details; use errors.Is.
var (
	// ErrNotFound reports that there is no valid thumbnail: none at all,
	// one for another version of the file, or a damaged one.
	ErrNotFound = errors.New("thumbnail: no valid thumbnail")

	// ErrFailed reports that a failure was recorded for this version of
	// the file, or that making its thumbnail failed just now.
	ErrFailed = errors.New("thumbnail: cannot make a thumbnail")

	// ErrTooLarge reports a file or image over a limit.
	ErrTooLarge = errors.New("thumbnail: too large")

	// ErrSize reports a Size that is not Normal, Large, XLarge or
	// XXLarge.
	ErrSize = errors.New("thumbnail: unknown size")

	// ErrNoApp reports a missing Options.App where it is needed: for
	// recording failures, and for the cache folder on macOS and Windows.
	ErrNoApp = errors.New("thumbnail: no application name")

	// ErrNoCache reports that no cache folder could be found (no home
	// directory).
	ErrNoCache = errors.New("thumbnail: no cache folder")

	// ErrInCache reports a file inside the thumbnail cache itself, of
	// which the standard says no thumbnails are made.
	ErrInCache = errors.New("thumbnail: file is in the thumbnail cache")
)

// Options configure a Cache. A nil *Options means all defaults.
type Options struct {
	// Dir is the cache folder, the one holding normal/, large/ and
	// fail/. Empty means the default: $XDG_CACHE_HOME/thumbnails on
	// Linux and other Unixes, <cache>/<App>/thumbnails on macOS and
	// Windows.
	Dir string

	// App names the program and its version, such as "myviewer-1.0":
	// the folder under fail/ for its failures, the Software chunk of
	// the thumbnails it saves, and its folder on macOS and Windows. It
	// must be a single path element. Empty means none: SaveFailure then
	// returns ErrNoApp, Failed reports false, and on macOS and Windows
	// New returns ErrNoApp unless Dir is set. As App names the folder
	// there, a new version in it starts an empty cache: set Dir on macOS
	// and Windows to keep one cache across versions.
	App string

	// Make bounds what Thumbnail decodes; see MakeOptions.
	Make MakeOptions
}

// Cache is a thumbnail cache folder. Use New.
type Cache struct {
	dir  string
	app  string
	make MakeOptions
}

// New returns the cache described by o. It does not touch the disk:
// folders are made when the first thumbnail is saved.
//
// Errors: ErrNoCache when there is no home folder to find the default
// cache in, ErrNoApp on macOS and Windows with neither Dir nor App, and an
// error for an App that is not a single path element.
func New(o *Options) (*Cache, error) {
	return newCache(o, dirs.Default(), runtime.GOOS)
}

func newCache(o *Options, d *dirs.Dirs, goos string) (*Cache, error) {
	var opt Options
	if o != nil {
		opt = *o
	}
	if opt.App != "" && (opt.App == "." || opt.App == ".." || strings.ContainsAny(opt.App, `/\`+"\x00")) {
		return nil, fmt.Errorf("thumbnail: application name %q is not a single path element", opt.App)
	}
	dir := opt.Dir
	if dir == "" {
		switch goos {
		case "darwin", "windows":
			if opt.App == "" {
				return nil, ErrNoApp
			}
			if d.CacheHome() == "" {
				return nil, ErrNoCache
			}
			dir = filepath.Join(d.App(opt.App).CacheDir(), "thumbnails")
		default:
			if d.CacheHome() == "" {
				return nil, ErrNoCache
			}
			dir = filepath.Join(d.CacheHome(), "thumbnails")
		}
	} else {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, fmt.Errorf("thumbnail: %w", err)
		}
		dir = abs
	}
	return &Cache{dir: dir, app: opt.App, make: opt.Make}, nil
}

// Dir returns the cache folder, an absolute path.
func (c *Cache) Dir() string { return c.dir }

// Source identifies a version of a file: what a thumbnail is checked
// against. SourceFor fills one in for a local file.
type Source struct {
	// URI is the file's URI exactly as the cache names it: for a local
	// file, FileURI's result. Other programs find the thumbnail by the
	// MD5 of this text. It must be printable ASCII.
	URI string

	// MTime is the file's modification time; whole seconds are used.
	MTime time.Time

	// Size is the file's size in bytes. Zero means unknown: Save does
	// not write Thumb::Size and Load does not check it.
	Size int64

	// MIME is the file's MIME type, such as "image/jpeg". Empty means
	// unknown: Save does not write Thumb::Mimetype.
	MIME string
}

// SourceFor returns the Source of the local file at path: its URI from
// FileURI, its modification time and size. It follows symbolic links for
// the time and size.
func SourceFor(path string) (Source, error) {
	uri, err := FileURI(path)
	if err != nil {
		return Source{}, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return Source{}, err
	}
	return Source{URI: uri, MTime: fi.ModTime(), Size: fi.Size()}, nil
}

func (s Source) check() error {
	if s.URI == "" || !printable(s.URI) {
		return fmt.Errorf("thumbnail: URI %q is empty or not printable ASCII", s.URI)
	}
	if !printable(s.MIME) {
		return fmt.Errorf("thumbnail: MIME type %q is not printable ASCII", s.MIME)
	}
	if s.MTime.IsZero() {
		return errors.New("thumbnail: source has no modification time")
	}
	if s.Size < 0 {
		return errors.New("thumbnail: negative source size")
	}
	return nil
}

func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// kdeURI returns the URI KDE names a local file's thumbnails by, when it
// is not uri: Qt leaves ; [ and ] as they are, where GLib and this
// package escape them. It returns "" when the two agree.
func kdeURI(uri string) string {
	if !strings.HasPrefix(uri, "file://") {
		return ""
	}
	k := kdeEscapes.Replace(uri)
	if k == uri {
		return ""
	}
	return k
}

var kdeEscapes = strings.NewReplacer("%3B", ";", "%5B", "[", "%5D", "]")

// Name returns the file name of the thumbnails of uri: the MD5 of uri in
// lower-case hex plus ".png".
func Name(uri string) string {
	sum := md5.Sum([]byte(uri))
	return hex.EncodeToString(sum[:]) + ".png"
}

// Path returns where the thumbnail of uri at size is stored, whether or
// not it exists. It returns "" for an unknown size.
func (c *Cache) Path(uri string, size Size) string {
	f := size.folder()
	if f == "" {
		return ""
	}
	return filepath.Join(c.dir, f, Name(uri))
}

// failPath returns where this program's failure record for uri is, or
// "" without an App.
func (c *Cache) failPath(uri string) string {
	if c.app == "" {
		return ""
	}
	return filepath.Join(c.dir, "fail", c.app, Name(uri))
}

// FileURI returns the URI the thumbnail cache uses for the local file at
// path: "file://" and the absolute, cleaned path, escaped as GLib's
// g_filename_to_uri escapes it (see the package doc). On Windows a drive
// path becomes "file:///C:/dir/file" and a UNC path
// "file://server/share/file".
func FileURI(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("thumbnail: %w", err)
	}
	return fileURI(abs, filepath.Separator == '\\'), nil
}

func fileURI(abs string, win bool) string {
	host := ""
	if win {
		abs = strings.ReplaceAll(abs, `\`, "/")
		if strings.HasPrefix(abs, "//") {
			h, rest, _ := strings.Cut(abs[2:], "/")
			host, abs = h, "/"+rest
		} else {
			abs = "/" + abs
		}
	}
	return "file://" + escape(host, false) + escape(abs, true)
}

// escape percent-encodes s as GLib does for a URI path (UNSAFE_PATH) or
// host (UNSAFE_HOST).
func escape(s string, path bool) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if keep(c, path) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&15])
	}
	return b.String()
}

func keep(c byte, path bool) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	if path {
		return strings.IndexByte("-_.!~*'()/&=:@+$,", c) >= 0
	}
	return strings.IndexByte("-_.!~*'()/:@", c) >= 0
}
