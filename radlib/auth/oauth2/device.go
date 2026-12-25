package oauth2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// DeviceAuth is a device authorization response (RFC 8628 section 3.2).
// Show the user VerificationURI and UserCode (or VerificationURIComplete,
// for example as a QR code), then call DeviceAccessToken.
type DeviceAuth struct {
	DeviceCode              string
	UserCode                string
	VerificationURI         string
	VerificationURIComplete string        // empty if the server sends none
	Expiry                  time.Time     // zero if the server sends none
	Interval                time.Duration // between polls; zero means 5 seconds
}

// DeviceAuth starts the device authorization grant.
func (c *Config) DeviceAuth(ctx context.Context, opts ...AuthCodeOption) (*DeviceAuth, error) {
	if c.DeviceAuthURL == "" {
		return nil, errors.New("oauth2: Config.DeviceAuthURL is empty")
	}
	v := url.Values{}
	if len(c.Scopes) > 0 {
		v.Set("scope", strings.Join(c.Scopes, " "))
	}
	for _, o := range opts {
		o(v)
	}
	body, err := c.post(ctx, c.DeviceAuthURL, v)
	if err != nil {
		return nil, err
	}
	var r struct {
		DeviceCode              string  `json:"device_code"`
		UserCode                string  `json:"user_code"`
		VerificationURI         string  `json:"verification_uri"`
		VerificationURL         string  `json:"verification_url"` // Google's older name
		VerificationURIComplete string  `json:"verification_uri_complete"`
		ExpiresIn               float64 `json:"expires_in"`
		Interval                float64 `json:"interval"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("oauth2: device authorization response: %v", err)
	}
	if r.VerificationURI == "" {
		r.VerificationURI = r.VerificationURL
	}
	if r.DeviceCode == "" || r.UserCode == "" || r.VerificationURI == "" {
		return nil, errors.New("oauth2: device authorization response is missing fields")
	}
	d := &DeviceAuth{
		DeviceCode: r.DeviceCode, UserCode: r.UserCode, VerificationURI: r.VerificationURI,
		VerificationURIComplete: r.VerificationURIComplete,
	}
	if r.Interval > 0 && r.Interval < 1e6 {
		d.Interval = time.Duration(r.Interval * float64(time.Second))
	}
	if r.ExpiresIn > 0 {
		d.Expiry = time.Now().Add(time.Duration(r.ExpiresIn) * time.Second)
	}
	return d, nil
}

// DeviceAccessToken polls the token endpoint until the user approves or
// denies the request, the code expires or ctx ends. It follows the
// server's interval, backs off on slow_down, and doubles the interval and
// goes on when a poll times out (RFC 8628 section 3.5). A refusal is a
// *[Error] with the code "access_denied", "expired_token" or another of
// the server's; other network errors end the wait and are returned.
func (c *Config) DeviceAccessToken(ctx context.Context, da *DeviceAuth, opts ...AuthCodeOption) (*Token, error) {
	interval := da.Interval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	// pollUnit stands for a second in tests.
	interval = time.Duration(float64(interval) / float64(time.Second) * float64(pollUnit))
	if !da.Expiry.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, da.Expiry)
		defer cancel()
	}
	v := url.Values{
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code": {da.DeviceCode},
	}
	for _, o := range opts {
		o(v)
	}
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) && !da.Expiry.IsZero() && !time.Now().Before(da.Expiry) {
				return nil, &Error{Code: "expired_token", Description: "the device code expired"}
			}
			return nil, ctx.Err()
		case <-time.After(interval):
		}
		t, err := c.tokenRequest(ctx, v)
		if err == nil {
			return t, nil
		}
		var oe *Error
		if !errors.As(err, &oe) {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() && ctx.Err() == nil {
				// An overloaded server: ask less often.
				interval = min(2*interval, max(interval, 60*pollUnit))
				continue
			}
			if ctx.Err() != nil {
				continue // report how ctx ended
			}
			return nil, err
		}
		switch oe.Code {
		case "authorization_pending":
		case "slow_down":
			interval += 5 * pollUnit
		default:
			return nil, err
		}
	}
}

// pollUnit is one second; tests shorten it.
var pollUnit = time.Second
