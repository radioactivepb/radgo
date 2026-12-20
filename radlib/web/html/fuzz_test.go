package html

import (
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, s := range []string{"<p>x", "<table><tr><td>a<b>c</table>", "<svg><foreignObject><p>x</svg>", "<select><button><selectedcontent></button><option>X", "<template><td>x</template>", "<?pi x?><!doctype html>"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		doc := ParseString(s)
		out := OuterHTML(doc)
		ParseString(out)
		ParseFragment(s, &Node{Type: ElementNode, Data: "td", Namespace: HTMLNS})
		ParseFragment(s, &Node{Type: ElementNode, Data: "path", Namespace: SVGNS})
	})
}

func BenchmarkParse(b *testing.B) {
	var src []byte
	for _, tc := range loadTreeTests(b) {
		src = append(src, tc.data...)
	}
	s := string(src)
	b.SetBytes(int64(len(s)))
	for i := 0; i < b.N; i++ {
		ParseString(s)
	}
}
