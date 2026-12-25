//go:build unix

package portal

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
)

const ifScreenshot = "org.freedesktop.portal.Screenshot"

// ScreenshotOptions configure Screenshot. The zero value, which a nil
// *ScreenshotOptions is the same as, takes the whole desktop with a
// modal dialog, if the desktop shows one.
type ScreenshotOptions struct {
	// Interactive lets the user choose what to capture (the screen, a
	// window or an area) in the desktop's own dialog. False asks for the
	// whole desktop without a choice; a desktop may still ask the user
	// for permission the first time.
	Interactive bool
	// NotModal makes the dialog not block the parent window (the
	// portal's modal option set to false). False keeps the portal's
	// default, a modal dialog.
	NotModal bool
	// Parent identifies the window the dialog belongs to, as
	// FileOptions.Parent does; empty means none.
	Parent string
}

// Screenshot asks the desktop for a screenshot (Screenshot portal) and
// returns the absolute path of the image file the desktop wrote,
// usually a PNG.
//
// The file belongs to the desktop: some desktops write it into the
// user's Pictures folder, others into a temporary folder. Screenshot
// does not open, read or delete it. Treat its contents as untrusted
// input (another process wrote it): check its size before decoding.
//
// Desktops differ in how they report trouble: GNOME answers a closed
// interactive picker with ErrFailed, KDE Plasma 5.27 answers
// ErrCancelled when it cannot save the file (no Pictures folder), and
// GNOME leaves its permission question or picker on screen when ctx
// ends.
//
// It returns ErrCancelled when the user closes the dialog, ErrFailed
// when the desktop refuses (some desktops refuse a non-interactive
// screenshot the user has not allowed), ErrUnavailable (wrapped in the
// D-Bus error) when no Screenshot portal runs, and an error when the
// portal answers with anything but a local file: URI.
func (p *Portal) Screenshot(ctx context.Context, o *ScreenshotOptions) (path string, err error) {
	if o == nil {
		o = &ScreenshotOptions{}
	}
	opts := map[string]any{"interactive": o.Interactive}
	if o.NotModal {
		opts["modal"] = false
	}
	res, err := p.request(ctx, ifScreenshot, "Screenshot", "sa{sv}", opts, o.Parent)
	if err != nil {
		return "", err
	}
	uri, _ := res["uri"].(string)
	return localPath(uri)
}

// localPath turns a local file: URI (file:///p or file://localhost/p)
// into its path. Anything else is an error: a URI naming another host,
// an opaque one (file:p), one with user info, a query or a fragment
// (all would name a file other than the path), a path with a NUL byte,
// an encoded slash or a "." or ".." segment. The path is not cleaned:
// folding ".." by text can name another file than the kernel would
// when a folder on the way is a symbolic link.
func localPath(uri string) (string, error) {
	if uri == "" {
		return "", errors.New("portal: screenshot returned no uri")
	}
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Opaque != "" || (u.Host != "" && u.Host != "localhost") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(uri, "#") ||
		!strings.HasPrefix(u.Path, "/") || strings.ContainsRune(u.Path, 0) ||
		strings.Contains(strings.ToLower(uri), "%2f") || dotSegment(u.Path) {
		const max = 200 // the text comes from another process
		if len(uri) > max {
			uri = uri[:max] + "..."
		}
		return "", fmt.Errorf("portal: screenshot returned a non-file URI: %q", uri)
	}
	return u.Path, nil
}

// dotSegment reports whether the slash-separated path p has a "." or
// ".." segment.
func dotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// PickColor lets the user pick the colour of one pixel on the screen
// (Screenshot portal, PickColor). The components are sRGB, from 0 to 1
// (values a portal sends outside that range are clamped, and a value
// that is not a number is an error). parent identifies the window the
// picker belongs to, as FileOptions.Parent does; empty means none.
//
// It returns ErrCancelled when the user cancels (GNOME's picker stays
// on screen when ctx ends), ErrFailed when the
// desktop refuses, and ErrUnavailable (wrapped in the D-Bus error) when
// no Screenshot portal runs.
func (p *Portal) PickColor(ctx context.Context, parent string) (r, g, b float64, err error) {
	res, err := p.request(ctx, ifScreenshot, "PickColor", "sa{sv}", map[string]any{}, parent)
	if err != nil {
		return 0, 0, 0, err
	}
	c, ok := colorTriple(res["color"])
	if !ok {
		return 0, 0, 0, errors.New("portal: PickColor returned no colour")
	}
	return c[0], c[1], c[2], nil
}

// colorTriple reads a (ddd) value, clamping each component to 0..1.
func colorTriple(v any) ([3]float64, bool) {
	var c [3]float64
	s, ok := v.([]any)
	if !ok || len(s) != 3 {
		return c, false
	}
	for i, x := range s {
		f, ok := x.(float64)
		if !ok || math.IsNaN(f) {
			return c, false
		}
		c[i] = min(max(f, 0), 1)
	}
	return c, true
}
