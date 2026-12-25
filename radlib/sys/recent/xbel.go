package recent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/flock"
	"git.radon.win/radon/radgo/radlib/sys/mimeinfo"
)

// Limits for recently-used.xbel files.
const (
	// DefaultMaxFileSize is the largest recently-used.xbel file read,
	// 16 MiB: tens of thousands of entries.
	DefaultMaxFileSize = 16 << 20

	// DefaultMaxItems is how many entries writing keeps, the most
	// recently changed ones.
	DefaultMaxItems = 1000
)

// XML namespaces and the metadata owner of recently-used.xbel.
const (
	nsBookmark = "http://www.freedesktop.org/standards/desktop-bookmarks"
	nsMIME     = "http://www.freedesktop.org/standards/shared-mime-info"
	ownerFDO   = "http://freedesktop.org"
)

// maxDepth bounds element nesting while parsing; the format needs 6.
const maxDepth = 64

// XBEL is a recent-files list in the freedesktop.org recently-used.xbel
// format. The zero XBEL is the user's own list, DefaultXBELPath. Its
// methods are safe for concurrent use.
type XBEL struct {
	// Path is the file. Zero means DefaultXBELPath().
	Path string

	// MaxFileSize is the largest file read, in bytes. Zero or negative
	// means DefaultMaxFileSize.
	MaxFileSize int64

	// MaxItems is how many entries writing keeps, the most recently
	// changed ones. Zero means DefaultMaxItems.
	MaxItems int
}

// DefaultXBELPath returns where freedesktop.org desktops keep the
// recent-files list: recently-used.xbel in $XDG_DATA_HOME (default
// ~/.local/share). It returns the same rule on Windows and macOS, where
// no other program reads the file.
func DefaultXBELPath() string {
	return filepath.Join(dirs.Default().DataHome(), "recently-used.xbel")
}

func (x *XBEL) path() string {
	if x.Path != "" {
		return x.Path
	}
	return DefaultXBELPath()
}

// List returns the entries of the file, most recently changed first. A
// file that does not exist gives an empty list. ctx is checked before
// reading; reading itself is not interrupted.
func (x *XBEL) List(ctx context.Context) ([]Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("recent: %w", err)
	}
	bs, err := x.read()
	if err != nil {
		return nil, err
	}
	items := make([]Item, len(bs))
	for i, b := range bs {
		items[i] = b.item()
	}
	slices.SortStableFunc(items, func(a, b Item) int { return b.Modified.Compare(a.Modified) })
	return items, nil
}

// Add adds the file or folder at path to the list, or marks it used
// again (by o.AppName) if it is already there, and writes the file. The
// file and its folder are created when missing. See the package
// documentation for the lock that ctx bounds the wait for.
func (x *XBEL) Add(ctx context.Context, path string, o *Options) error {
	abs, _, err := check(ctx, path)
	if err != nil {
		return err
	}
	return x.add(ctx, abs, o)
}

func (x *XBEL) add(ctx context.Context, abs string, o *Options) error {
	if o == nil {
		o = &Options{}
	}
	name := o.AppName
	if name == "" {
		name = defaultAppName()
	}
	exec := o.AppExec
	if exec == "" {
		exec = "'" + name + " %u'"
	}
	mt := o.MIMEType
	if mt == "" {
		mt = guessMIME(abs)
	}
	uri := fileURI(abs, winPaths)
	return x.update(ctx, func(bs []*bookmark) ([]*bookmark, bool) {
		now := nowUTC()
		var b *bookmark
		for _, c := range bs {
			if c.href == uri || c.path() == abs {
				b = c
				break
			}
		}
		if b == nil {
			b = &bookmark{href: uri, added: now}
			bs = append(bs, b)
		}
		b.modified, b.visited = now, now
		if o.MIMEType != "" || b.mime == "" || b.mime == unknownType || b.mime == emptyType {
			b.mime = mt
		}
		for _, g := range o.Groups {
			if g != "" && !slices.Contains(b.groups, g) {
				b.groups = append(b.groups, g)
			}
		}
		if o.Private {
			b.private = true
		}
		i := slices.IndexFunc(b.apps, func(a App) bool { return a.Name == name })
		if i < 0 {
			b.apps = append(b.apps, App{Name: name})
			i = len(b.apps) - 1
		}
		b.apps[i].Exec = exec
		b.apps[i].Count++
		b.apps[i].Modified = now
		return bs, true
	})
}

