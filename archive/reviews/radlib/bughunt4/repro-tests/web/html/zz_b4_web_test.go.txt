package html

import "testing"

// charsetFromContent searches strings.ToLower(s[i:]) but uses the index
// it finds in s. ToLower turns each invalid UTF-8 byte into U+FFFD (3
// bytes), so a non-UTF-8 byte before "charset" shifts the offset and
// the declared encoding is missed.
func TestB4PrescanContentNonUTF8(t *testing.T) {
	b := []byte("<meta http-equiv=\"Content-Type\" content=\"text/html;\xa0charset=utf-8\">")
	if enc := Prescan(b); enc == nil || enc.Name() != "UTF-8" {
		name := "nil"
		if enc != nil {
			name = enc.Name()
		}
		t.Errorf("Prescan = %s, want UTF-8", name)
	}
	if label, ok := charsetFromContent("\xff\xffcharset=utf-8"); !ok || label != "utf-8" {
		t.Errorf("charsetFromContent = %q, %v; want \"utf-8\", true", label, ok)
	}
}
