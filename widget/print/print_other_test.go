//go:build !unix || darwin

package print

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPrintStubUnavailable(t *testing.T) {
	if _, err := PDF(context.Background(), strings.NewReader("%PDF-"), nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v, want ErrUnavailable", err)
	}
}
