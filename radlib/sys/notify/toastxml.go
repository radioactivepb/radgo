package notify

// The WinRT toast backend's document and argument building. It builds on
// every platform so it can be tested and fuzzed anywhere;
// winrt_windows.go hands the document to Windows.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"image"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
)

// Toast limits, in UTF-16 units. Windows shows at most 5 buttons; the
// text cuts keep the document well under the 5 KB payload limit.
const (
	toastMaxTitle   = 128
	toastMaxBody    = 1024
	toastMaxLabel   = 64
	toastMaxActions = 5
	toastMaxTag     = 64 // ToastNotification.Tag and Group
)

// toastArgs encodes a notification ID and action ID as a toast's
// activation arguments.
func toastArgs(id, action string) string {
	return "id=" + url.QueryEscape(id) + "&action=" + url.QueryEscape(action)
}

// parseToastArgs reverses toastArgs. ok is false for anything toastArgs
// did not make.
func parseToastArgs(s string) (id, action string, ok bool) {
	v, err := url.ParseQuery(s)
	if err != nil || len(v) != 2 || len(v["id"]) != 1 || len(v["action"]) != 1 {
		return "", "", false
	}
	return v["id"][0], v["action"][0], true
}

// toastTag returns the ToastNotification.Tag for a notification ID: the
// ID itself when it fits in 64 UTF-16 units, else the hex SHA-256 of it.
func toastTag(id string) string {
	if utf16Len(id) <= toastMaxTag {
		return id
	}
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:])
}

// toastLogo reports whether an Icon can be the toast's logo: a local
// path (see localPath) to a .png, .jpg, .jpeg or .gif file, the image
// types toasts take.
func toastLogo(icon string) bool {
	return localPath(icon, ".png", ".jpg", ".jpeg", ".gif")
}

// registryIcon reports whether AppIcon can be the registered app's
// IconUri: a local path to a .png or .ico file.
func registryIcon(icon string) bool {
	return localPath(icon, ".png", ".ico")
}

