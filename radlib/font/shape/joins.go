package shape

// Joins reports whether the last letter of a and the first one of b, which
// comes after it in the text, are joined when they stand side by side, as
// letters of Arabic, Syriac, N'Ko and other cursive scripts are. Combining
// marks don't matter, and U+200C and U+200D part and join as they do in text.
//
// It is for programs that draw each character on its own, such as a terminal.
// Shaped together with a tatweel (U+0640) or U+200D on the sides where it is
// joined, a letter gets the form that it has in the word.
//
// Experimental: new in 1.6.
func Joins(a, b string) bool {
	before, after := jtU, jtU
	for _, r := range a {
		if t := joiningType(r, genCat(r)); t != jtT {
			before = t
		}
	}
	for _, r := range b {
		if after = joiningType(r, genCat(r)); after != jtT {
			break
		}
	}
	return (before == jtD || before == jtL) && after != jtU && after != jtL && after != jtT
}
