package retry

import (
	"net/http"
	"testing"
)

// The server's words stay in the Status field and out of the message.
func TestStatusTextIsNotTheServers(t *testing.T) {
	err := ResponseError(&http.Response{StatusCode: 503, Status: "503 \x1b[31mpay at example.invalid", Header: http.Header{}})
	if err == nil || err.Error() != "retry: HTTP 503 Service Unavailable" {
		t.Errorf("message %q", err)
	}
	if s := (&StatusError{StatusCode: 599, Status: "599 words"}).Error(); s != "retry: HTTP 599" {
		t.Errorf("message of an unknown code %q", s)
	}
}
