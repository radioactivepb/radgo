package dlna

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
)

// maxReply is the largest answer to a command: a thousand entries fit many
// times over.
const maxReply = 8 << 20

// Error is a device's refusal of a command.
type Error struct {
	Action      string // such as "Browse"
	Code        int    // the UPnP error code
	Description string // the device's words
}

func (e *Error) Error() string {
	return fmt.Sprintf("dlna: %s: error %d %s", e.Action, e.Code, e.Description)
}

// Is matches fs.ErrNotExist for a folder or entry that the server doesn't have,
// and ErrUnsupported for a command that the device doesn't know and for a file
// that a renderer doesn't play.
func (e *Error) Is(target error) bool {
	switch target {
	case fs.ErrNotExist:
		return e.Action == "Browse" && e.Code == 701 || e.Action == "Search" && e.Code == 710
	case ErrUnsupported, errors.ErrUnsupported:
		// 714: a MIME type that the renderer doesn't play.
		return e.Code == 401 || e.Code == 602 || e.Action == "SetAVTransportURI" && e.Code == 714
	}
	return false
}

// arg is one argument of a command; devices want them in their order.
type arg struct{ name, value string }

// call sends a command to a service and returns the element of the answer that
// holds the results.
func (d *Device) call(ctx context.Context, s service, action string, args ...arg) (*node, error) {
	if s.control == "" {
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, action)
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\r\n" +
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&b, `<u:%s xmlns:u="%s">`, action, s.kind)
	for _, a := range args {
		fmt.Fprintf(&b, "<%s>%s</%s>", a.name, escape(a.value), a.name)
	}
	fmt.Fprintf(&b, `</u:%s></s:Body></s:Envelope>`, action)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.control, strings.NewReader(b.String()))
	if err != nil {
		return nil, fmt.Errorf("dlna: %s: %w", action, err)
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	// Some old devices only know this spelling, in capitals.
	req.Header["SOAPACTION"] = []string{`"` + s.kind + "#" + action + `"`}
	resp, err := d.own.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dlna: %s: %w", action, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusInternalServerError {
		return nil, fmt.Errorf("dlna: %s: %s answers %s", action, req.URL.Host, resp.Status)
	}
	data, err := readMax(resp.Body, maxReply)
	if err != nil {
		return nil, err
	}
	root, err := parseXML(data)
	if err != nil {
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("dlna: %s: %s answers %s", action, req.URL.Host, resp.Status)
		}
		return nil, err
	}
	body := root.child("Body")
	if f := body.child("Fault"); f != nil {
		u := f.child("detail").child("UPnPError")
		return nil, &Error{Action: action, Code: int(min(number(u.value("errorCode")), 1<<30)),
			Description: clean(u.value("errorDescription"))}
	}
	if r := body.child(action + "Response"); r != nil && resp.StatusCode == http.StatusOK {
		return r, nil
	}
	return nil, fmt.Errorf("dlna: %s: %s answers without a result (%s)", action, req.URL.Host, resp.Status)
}
