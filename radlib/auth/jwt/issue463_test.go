package jwt

import (
	"encoding/json"
	"testing"
)

// Issue #463: a NumericDate must be a JSON number, not a string holding one.
func TestIssue463NumericDateString(t *testing.T) {
	for _, in := range []string{`{"exp":"4102444800"}`, `{"exp":"1e3"}`, `{"nbf":"0"}`, `{"iat": "5"}`} {
		var c Claims
		if err := json.Unmarshal([]byte(in), &c); err == nil {
			t.Errorf("%s: accepted (exp=%v nbf=%v); a NumericDate must be a JSON number", in, c.ExpiresAt, c.NotBefore)
		}
	}
	for _, in := range []string{`{"exp":4102444800}`, `{"exp":1.5}`, `{"exp":null}`} {
		var c Claims
		if err := json.Unmarshal([]byte(in), &c); err != nil {
			t.Errorf("%s: %v", in, err)
		}
	}
}
