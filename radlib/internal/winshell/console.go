package winshell

// ConsoleClass reports whether class is the window class of a console:
// the classic console window, or the hidden one that a program in Windows
// Terminal, or in any other pseudo console, gets for its console.
func ConsoleClass(class string) bool {
	return class == "ConsoleWindowClass" || class == "PseudoConsoleWindow"
}
