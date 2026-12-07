package shape

// ScriptOf returns the ISO 15924 code of r's Unicode Script property,
// such as "Latn" or "Arab": "Zyyy" for characters common to many scripts
// (spaces, digits, punctuation), "Zinh" for those that take the script
// of the character before (combining marks), and "Zzzz" for unassigned
// code points. Text is shaped one script at a time, so callers use it to
// split text into runs, attaching Zyyy and Zinh characters to a
// neighbouring run.
func ScriptOf(r rune) string { return scriptOf(r) }

// ScriptDirection returns the direction a script is written in
// horizontally: RTL for Arabic, Hebrew and the like, LTR for most, and 0
// for scripts written both ways.
func ScriptDirection(script string) Direction { return horizontalDirection(normalizeScript(script)) }
