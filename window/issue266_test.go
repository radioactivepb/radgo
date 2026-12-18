package window

import (
	"reflect"
	"testing"
)

// A text/uri-list given to StartDrag becomes one pasteboard item per
// URI, without the line ends, on macOS (#266); the whole list used to be
// written as one public.file-url.
func TestIssue266DragItems(t *testing.T) {
	text := []byte("two files")
	for _, c := range []struct {
		name string
		data map[string][]byte
		want []dragItem
	}{
		{"one file", map[string][]byte{"text/uri-list": []byte("file:///a/b\r\n")},
			[]dragItem{{url: "file:///a/b", data: map[string][]byte{}}}},
		{"two files and text", map[string][]byte{
			"text/uri-list":            []byte("file:///a/b%20c.txt\r\nfile:///d\r\n"),
			"text/plain;charset=utf-8": text,
		}, []dragItem{
			{url: "file:///a/b%20c.txt", data: map[string][]byte{"text/plain;charset=utf-8": text}},
			{url: "file:///d"},
		}},
		{"comments, blank lines, bare LF, no last line end", map[string][]byte{
			"Text/URI-List; charset=utf-8": []byte("# from radui\r\n\r\nfile:///a\n  https://example.com/x \r\n#end\nfile:///z"),
		}, []dragItem{
			{url: "file:///a", data: map[string][]byte{}},
			{url: "https://example.com/x"},
			{url: "file:///z"},
		}},
		{"the list under two spellings", map[string][]byte{
			"text/uri-list":               []byte("file:///a\r\nfile:///b\r\n"),
			"text/uri-list;charset=utf-8": []byte("file:///a\r\nfile:///b\r\n"),
		}, []dragItem{{url: "file:///a", data: map[string][]byte{}}, {url: "file:///b"}}},
		{"text only", map[string][]byte{"text/plain": text},
			[]dragItem{{data: map[string][]byte{"text/plain": text}}}},
		{"a list with no URI, and text", map[string][]byte{"text/uri-list": []byte("# nothing\r\n"), "text/plain": text},
			[]dragItem{{data: map[string][]byte{"text/plain": text}}}},
		{"a list with no URI", map[string][]byte{"text/uri-list": []byte("\r\n")}, nil},
		{"nothing", nil, nil},
	} {
		if got := dragItems(c.data); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: dragItems = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestIssue266URLPasteboardType(t *testing.T) {
	for uri, want := range map[string]string{
		"file:///a/b":         utiFileURL,
		"FILE:///a/b":         utiFileURL,
		"file:/a":             utiFileURL,
		"https://example.com": utiURL,
		"filed://x":           utiURL,
		"file":                utiURL,
		"":                    utiURL,
	} {
		if got := urlPasteboardType(uri); got != want {
			t.Errorf("urlPasteboardType(%q) = %q, want %q", uri, got, want)
		}
	}
}
