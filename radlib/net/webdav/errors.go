package webdav

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// Errors that methods return, wrapped or inside a *StatusError, for the
// conditions callers branch on. Test with errors.Is.
var (
	// ErrNotFound: the resource does not exist (404 or 410), or a parent
	// collection is missing (409 from MKCOL, MKCALENDAR, PUT, COPY, MOVE or
	// LOCK that names no DAV, CalDAV or CardDAV precondition). It also
	// matches fs.ErrNotExist.
	ErrNotFound error = &davError{"webdav: not found", fs.ErrNotExist}
	// ErrExists: MKCOL or MKCALENDAR found something at the path (405, or
	// any status with DAV:resource-must-be-null). It also matches
	// fs.ErrExist.
	ErrExists error = &davError{"webdav: already exists", fs.ErrExist}
	// ErrPreconditionFailed: an If-Match, If-None-Match or If condition
	// failed (412), so nothing was changed.
	ErrPreconditionFailed = errors.New("webdav: precondition failed")
	// ErrLocked: the resource is locked and the request did not carry the
	// lock token (423).
	ErrLocked = errors.New("webdav: locked")
	// ErrUnauthorized: the server wants credentials, or refused the ones
	// sent (401). It also matches fs.ErrPermission.
	ErrUnauthorized error = &davError{"webdav: unauthorized", fs.ErrPermission}
	// ErrForbidden: the server refused the request (403). It also matches
	// fs.ErrPermission.
	ErrForbidden error = &davError{"webdav: forbidden", fs.ErrPermission}
	// ErrInsufficientStorage: the server is out of space or quota (507).
	ErrInsufficientStorage = errors.New("webdav: insufficient storage")
	// ErrSyncTokenInvalid: the server no longer accepts the sync token;
	// throw it away and sync again from "".
	ErrSyncTokenInvalid = errors.New("webdav: sync token no longer valid")
	// ErrNoRange: the server answered a range request with the whole
	// resource (200), so the range cannot be read this way.
	ErrNoRange = errors.New("webdav: server does not support range requests")
	// ErrNotDAV: the server does not support the WebDAV method or report
	// (405 or 501 to a WebDAV method, any status with DAV:supported-report,
	// or a plain 200 to PROPFIND or REPORT).
	ErrNotDAV = errors.New("webdav: WebDAV method or report not supported")
	// ErrInsecureAuth: credentials would go over plain http to a host
	// other than loopback, and Options.AllowInsecureAuth is false.
	ErrInsecureAuth = errors.New("webdav: refusing to send credentials over plain http")
	// ErrTooLarge: a response went over one of the limits in Options.
	ErrTooLarge = errors.New("webdav: response too large")
	// ErrTruncated: the server marked a query or multiget of caldav or
	// carddav as cut short (507 for the collection), so what came with the
	// error is not everything.
	//
	// Experimental: only net/webdav/caldav and carddav return it, and they are
	// Experimental.
	ErrTruncated = errors.New("webdav: server returned only part of the result")
	// ErrBadResponse: the server's answer could not be read: malformed
	// XML, a missing or foreign href, a wrong Content-Range.
	ErrBadResponse = errors.New("webdav: bad response")
)

// davError is a sentinel that also matches a standard library error.
type davError struct {
	msg string
	is  error
}

func (e *davError) Error() string        { return e.msg }
func (e *davError) Is(target error) bool { return target == e.is }

// StatusError is a request that got an unexpected HTTP status. errors.Is
// maps it to the sentinel for its status (ErrNotFound, ErrLocked and so
// on); errors.As gives the details.
type StatusError struct {
	// Method is the HTTP method, such as "PROPFIND".
	Method string
	// Path is the reference the request was for, as the caller gave it.
	Path string
	// StatusCode is the HTTP status, such as 404.
	StatusCode int
	// Condition is the first DAV, CalDAV or CardDAV element of a DAV:error
	// body (RFC 4918 section 16), or else its first child, such as
	// {DAV:, lock-token-submitted}; zero when the body had none.
	Condition xml.Name
	// Body is up to the first 1 KiB of the response body, as text.
	Body string

	syncReport bool // a sync-collection REPORT: 410 means the token expired
}

func (e *StatusError) Error() string {
	what := e.Method
	if e.Path != "" { // "" is the endpoint itself
		what += " " + printable(e.Path)
	}
	s := fmt.Sprintf("webdav: %s: %d %s", what, e.StatusCode, http.StatusText(e.StatusCode))
	if e.Condition.Local != "" {
		s += " (" + condString(e.Condition) + ")"
	}
	return s
}

func condString(n xml.Name) string {
	if n.Space == "DAV:" {
		return printable("DAV:" + n.Local)
	}
	if n.Space == "" {
		return printable(n.Local)
	}
	return printable("{" + n.Space + "}" + n.Local)
}

