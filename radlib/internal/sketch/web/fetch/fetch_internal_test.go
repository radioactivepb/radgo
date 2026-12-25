package fetch

import (
	"errors"
	"strings"
	"testing"
)

func TestModeString(t *testing.T) {
	tests := []struct {
		m    Mode
		want string
	}{
		{ModeNoCORS, "no-cors"}, {ModeCORS, "cors"}, {ModeSameOrigin, "same-origin"},
		{ModeNavigate, "navigate"}, {ModeWebSocket, "websocket"}, {Mode(200), ""},
	}
	for _, tc := range tests {
		if got := tc.m.String(); got != tc.want {
			t.Errorf("Mode(%d).String() = %q, want %q", tc.m, got, tc.want)
		}
	}
}

func TestTaintingEscalate(t *testing.T) {
	tests := []struct{ from, next, want Tainting }{
		{TaintBasic, TaintCORS, TaintCORS},
		{TaintBasic, TaintOpaque, TaintOpaque},
		{TaintCORS, TaintBasic, TaintCORS},
		{TaintOpaque, TaintCORS, TaintOpaque},
		{TaintOpaque, TaintOpaque, TaintOpaque},
	}
	for _, tc := range tests {
		if got := tc.from.Escalate(tc.next); got != tc.want {
			t.Errorf("%d.Escalate(%d) = %d, want %d", tc.from, tc.next, got, tc.want)
		}
	}
}

func TestDestinationIsNavigation(t *testing.T) {
	tests := []struct {
		d    Destination
		want bool
	}{
		{DestDocument, true}, {DestIframe, true}, {"embed", true}, {"frame", true}, {"object", true},
		{DestEmpty, false}, {DestScript, false}, {DestImage, false}, {"Document", false},
	}
	for _, tc := range tests {
		if got := tc.d.isNavigation(); got != tc.want {
			t.Errorf("Destination(%q).isNavigation() = %v, want %v", tc.d, got, tc.want)
		}
	}
}

func TestUrgency(t *testing.T) {
	tests := []struct {
		name string
		u    Urgency
		want int
	}{
		{"zero value is default", 0, 3},
		{"new 0", NewUrgency(0), 0},
		{"new 3", NewUrgency(3), 3},
		{"new 7", NewUrgency(7), 7},
		{"negative clamps", NewUrgency(-5), 0},
		{"large clamps", NewUrgency(99), 7},
		{"raw out of range", Urgency(200), 3},
	}
	for _, tc := range tests {
		if got := tc.u.Value(); got != tc.want {
			t.Errorf("%s: Value() = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestTypeString(t *testing.T) {
	tests := []struct {
		t    Type
		want string
	}{
		{TypeBasic, "basic"}, {TypeCORS, "cors"}, {TypeDefault, "default"},
		{TypeOpaque, "opaque"}, {TypeOpaqueRedirect, "opaqueredirect"}, {Type(250), "error"},
	}
	for _, tc := range tests {
		if got := tc.t.String(); got != tc.want {
			t.Errorf("Type(%d).String() = %q, want %q", tc.t, got, tc.want)
		}
	}
}

func TestReasonString(t *testing.T) {
	tests := []struct {
		r    Reason
		want string
	}{
		{ReasonCORS, "cors"}, {ReasonRedirect, "redirect"}, {ReasonBlob, "blob"}, {Reason(250), "unknown"},
	}
	for _, tc := range tests {
		if got := tc.r.String(); got != tc.want {
			t.Errorf("Reason(%d).String() = %q, want %q", tc.r, got, tc.want)
		}
	}
	for r := Reason(0); int(r) < len(reasonNames); r++ {
		if r.String() == "" || r.String() == "unknown" {
			t.Errorf("Reason(%d) has no name", r)
		}
	}
}

func TestNetworkError(t *testing.T) {
	cause := errors.New("boom")
	tests := []struct {
		name string
		err  *NetworkError
		want string
	}{
		{"reason only", &NetworkError{Reason: ReasonCORS}, "fetch: cors"},
		{"detail", &NetworkError{Reason: ReasonNetwork, Detail: "dns"}, "fetch: network: dns"},
		{"cause", &NetworkError{Reason: ReasonAborted, Err: cause}, "fetch: aborted: boom"},
		{"all", &NetworkError{Reason: ReasonBlob, Detail: "d", Err: cause}, "fetch: blob: d: boom"},
	}
	for _, tc := range tests {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("%s: Error() = %q, want %q", tc.name, got, tc.want)
		}
	}
	e := &NetworkError{Reason: ReasonNetwork, Err: cause}
	if !errors.Is(e, cause) || e.Unwrap() != cause {
		t.Error("Unwrap does not return the cause")
	}
}

func TestCertificateError(t *testing.T) {
	cause := errors.New("expired")
	tests := []struct {
		name string
		err  *CertificateError
		want string
	}{
		{"cause", &CertificateError{Host: "a.test", Err: cause}, "fetch: certificate for a.test: expired"},
		{"nil cause", &CertificateError{Host: "a.test"}, "fetch: certificate for a.test: invalid"},
	}
	for _, tc := range tests {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("%s: Error() = %q, want %q", tc.name, got, tc.want)
		}
	}
	if !errors.Is(&CertificateError{Err: cause}, cause) {
		t.Error("Unwrap does not return the cause")
	}
	if !strings.HasPrefix((&CertificateError{}).Error(), "fetch: ") {
		t.Error("missing package prefix")
	}
}
