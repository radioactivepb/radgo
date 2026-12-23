package bcrypt

import "testing"

// A negative MaxCost means no limit below the format's own (#220).
func TestNegativeMaxCost(t *testing.T) {
	h, err := GenerateFromPassword([]byte("secret"), MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := CompareHashAndPasswordWith(h, []byte("secret"), &CompareOptions{MaxCost: -1}); err != nil {
		t.Errorf("MaxCost -1: %v", err)
	}
}