// localPath reports whether path is a Windows path on a drive letter
// ("C:\..."), with one of exts, ignoring case. UNC and device paths
// (\\host\share, \\?\, \\.\) are refused: Windows would open them to
// draw the picture, and a share on another host would get the user's
// credentials.
func localPath(path string, exts ...string) bool {
	if len(path) < 3 || path[1] != ':' || (path[2] != '\\' && path[2] != '/') {
		return false
	}
	if c := path[0] | 0x20; c < 'a' || c > 'z' {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range exts {
		if ext == e {
			return true
		}
	}
	return false
}

// fileURI returns the file: URI of an absolute Windows path, as a toast's
// image src wants it ("file:///C:/Users/a%20b/x.png"; a UNC path
// \\server\share\x.png gives "file://server/share/x.png").
func fileURI(path string) string {
	p := strings.ReplaceAll(path, `\`, "/")
	u := url.URL{Scheme: "file", Path: p}
	if rest, ok := strings.CutPrefix(p, "//"); ok {
		u.Host, u.Path, _ = strings.Cut(rest, "/")
		u.Path = "/" + u.Path
	} else if !strings.HasPrefix(p, "/") {
		u.Path = "/" + p
	}
	return u.String()
}

// toastXML returns the toast document for notification n with the given
// ID. logo, when not empty, is the URI of the picture shown at the
// toast's left. Every string from n is XML-escaped, so no title, body or
// label can add elements or attributes.
func toastXML(id string, n *Notification, logo string) string {
	var b strings.Builder
	b.WriteString(`<toast launch="`)
	escapeXML(&b, toastArgs(id, DefaultAction))
	b.WriteString(`"`)
	if n.Urgency == Critical || n.Timeout < 0 {
		b.WriteString(` duration="long"`)
	}
	b.WriteString(`><visual><binding template="ToastGeneric"><text>`)
	escapeXML(&b, cutUTF16(n.Title, toastMaxTitle))
	b.WriteString(`</text>`)
	if n.Body != "" {
		b.WriteString(`<text>`)
		escapeXML(&b, cutUTF16(n.Body, toastMaxBody))
		b.WriteString(`</text>`)
	}
	if logo != "" {
		b.WriteString(`<image placement="appLogoOverride" src="`)
		escapeXML(&b, logo)
		b.WriteString(`"/>`)
	}
	b.WriteString(`</binding></visual>`)
	if acts := toastActions(n.Actions); len(acts) > 0 {
		b.WriteString(`<actions>`)
		for _, a := range acts {
			b.WriteString(`<action content="`)
			escapeXML(&b, a.Label)
			b.WriteString(`" arguments="`)
			escapeXML(&b, toastArgs(id, a.ID))
			b.WriteString(`" activationType="foreground"/>`)
		}
		b.WriteString(`</actions>`)
	}
	if n.Silent || n.Urgency == Low {
		b.WriteString(`<audio silent="true"/>`)
	}
	b.WriteString(`</toast>`)
	return b.String()
}

// toastActions returns the buttons a toast shows: the first five actions
// other than DefaultAction (which is the toast's launch argument), with
// labels cut to 64 UTF-16 units. An empty label shows the action's ID.
func toastActions(actions []Action) []Action {
	var out []Action
	for _, a := range actions {
		if a.ID == DefaultAction {
			continue
		}
		if len(out) == toastMaxActions {
			break
		}
		label := a.Label
		if label == "" {
			label = a.ID
		}
		out = append(out, Action{ID: a.ID, Label: cutUTF16(label, toastMaxLabel)})
	}
	return out
}

// escapeXML writes s escaped for XML text and attribute values. Bytes
// that are not valid UTF-8 and characters XML does not allow become
// U+FFFD.
func escapeXML(b *strings.Builder, s string) {
	_ = xml.EscapeText(b, []byte(s))
}

// utf16Len is the length of s in UTF-16 units.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// cutUTF16 cuts s to at most max UTF-16 units, at a character boundary.
func cutUTF16(s string, max int) string {
	n := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if w < 0 {
			w = 1 // invalid UTF-8 decodes as U+FFFD
		}
		if n+w > max {
			return s[:i]
		}
		n += w
	}
	return s
}

// WinRT signatures of the event handler delegates and the DateTime
// reference a toast uses (ParameterizedIID turns them into IIDs). They
// live here so the IIDs can be checked on every platform.
const (
	sigToastNotification = "rc(Windows.UI.Notifications.ToastNotification;{997e2675-059e-4e60-8b06-1760917c8b80})"
	sigTypedEventHandler = "pinterface({9de1c534-6ae1-11e0-84e1-18a905bcc53f};"

	sigActivatedHandler = sigTypedEventHandler + sigToastNotification + ";cinterface(IInspectable))"
	sigDismissedHandler = sigTypedEventHandler + sigToastNotification +
		";rc(Windows.UI.Notifications.ToastDismissedEventArgs;{3f89d935-d9cb-4538-a0f0-ffe7659938f8}))"
	sigFailedHandler = sigTypedEventHandler + sigToastNotification +
		";rc(Windows.UI.Notifications.ToastFailedEventArgs;{35176862-cfd4-44f8-ad64-35400d23f95a}))"
	sigReferenceDateTime = "pinterface({61c17706-2d65-11e0-9ae8-d48564015472};struct(Windows.Foundation.DateTime;i8))"
)

// toastPictureSize is the largest picture a toast gets: Windows shows
// the logo at 48 pixels at 100% scale, 192 at 400%.
const toastPictureSize = 256

// toastPicture returns img fitted to a 256×256 square when it is larger,
// else img itself.
func toastPicture(img image.Image) image.Image {
	b := img.Bounds()
	if b.Dx() <= toastPictureSize && b.Dy() <= toastPictureSize {
		return img
	}
	px := winshell.IconPixels(img, toastPictureSize)
	out := image.NewNRGBA(image.Rect(0, 0, toastPictureSize, toastPictureSize))
	for i := 0; i+3 < len(px); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = px[i+2], px[i+1], px[i], px[i+3]
	}
	return out
}

// validAppID reports whether id can be an AppUserModelID and a registry
// key name: 1 to 128 ASCII letters, digits, '.', '-' and '_' (the
// characters of a desktop file ID), not "." or "..".
func validAppID(id string) bool {
	if id == "" || len(id) > 128 || id == "." || id == ".." {
		return false
	}
	for _, c := range []byte(id) {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