// Remove removes the entries for the file or folder at path from the
// list, which need not exist any more. A relative path is taken relative
// to the working directory. The file is written only when an entry was
// removed.
func (x *XBEL) Remove(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return fmt.Errorf("recent: %q: bad path", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("recent: %s: %w", path, err)
	}
	uri := fileURI(abs, winPaths)
	return x.update(ctx, func(bs []*bookmark) ([]*bookmark, bool) {
		n := len(bs)
		bs = slices.DeleteFunc(bs, func(b *bookmark) bool { return b.href == uri || b.path() == abs })
		return bs, len(bs) != n
	})
}

// updateMu keeps this process's own updates in order where the folder
// lock is not available.
var updateMu sync.Mutex

// update reads the file under the folder lock, lets change edit the
// entries, and writes them back if change reports a change.
func (x *XBEL) update(ctx context.Context, change func([]*bookmark) ([]*bookmark, bool)) error {
	updateMu.Lock()
	defer updateMu.Unlock()
	p := x.path()
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	if d, err := os.Open(dir); err == nil {
		defer d.Close()
		if err := flock.LockContext(ctx, d, flock.Exclusive); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("recent: %w", err)
			}
			// No lock on this file system: go on without it; the
			// atomic replace still keeps the file whole.
		}
	}
	release, err := lockKDE(ctx, p)
	if err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	bs, err := x.read()
	if err != nil {
		return err
	}
	bs, changed := change(bs)
	if !changed {
		return nil
	}
	bs = prune(bs, cmp.Or(x.MaxItems, DefaultMaxItems))
	if err := atomicfile.WriteFile(p, encodeXBEL(bs), &atomicfile.Options{Perm: 0o600}); err != nil {
		return fmt.Errorf("recent: %w", err)
	}
	return nil
}

// read reads and parses the file; a missing or empty file has no entries.
func (x *XBEL) read() ([]*bookmark, error) {
	p := x.path()
	max := x.MaxFileSize
	if max <= 0 {
		max = DefaultMaxFileSize
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("recent: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, fmt.Errorf("recent: %w", err)
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%w: %s is over %d bytes", ErrTooLarge, p, max)
	}
	bs, err := parseXBEL(data)
	if err != nil {
		return nil, fmt.Errorf("recent: %s: %w", p, err)
	}
	return bs, nil
}

// prune keeps the max most recently changed entries, in file order.
func prune(bs []*bookmark, max int) []*bookmark {
	if len(bs) <= max {
		return bs
	}
	order := slices.Clone(bs)
	slices.SortStableFunc(order, func(a, b *bookmark) int { return b.modified.Compare(a.modified) })
	drop := make(map[*bookmark]bool, len(bs)-max)
	for _, b := range order[max:] {
		drop[b] = true
	}
	return slices.DeleteFunc(bs, func(b *bookmark) bool { return drop[b] })
}

// bookmark is one entry of the file, with what GBookmarkFile keeps.
type bookmark struct {
	href                     string
	title, desc              string
	added, modified, visited time.Time
	mime                     string
	groups                   []string
	apps                     []App
	private                  bool
	iconHref, iconType       string
}

func (b *bookmark) path() string { return uriPath(b.href, winPaths) }

func (b *bookmark) item() Item {
	return Item{
		URI: b.href, Path: b.path(), Title: b.title, Description: b.desc,
		MIMEType: b.mime, Added: b.added, Modified: b.modified, Visited: b.visited,
		Apps: slices.Clone(b.apps), Groups: slices.Clone(b.groups), Private: b.private,
	}
}

// parseXBEL parses a recently-used.xbel document. Elements it does not
// know are skipped. An entry without href is dropped, and of entries with
// the same href the first is kept, as of applications with the same name
// in one entry.
func parseXBEL(data []byte) ([]*bookmark, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	var (
		bs    []*bookmark
		seen  = map[string]bool{}
		stack []xml.Name
		cur   *bookmark
		meta  bool             // inside the freedesktop metadata of cur
		text  *strings.Builder // collecting the text of title, desc or group
		root  bool
		grps  map[string]bool // cur's groups, so a long list stays linear
		apps  map[string]bool // cur's application names, likewise
	)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name)
			if len(stack) > maxDepth {
				return nil, errors.New("elements nested too deeply")
			}
			n := t.Name
			switch {
			case len(stack) == 1:
				if n.Local != "xbel" {
					return nil, fmt.Errorf("root element is <%s>, not <xbel>", n.Local)
				}
				root = true
			case len(stack) == 2 && n.Space == "" && n.Local == "bookmark":
				cur, grps, apps = &bookmark{}, map[string]bool{}, map[string]bool{}
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "href":
						cur.href = a.Value
					case "added":
						cur.added = parseTime(a.Value)
					case "modified":
						cur.modified = parseTime(a.Value)
					case "visited":
						cur.visited = parseTime(a.Value)
					}
				}
			case cur == nil:
			case len(stack) == 3 && n.Space == "" && (n.Local == "title" || n.Local == "desc"):
				text = &strings.Builder{}
			case len(stack) == 4 && n.Space == "" && n.Local == "metadata" && stack[2].Local == "info":
				meta = attr(t, "owner") == ownerFDO
			case !meta || len(stack) < 5:
			case n.Space == nsMIME && n.Local == "mime-type":
				cur.mime = attr(t, "type")
			case n.Space == nsBookmark && n.Local == "group" && stack[len(stack)-2].Local == "groups":
				text = &strings.Builder{}
			case n.Space == nsBookmark && n.Local == "application" && stack[len(stack)-2].Local == "applications":
				a := App{Name: attr(t, "name"), Exec: attr(t, "exec")}
				a.Count, _ = strconv.Atoi(attr(t, "count"))
				if m := attr(t, "modified"); m != "" {
					a.Modified = parseTime(m)
				} else if s, err := strconv.ParseInt(attr(t, "timestamp"), 10, 64); err == nil {
					a.Modified = time.Unix(s, 0).UTC()
				}
				if a.Name != "" && !apps[a.Name] {
					apps[a.Name] = true
					cur.apps = append(cur.apps, a)
				}
			case n.Space == nsBookmark && n.Local == "private":
				cur.private = true
			case n.Space == nsBookmark && n.Local == "icon":
				cur.iconHref, cur.iconType = attr(t, "href"), attr(t, "type")
			}
		case xml.CharData:
			if text != nil {
				text.Write(t)
			}
		case xml.EndElement:
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if text != nil && cur != nil {
				s := text.String()
				switch {
				case n.Local == "title":
					cur.title = s
				case n.Local == "desc":
					cur.desc = s
				case n.Local == "group" && s != "" && !grps[s]:
					grps[s] = true
					cur.groups = append(cur.groups, s)
				}
				text = nil
			}
			switch len(stack) {
			case 3:
				meta = false
			case 1:
				if cur != nil && cur.href != "" && !seen[cur.href] {
					seen[cur.href] = true
					bs = append(bs, cur)
				}
				cur = nil
			}
		}
	}
	if !root {
		return nil, errors.New("no <xbel> element")
	}
	return bs, nil
}

