package update

import (
	"context"
	"strings"
	"testing"
)

// The password in ManifestURL is not in any error of Check.
func TestErrorsHidePassword(t *testing.T) {
	f := setup(t, []byte("x"))
	f.srv.put("/rel/big.json", make([]byte, 100))
	f.u.MaxManifest = 10
	base := "http://me:s3cret@" + strings.TrimPrefix(f.srv.URL, "http://")
	for _, u := range []string{base + "/rel/missing.json", base + "/rel/big.json", "http://me:s3cret%zz@localhost/x.json"} {
		f.u.ManifestURL = u
		if _, err := f.u.Check(context.Background()); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%v", err)
		}
	}
}
