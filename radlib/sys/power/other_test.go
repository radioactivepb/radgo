//go:build !linux && !darwin && !windows

package power

import (
	"context"
	"errors"
	"testing"
)

func TestReadUnsupported(t *testing.T) {
	st, err := Read(context.Background())
	if !errors.Is(err, ErrUnsupported) || st.Percent != -1 || st.OnBattery || st.Batteries != nil {
		t.Errorf("Read = %+v, %v; want Percent -1 and ErrUnsupported", st, err)
	}
}