func attr(t xml.StartElement, local string) string {
	for _, a := range t.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// parseTime reads an ISO 8601 time as GLib writes it; anything else is
// the zero time.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// timeFormat is how GLib writes times: UTC with microseconds.
const timeFormat = "2006-01-02T15:04:05.000000Z"

// nowUTC is the time an update records; tests replace it.
var nowUTC = func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// encodeXBEL writes the entries in the layout GLib's GBookmarkFile uses.
func encodeXBEL(bs []*bookmark) []byte {
	var w bytes.Buffer
	esc := func(s string) {
		xml.EscapeText(&w, []byte(s))
	}
	attrTime := func(name string, t time.Time) {
		if !t.IsZero() {
			fmt.Fprintf(&w, " %s=\"%s\"", name, t.UTC().Format(timeFormat))
		}
	}
	w.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<xbel version=\"1.0\"\n" +
		"      xmlns:bookmark=\"" + nsBookmark + "\"\n" +
		"      xmlns:mime=\"" + nsMIME + "\"\n>\n")
	for _, b := range bs {
		w.WriteString("  <bookmark href=\"")
		esc(b.href)
		w.WriteString("\"")
		attrTime("added", b.added)
		attrTime("modified", b.modified)
		attrTime("visited", b.visited)
		w.WriteString(">\n")
		if b.title != "" {
			w.WriteString("    <title>")
			esc(b.title)
			w.WriteString("</title>\n")
		}
		if b.desc != "" {
			w.WriteString("    <desc>")
			esc(b.desc)
			w.WriteString("</desc>\n")
		}
		if b.mime != "" || len(b.groups) > 0 || len(b.apps) > 0 || b.private || b.iconHref != "" {
			w.WriteString("    <info>\n      <metadata owner=\"" + ownerFDO + "\">\n")
			if b.mime != "" {
				w.WriteString("        <mime:mime-type type=\"")
				esc(b.mime)
				w.WriteString("\"/>\n")
			}
			if b.iconHref != "" {
				w.WriteString("        <bookmark:icon href=\"")
				esc(b.iconHref)
				w.WriteString("\"")
				if b.iconType != "" {
					w.WriteString(" type=\"")
					esc(b.iconType)
					w.WriteString("\"")
				}
				w.WriteString("/>\n")
			}
			if len(b.groups) > 0 {
				w.WriteString("        <bookmark:groups>\n")
				for _, g := range b.groups {
					w.WriteString("          <bookmark:group>")
					esc(g)
					w.WriteString("</bookmark:group>\n")
				}
				w.WriteString("        </bookmark:groups>\n")
			}
			if len(b.apps) > 0 {
				w.WriteString("        <bookmark:applications>\n")
				for _, a := range b.apps {
					w.WriteString("          <bookmark:application name=\"")
					esc(a.Name)
					w.WriteString("\" exec=\"")
					esc(a.Exec)
					w.WriteString("\"")
					attrTime("modified", a.Modified)
					fmt.Fprintf(&w, " count=\"%d\"/>\n", max(a.Count, 1))
				}
				w.WriteString("        </bookmark:applications>\n")
			}
			if b.private {
				w.WriteString("        <bookmark:private/>\n")
			}
			w.WriteString("      </metadata>\n    </info>\n")
		}
		w.WriteString("  </bookmark>\n")
	}
	w.WriteString("</xbel>")
	return w.Bytes()
}

