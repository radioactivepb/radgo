package sasl

import (
	"encoding/base64"
	"testing"
)

func TestChoose(t *testing.T) {
	cases := []struct {
		offered []string
		want    string
		bearer  bool
		out     string
	}{
		{[]string{"login", "plain", "cram-md5"}, "", false, "CRAM-MD5"},
		{[]string{"LOGIN", "PLAIN"}, "", false, "PLAIN"},
		{[]string{"LOGIN"}, "*", false, "LOGIN"},
		{[]string{"LOGIN", "PLAIN"}, "LOGIN", false, "LOGIN"},
		{[]string{"PLAIN"}, "LOGIN", false, ""},
		{[]string{"PLAIN", "XOAUTH2"}, "", true, "XOAUTH2"},
		{[]string{"XOAUTH2", "OAUTHBEARER"}, "", true, "OAUTHBEARER"},
		{[]string{"PLAIN"}, "", true, ""},
		{nil, "", false, ""},
	}
	for _, c := range cases {
		if got := Choose(c.offered, c.want, c.bearer); got != c.out {
			t.Errorf("Choose(%v, %q, %v) = %q, want %q", c.offered, c.want, c.bearer, got, c.out)
		}
	}
}

func dec(t *testing.T, s string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMechanisms(t *testing.T) {
	cr := Credentials{User: "tim", Password: "tanstaaftanstaaf", Authzid: "z", Bearer: "tok", Host: "h", Port: "25"}
	ir, _ := Start("PLAIN", cr)
	if got := dec(t, ir); got != "z\x00tim\x00tanstaaftanstaaf" {
		t.Errorf("PLAIN = %q", got)
	}
	ir, step := Start("LOGIN", cr)
	r, _ := step([]byte("Password:"))
	if dec(t, ir) != "tim" || dec(t, r) != "tanstaaftanstaaf" {
		t.Errorf("LOGIN = %q %q", dec(t, ir), dec(t, r))
	}
	// RFC 2195 section 2 example
	ir, step = Start("CRAM-MD5", cr)
	r, _ = step([]byte("<1896.697170952@postoffice.reston.mci.net>"))
	if ir != "" || dec(t, r) != "tim b913a602c7eda7a495b4e6e7334d3890" {
		t.Errorf("CRAM-MD5 = %q %q", ir, dec(t, r))
	}
	ir, _ = Start("XOAUTH2", cr)
	if got := dec(t, ir); got != "user=tim\x01auth=Bearer tok\x01\x01" {
		t.Errorf("XOAUTH2 = %q", got)
	}
	ir, step = Start("OAUTHBEARER", cr)
	r, _ = step(nil)
	if got := dec(t, ir); got != "n,a=tim,\x01host=h\x01port=25\x01auth=Bearer tok\x01\x01" || r != "AQ==" {
		t.Errorf("OAUTHBEARER = %q %q", got, r)
	}
	if _, step = Start("GSSAPI", cr); !Known("GSSAPI") || Known("BOGUS") {
		t.Error("Known")
	}
	if r, _ = step(nil); r != "*" {
		t.Errorf("unknown mech step = %q", r)
	}
}
