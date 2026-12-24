package filesync

import (
	"strings"
	"testing"
)

// #344: the error for a missing marker says what to do about it.
func TestUnmarkedErrorWayOut344(t *testing.T) {
	msg := (&DeleteError{Side: A, Unmarked: true, Deletes: 4, Known: 21}).Error()
	if !strings.Contains(msg, "AllowDeletes") {
		t.Errorf("no way out in %q", msg)
	}
}
