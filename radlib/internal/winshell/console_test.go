package winshell

import "testing"

func TestConsoleClass(t *testing.T) {
	for class, want := range map[string]bool{
		"ConsoleWindowClass": true, "PseudoConsoleWindow": true,
		"": false, "ConsoleWindowClass2": false, "Notepad": false,
		"CASCADIA_HOSTING_WINDOW_CLASS": false, // Windows Terminal's own window
	} {
		if got := ConsoleClass(class); got != want {
			t.Errorf("ConsoleClass(%q) = %v", class, got)
		}
	}
}
