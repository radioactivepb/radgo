package pagemeta

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/web/html"
)

// tokenizerSeesBody reports whether web/html's tokenizer, switched into
// raw text as the tree builder switches it, finds a <body start tag
// outside a <template>.
func tokenizerSeesBody(s string) bool {
	z := html.NewTokenizerString(s)
	templates := 0
	for {
		t := z.Next()
		switch {
		case t.Type == html.EOFToken:
			return false
		case t.Type == html.EndTagToken && t.Data == "template":
			templates = max(templates-1, 0)
		case t.Type != html.StartTagToken:
		case t.Data == "template":
			templates++
		case t.Data == "body" && templates == 0:
			return true
		case t.Data == "title" || t.Data == "textarea":
			z.SetState(html.RCDATAState)
		case t.Data == "script":
			z.SetState(html.ScriptDataState)
		case t.Data == "plaintext":
			z.SetState(html.PLAINTEXTState)
		case rawTextElements[t.Data]:
			z.SetState(html.RAWTEXTState)
		}
	}
}

// FuzzBodyStart checks the scanner that ends the read of a page against
// the tokenizer, and that the pieces a page arrives in make no
// difference.
func FuzzBodyStart(f *testing.F) {
	for _, s := range []string{
		`<head><script>"<body>"</script><!-- <body> --><meta c="<body>"></head><body>`,
		`<!--><title></title ><body/>`, `<?x <body>?><body >`, `</ <body><!x<body>`,
		`<a b='>' c=d>e</a x=">"><style></stylex></style><BODY a>`,
		`<plaintext></plaintext><body>`, `<a =">"<body>`, `<a/b=<body> ><body>`,
		`<template><template></template><body></template><body>`, `</template><body>`,
	} {
		f.Add(s, 3)
	}
	f.Fuzz(func(t *testing.T, s string, cut int) {
		var whole headScanner
		i := whole.bodyStart([]byte(s))
		var pieces headScanner
		j := -1
		if cut > 0 && cut < len(s) {
			j = pieces.bodyStart([]byte(s[:cut]))
		}
		if j < 0 {
			j = pieces.bodyStart([]byte(s))
		}
		if i != j {
			t.Fatalf("%q: at %d in one piece, %d in two", s, i, j)
		}
		if i >= 0 && !strings.HasPrefix(strings.ToLower(s[i:min(i+5, len(s))]), "<body") {
			t.Fatalf("%q: offset %d is not a body tag", s, i)
		}
		// The scanner leaves out the script data escape states.
		low := strings.ToLower(s)
		if strings.Contains(low, "<script") && strings.Contains(low, "<!--") {
			return
		}
		if tokenizerSeesBody(s) && i < 0 {
			t.Fatalf("%q: the tokenizer sees a body tag, the scanner none", s)
		}
		if i >= 0 && tokenizerSeesBody(s[:i]) {
			t.Fatalf("%q: a body tag before offset %d", s, i)
		}
		if i >= 0 && !tokenizerSeesBody(s[:i]+"<body>") {
			t.Fatalf("%q: no body tag at offset %d", s, i)
		}
	})
}
