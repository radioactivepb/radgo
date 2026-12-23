package xlsx

import (
	"errors"
	"testing"
)

func TestErrTooManyRulesIsErrTooLarge(t *testing.T) {
	if !errors.Is(ErrTooManyRules, ErrTooLarge) {
		t.Error("ErrTooManyRules does not wrap ErrTooLarge")
	}
}