// printable returns s, quoted when it holds a character that is not
// printable, so text from a server cannot send control sequences to a
// terminal that shows the error.
func printable(s string) string {
	if !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return strconv.Quote(s)
	}
	return s
}

// Is reports whether target is the sentinel for e's status and
// condition.
func (e *StatusError) Is(target error) bool {
	for _, s := range statusSentinels(e.Method, e.StatusCode, e.Condition, e.syncReport) {
		if s == target || errors.Is(s, target) {
			return true
		}
	}
	return false
}

func statusSentinels(method string, code int, cond xml.Name, sync bool) []error {
	if cond.Space == "DAV:" && cond.Local == "valid-sync-token" {
		return []error{ErrSyncTokenInvalid}
	}
	if cond.Space == "DAV:" && cond.Local == "supported-report" {
		return []error{ErrNotDAV}
	}
	if cond.Space == "DAV:" && cond.Local == "resource-must-be-null" {
		return []error{ErrExists} // Radicale answers 409, Cyrus 403
	}
	switch code {
	case http.StatusNotFound:
		return []error{ErrNotFound}
	case http.StatusGone:
		if sync {
			return []error{ErrSyncTokenInvalid}
		}
		return []error{ErrNotFound}
	case http.StatusConflict:
		// A CalDAV server answers 409 for a broken precondition too, such
		// as a UID that another object has. Others, SabreDAV for one, add
		// an element of their own to a missing parent's 409.
		switch cond.Space {
		case davxml.NSDAV, davxml.NSCalDAV, davxml.NSCardDAV:
			return nil
		}
		switch method {
		case "MKCOL", "MKCALENDAR", http.MethodPut, "COPY", "MOVE", "LOCK":
			return []error{ErrNotFound}
		}
	case http.StatusMethodNotAllowed:
		switch method {
		case "MKCOL", "MKCALENDAR":
			return []error{ErrExists}
		case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodPost, http.MethodOptions:
			return nil
		}
		return []error{ErrNotDAV}
	case http.StatusNotImplemented:
		return []error{ErrNotDAV}
	case http.StatusPreconditionFailed:
		return []error{ErrPreconditionFailed}
	case http.StatusLocked:
		return []error{ErrLocked}
	case http.StatusUnauthorized:
		return []error{ErrUnauthorized}
	case http.StatusForbidden:
		return []error{ErrForbidden}
	case http.StatusInsufficientStorage:
		return []error{ErrInsufficientStorage}
	}
	return nil
}

// PathStatus is one failure inside a 207 Multi-Status answer.
type PathStatus struct {
	// Path is the member the status is for, in the form Resource.Path
	// uses. It is empty when the href could not be used (see the
	// package doc on hrefs); Href then says what the server sent.
	Path string
	// Href is the member's href as the server sent it.
	Href string
	// Prop is the property the status is for (PROPPATCH); zero for a
	// whole member.
	Prop xml.Name
	// StatusCode is the member's or property's HTTP status.
	StatusCode int
	// Condition is the DAV:error precondition, if the server sent one.
	Condition xml.Name
	// Description is the DAV:responsedescription, if any.
	Description string
}

// MultiStatusError is a write (DELETE, COPY, MOVE, PROPPATCH, PUT, MKCOL
// or LOCK) that the server answered with 207 Multi-Status, or 424 with a
// multistatus body (Apache), naming members or properties that failed. errors.Is matches the sentinel of any failed entry (ErrLocked
// when one member was locked).
type MultiStatusError struct {
	// Method is the HTTP method, such as "DELETE".
	Method string
	// Path is the reference the request was for, as the caller gave it.
	Path string
	// Failed lists each entry whose status was not 2xx.
	Failed []PathStatus
}

func (e *MultiStatusError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "webdav: %s %s: %d failed", e.Method, printable(e.Path), len(e.Failed))
	for i, f := range e.Failed {
		if i == 3 {
			b.WriteString("; ...")
			break
		}
		b.WriteString("; ")
		if f.Path != "" {
			b.WriteString(printable(f.Path))
		} else {
			b.WriteString(strconv.Quote(f.Href))
		}
		if f.Prop.Local != "" {
			b.WriteString(" " + condString(f.Prop))
		}
		fmt.Fprintf(&b, ": %d", f.StatusCode)
	}
	return b.String()
}

// Is reports whether target is the sentinel of any failed entry.
func (e *MultiStatusError) Is(target error) bool {
	for _, f := range e.Failed {
		for _, s := range statusSentinels(e.Method, f.StatusCode, f.Condition, false) {
			if s == target || errors.Is(s, target) {
				return true
			}
		}
	}
	return false
}
