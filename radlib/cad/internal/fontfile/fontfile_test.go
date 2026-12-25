package fontfile

import "testing"

func TestTrueType(t *testing.T) {
	for _, tt := range []struct {
		file, name string
		ok         bool
	}{
		{"arial.ttf", "arial", true},
		{"ARIAL.TTF", "ARIAL", true},
		{"simsun.ttc", "simsun", true},
		{"MSGothic.Ttc", "MSGothic", true},
		{"SourceSans.otf", "SourceSans", true},
		{".ttc", "", true},
		{"txt.shx", "txt.shx", false},
		{"txt", "txt", false},
		{"ttc", "ttc", false},
		{"simsun.ttc.shx", "simsun.ttc.shx", false},
		{"", "", false},
	} {
		if name, ok := TrueType(tt.file); name != tt.name || ok != tt.ok {
			t.Errorf("TrueType(%q) = %q, %v; want %q, %v", tt.file, name, ok, tt.name, tt.ok)
		}
	}
}