// winPaths reports whether paths are Windows paths; tests call fileURI
// and uriPath with both forms.
const winPaths = filepath.Separator == '\\'

// fileURI returns the file: URI of an absolute path, escaped as GLib's
// g_filename_to_uri does. With win, abs is a Windows path: C:\x becomes
// file:///C:/x and the UNC path \\server\share\x file://server/share/x.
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
	return "file://" + escapeURI(host, "-_.!~*'()/:@") + escapeURI(abs, "!$&'()*+,-./:=@_~")
}

// escapeURI percent-encodes the bytes of s other than ASCII letters,
// digits and those in keep.
func escapeURI(s, keep string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' ||
			strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// uriPath returns the local path a file: URI names, or "". With win it
// returns a Windows path, the reverse of fileURI; a host other than
// localhost then names a UNC path. Without win such a URI gives "".
func uriPath(uri string, win bool) string {
	if len(uri) < 7 || !strings.EqualFold(uri[:7], "file://") {
		return ""
	}
	rest := uri[7:]
	if strings.ContainsAny(rest, "?#") {
		return ""
	}
	host, rest, ok := strings.Cut(rest, "/")
	if !ok {
		return ""
	}
	rest = "/" + rest
	if strings.EqualFold(host, "localhost") {
		host = ""
	}
	if host != "" && !win {
		return ""
	}
	p, err := url.PathUnescape(rest)
	if err != nil || strings.IndexByte(p, 0) >= 0 {
		return ""
	}
	if !win {
		return p
	}
	if host != "" {
		h, err := url.PathUnescape(host)
		if err != nil || h == "" || strings.ContainsAny(h, "\x00/\\") {
			return ""
		}
		return `\\` + h + strings.ReplaceAll(p, "/", `\`)
	}
	if len(p) >= 3 && p[2] == ':' {
		p = p[1:]
	}
	return strings.ReplaceAll(p, "/", `\`)
}

func defaultAppName() string {
	n := ""
	if len(os.Args) > 0 {
		n = strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	}
	if n == "" || n == "." || n == string(filepath.Separator) {
		n = "app"
	}
	return n
}

// guessMIME returns the type of the file as the desktop tells it
// (sys/mimeinfo: by name and, failing that, by content), which is what
// GTK and KDE record and what a file dialog's type filter compares.
func guessMIME(abs string) string {
	t, err := mimeinfo.TypeOfFile(abs)
	if err != nil || t == "" {
		t = unknownType
	}
	// The desktop's database may not know the name, or be missing. "Some
	// text" says less than an extension then.
	if t == unknownType || t == plainType && mimeinfo.TypeOf(filepath.Base(abs), nil) == unknownType {
		if e := mime.TypeByExtension(filepath.Ext(abs)); e != "" {
			if mt, _, err := mime.ParseMediaType(e); err == nil {
				return mt
			}
		}
	}
	return t
}

// Types that say little: an entry having one takes a later guess.
const (
	unknownType = "application/octet-stream"
	emptyType   = "application/x-zerosize"
	plainType   = "text/plain" // little only as a guess from the content
)
