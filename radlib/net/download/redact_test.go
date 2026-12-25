package download

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// The password in a URL is not in an error, also when the URL is not
// well formed.
func TestDownloadErrorsHidePassword(t *testing.T) {
	srv := &downloadServer{statuses: []int{404, 404}}
	ok := strings.Replace(downloadStart(t, srv), "http://", "http://me:s3cret@", 1)
	for _, u := range []string{ok, "http://me:s3cret%zz@localhost/x", "http://me:s3cret@127.0.0.1:1/x"} {
		_, err := File(context.Background(), u, filepath.Join(t.TempDir(), "f"), &Options{Retry: downloadFastRetry})
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("File: %v", err)
		}
		_, err = NewReader(context.Background(), u, &ReaderOptions{Retry: downloadFastRetry})
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("NewReader: %v", err)
		}
	}
}
