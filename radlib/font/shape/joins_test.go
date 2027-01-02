package shape

import "testing"

func TestJoins(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"\u0628", "\u062a", true},        // beh, teh
		{"\u0628", "\u0627", true},        // beh, alef
		{"\u0627", "\u0628", false},       // alef joins only the letter before it
		{"\u0628\u064e", "\u062a", true},  // a vowel sign between them
		{"\u0628", "\u064e\u062a", true},  //
		{"\u0628\u200c", "\u062a", false}, // zero width non-joiner
		{"\u0627", "\u200d", false},       //
		{"\u0628", "\u200d", true},        // zero width joiner
		{"\u0640", "\u0628", true},        // tatweel
		{"\u0628", "\u0640", true},        //
		{"\u0628", "\u0621", false},       // hamza
		{"\u0628", " ", false},            //
		{"\u0628", "a", false},            //
		{"\u0628", "1", false},            //
		{"\u0628", "", false},             //
		{"", "\u0628", false},             //
		{"\u0628", "\u064e", false},       // nothing but a mark
		{"\u05d0", "\u05d1", false},       // Hebrew
		{"\u0712", "\u0710", true},        // Syriac beth, alaph
		{"\u0715", "\u0712", false},       // dalath
		{"\u07ca", "\u07cb", true},        // N'Ko
		{"ab", "cd", false},               //
	} {
		if got := Joins(c.a, c.b); got != c.want {
			t.Errorf("Joins(%+q, %+q) = %v", c.a, c.b, got)
		}
	}
}
