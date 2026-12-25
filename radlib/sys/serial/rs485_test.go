package serial

import (
	"errors"
	"testing"
)

func TestRS485Options(t *testing.T) {
	if _, err := normalize(Options{RS485: true, HardwareFlowControl: true}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("RS485 with hardware flow control: %v, want ErrInvalidOptions", err)
	}
	if o, err := normalize(Options{RS485: true}); err != nil || !o.RS485 {
		t.Errorf("RS485: %+v, %v", o, err)
	}
}
