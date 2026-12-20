package notify

import (
	"encoding/xml"
	"image"
	"image/color"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
)

// toastElem is one element of a parsed toast document.
type toastElem struct {
	name  string
	path  string // parent names joined with "/"
	attrs map[string]string
	text  string
}

// parseToast parses doc strictly and returns its elements in order.
func parseToast(t *testing.T, doc string) []toastElem {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(doc))
	d.Strict = true
	var out []toastElem
	var stack []int
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("%v in %q", err, doc)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			var path []string
			for _, i := range stack {
				path = append(path, out[i].name)
			}
			e := toastElem{name: tok.Name.Local, path: strings.Join(path, "/"), attrs: map[string]string{}}
			if tok.Name.Space != "" {
				t.Fatalf("namespace %q in %q", tok.Name.Space, doc)
			}
			for _, a := range tok.Attr {
				if a.Name.Space != "" {
					t.Fatalf("attribute namespace in %q", doc)
				}
				e.attrs[a.Name.Local] = a.Value
			}
			out = append(out, e)
			stack = append(stack, len(out)-1)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				out[stack[len(stack)-1]].text += string(tok)
			} else if strings.TrimSpace(string(tok)) != "" {
				t.Fatalf("text outside the toast in %q", doc)
			}
		default:
			t.Fatalf("unexpected token %T in %q", tok, doc)
		}
	}
	return out
}

// xmlClean is s as it reads back from the document: invalid UTF-8 and
// characters XML does not allow become U+FFFD.
func xmlClean(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		i += w
		ok := r == 0x09 || r == 0x0A || r == 0x0D ||
			r >= 0x20 && r <= 0xD7FF ||
			r >= 0xE000 && r <= 0xFFFD ||
			r >= 0x10000 && r <= 0x10FFFF
		if !ok || r == utf8.RuneError && w == 1 {
			r = utf8.RuneError
		}
		b.WriteRune(r)
	}
	return b.String()
}

// checkToast checks that doc is exactly the toast n should give: the
// allowed elements and attributes only, the texts and buttons from n,
// and arguments that parse back to id.
func checkToast(t *testing.T, doc, id string, n *Notification, logo string) {
	t.Helper()
	allowed := map[string]map[string]bool{
		"toast":   {"launch": true, "duration": true},
		"visual":  {},
		"binding": {"template": true},
		"text":    {},
		"image":   {"placement": true, "src": true},
		"actions": {},
		"action":  {"content": true, "arguments": true, "activationType": true},
		"audio":   {"silent": true},
	}
	parents := map[string]string{
		"toast": "", "visual": "toast", "binding": "toast/visual",
		"text": "toast/visual/binding", "image": "toast/visual/binding",
		"actions": "toast", "action": "toast/actions", "audio": "toast",
	}
	var texts []string
	var acts []Action
	count := map[string]int{}
	for _, e := range parseToast(t, doc) {
		attrs, ok := allowed[e.name]
		if !ok {
			t.Fatalf("element %q in %q", e.name, doc)
		}
		if parents[e.name] != e.path {
			t.Fatalf("element %q under %q in %q", e.name, e.path, doc)
		}
		for k := range e.attrs {
			if !attrs[k] {
				t.Fatalf("attribute %s on %s in %q", k, e.name, doc)
			}
		}
		count[e.name]++
		switch e.name {
		case "toast":
			gid, act, ok := parseToastArgs(e.attrs["launch"])
			if !ok || gid != id || act != DefaultAction {
				t.Fatalf("launch %q for %q", e.attrs["launch"], id)
			}
			want := ""
			if n.Urgency == Critical || n.Timeout < 0 {
				want = "long"
			}
			if e.attrs["duration"] != want {
				t.Fatalf("duration %q", e.attrs["duration"])
			}
		case "binding":
			if e.attrs["template"] != "ToastGeneric" {
				t.Fatal(e.attrs)
			}
		case "text":
			texts = append(texts, e.text)
		case "image":
			if e.attrs["placement"] != "appLogoOverride" || e.attrs["src"] != xmlClean(logo) {
				t.Fatal(e.attrs)
			}
		case "action":
			if e.attrs["activationType"] != "foreground" {
				t.Fatal(e.attrs)
			}
			gid, act, ok := parseToastArgs(e.attrs["arguments"])
			if !ok || gid != id {
				t.Fatalf("arguments %q for %q", e.attrs["arguments"], id)
			}
			acts = append(acts, Action{ID: act, Label: e.attrs["content"]})
		case "audio":
			if e.attrs["silent"] != "true" {
				t.Fatal(e.attrs)
			}
		}
		if e.name != "text" && strings.TrimSpace(e.text) != "" {
			t.Fatalf("text in %s: %q", e.name, e.text)
		}
	}
	for name, max := range map[string]int{"toast": 1, "visual": 1, "binding": 1, "image": 1, "actions": 1, "audio": 1, "action": toastMaxActions} {
		if count[name] > max {
			t.Fatalf("%d %s elements in %q", count[name], name, doc)
		}
	}
	if count["toast"] != 1 || count["binding"] != 1 {
		t.Fatalf("no toast or binding in %q", doc)
	}
	if (logo != "") != (count["image"] == 1) {
		t.Fatalf("image %d for logo %q", count["image"], logo)
	}
	wantTexts := []string{xmlClean(cutUTF16(n.Title, toastMaxTitle))}
	if n.Body != "" {
		wantTexts = append(wantTexts, xmlClean(cutUTF16(n.Body, toastMaxBody)))
	}
	if strings.Join(texts, "\x00") != strings.Join(wantTexts, "\x00") {
		t.Fatalf("texts %q, want %q", texts, wantTexts)
	}
	wantActs := toastActions(n.Actions)
	if len(acts) != len(wantActs) {
		t.Fatalf("%d actions, want %d", len(acts), len(wantActs))
	}
	for i, a := range wantActs {
		if acts[i].ID != a.ID || acts[i].Label != xmlClean(a.Label) {
			t.Fatalf("action %d: %+v, want %+v", i, acts[i], a)
		}
	}
	if silent := n.Silent || n.Urgency == Low; silent != (count["audio"] == 1) {
		t.Fatalf("audio %d, silent %v", count["audio"], silent)
	}
}

func TestToastXML(t *testing.T) {
	long := strings.Repeat("é", 2000)
	tests := []struct {
		name string
		id   string
		n    Notification
		logo string
		want string
	}{
		{
			name: "plain",
			id:   "n1",
			n:    Notification{Title: "Hello"},
			want: `<toast launch="id=n1&amp;action=default"><visual><binding template="ToastGeneric"><text>Hello</text></binding></visual></toast>`,
		},
		{
			name: "everything",
			id:   "mail 7",
			n: Notification{
				Title:   `<b>"Tom" & 'Jerry'</b>`,
				Body:    "line 1\nline 2",
				Actions: []Action{{ID: DefaultAction, Label: "Open"}, {ID: "reply", Label: "Reply"}, {ID: "x&y=z", Label: ""}},
				Urgency: Critical,
				Silent:  true,
			},
			logo: fileURI(`C:\Users\a b\pic.png`),
			want: `<toast launch="id=mail+7&amp;action=default" duration="long"><visual><binding template="ToastGeneric">` +
				`<text>&lt;b&gt;&#34;Tom&#34; &amp; &#39;Jerry&#39;&lt;/b&gt;</text><text>line 1&#xA;line 2</text>` +
				`<image placement="appLogoOverride" src="file:///C:/Users/a%20b/pic.png"/></binding></visual>` +
				`<actions><action content="Reply" arguments="id=mail+7&amp;action=reply" activationType="foreground"/>` +
				`<action content="x&amp;y=z" arguments="id=mail+7&amp;action=x%26y%3Dz" activationType="foreground"/></actions>` +
				`<audio silent="true"/></toast>`,
		},
		{
			name: "low",
			id:   "n2",
			n:    Notification{Title: "t", Urgency: Low, Timeout: -1},
			want: `<toast launch="id=n2&amp;action=default" duration="long"><visual><binding template="ToastGeneric"><text>t</text></binding></visual><audio silent="true"/></toast>`,
		},
		{
			name: "long",
			id:   "n3",
			n:    Notification{Title: long, Body: long, Timeout: time.Second},
		},
		{
			name: "injection",
			id:   `"/><action arguments="x`,
			n: Notification{
				Title:   `</text></binding></visual><actions><action activationType="protocol" arguments="https://example.com"/></actions><visual><binding><text>`,
				Body:    "\x00\x01\uFFFE bad \xff",
				Actions: []Action{{ID: `" activationType="protocol`, Label: `"/><action content="x`}},
			},
			logo: `file:///C:/x"/><image src="y`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toastXML(tt.id, &tt.n, tt.logo)
			if tt.want != "" && got != tt.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
			checkToast(t, got, tt.id, &tt.n, tt.logo)
		})
	}
}

func TestToastActions(t *testing.T) {
	var in []Action
	for _, id := range []string{"a", DefaultAction, "b", "c", "d", "e", "f", "g"} {
		in = append(in, Action{ID: id, Label: strings.Repeat("x", 100)})
	}
	got := toastActions(in)
	if len(got) != toastMaxActions {
		t.Fatal(len(got))
	}
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		if got[i].ID != id || utf16Len(got[i].Label) != toastMaxLabel {
			t.Fatalf("%d: %+v", i, got[i])
		}
	}
	if toastActions([]Action{{ID: DefaultAction}}) != nil {
		t.Fatal("default action shown as a button")
	}
}

func TestToastArgs(t *testing.T) {
	for _, c := range [][2]string{{"n1", "default"}, {"a&b=c d", "é/%+"}, {"", ""}} {
		id, act, ok := parseToastArgs(toastArgs(c[0], c[1]))
		if !ok || id != c[0] || act != c[1] {
			t.Fatalf("%q: %q %q %v", c, id, act, ok)
		}
	}
	for _, s := range []string{"", "id=a", "action=b", "id=a&action=b&x=c", "id=a&id=b&action=c", "id=%zz&action=b", "https://example.com"} {
		if _, _, ok := parseToastArgs(s); ok {
			t.Fatalf("%q parsed", s)
		}
	}
}

func TestToastTag(t *testing.T) {
	if toastTag("n1") != "n1" {
		t.Fatal(toastTag("n1"))
	}
	id64 := strings.Repeat("é", 64)
	if toastTag(id64) != id64 {
		t.Fatal("64 units hashed")
	}
	h := toastTag(id64 + "x")
	if len(h) != 64 || h == toastTag(id64+"y") || h != toastTag(id64+"x") {
		t.Fatal(h)
	}
	if toastTag(strings.Repeat("😀", 33)) == strings.Repeat("😀", 33) {
		t.Fatal("66 units kept")
	}
}

func TestToastLogo(t *testing.T) {
	for name, want := range map[string][2]bool{ // toastLogo, registryIcon
		`C:\a\b.PNG`: {true, true}, `c:/a/b.jpg`: {true, false}, `D:\b.jpeg`: {true, false}, `C:\b.gif`: {true, false},
		`C:\a\b.ico`: {false, true}, `C:\a\b.svg`: {false, false}, `C:\a\b`: {false, false},
		`\\host\share\b.png`: {false, false}, `\\?\C:\b.png`: {false, false}, `\\.\C:\b.png`: {false, false},
		`//host/share/b.png`: {false, false}, `/tmp/b.png`: {false, false}, `C:b.png`: {false, false},
		`1:\b.png`: {false, false}, "mail-unread": {false, false}, "pic.png": {false, false}, "": {false, false},
	} {
		if toastLogo(name) != want[0] || registryIcon(name) != want[1] {
			t.Errorf("%q: %v %v", name, toastLogo(name), registryIcon(name))
		}
	}
}

func TestFileURI(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\a b\x.png`:   "file:///C:/Users/a%20b/x.png",
		`C:\a\#1%.png`:         "file:///C:/a/%231%25.png",
		`/tmp/x.png`:           "file:///tmp/x.png",
		`\\server\share\x.png`: "file://server/share/x.png",
	} {
		if got := fileURI(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestCutUTF16(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"hello", 3, "hel"},
		{"hello", 10, "hello"},
		{"a😀b", 2, "a"},
		{"a😀b", 3, "a😀"},
		{"a\xffb", 2, "a\xff"},
		{"", 0, ""},
	} {
		if got := cutUTF16(c.in, c.max); got != c.want {
			t.Errorf("%q %d: %q", c.in, c.max, got)
		}
	}
}

// TestToastHandlerIIDs checks the delegate and reference IIDs the WinRT
// backend computes against the ones Windows' headers give.
func TestToastHandlerIIDs(t *testing.T) {
	for sig, want := range map[string]string{
		sigActivatedHandler:  "{ab54de2d-97d9-5528-b6ad-105afe156530}",
		sigDismissedHandler:  "{61c2402f-0ed0-5a18-ab69-59f4aa99a368}",
		sigReferenceDateTime: "{5541d8a7-497c-5aa4-86fc-7713adbf2a2c}",
	} {
		if got := wincom.FormatGUID(wincom.ParameterizedIID(sig)); got != want {
			t.Errorf("%s: %s, want %s", sig, got, want)
		}
	}
}

func FuzzToastXML(f *testing.F) {
	f.Add("n1", "title", "body", "open", "Open", "C:/x.png", uint8(0), true)
	f.Add(`"><x`, "</text>", "\x00\xff", `" a="b`, "<action/>", `"/>`, uint8(2), false)
	f.Fuzz(func(t *testing.T, id, title, body, actID, actLabel, logo string, urgency uint8, silent bool) {
		n := Notification{
			Title:   title,
			Body:    body,
			Actions: []Action{{ID: actID, Label: actLabel}, {ID: "b", Label: actLabel}},
			Urgency: Urgency(urgency % 3),
			Silent:  silent,
		}
		checkToast(t, toastXML(id, &n, logo), id, &n, logo)
	})
}

func TestToastPicture(t *testing.T) {
	small := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	if toastPicture(small) != image.Image(small) {
		t.Fatal("small image changed")
	}
	big := image.NewNRGBA(image.Rect(0, 0, 1000, 500))
	for i := range big.Pix {
		big.Pix[i] = [4]byte{200, 100, 50, 255}[i%4]
	}
	got := toastPicture(big)
	if got.Bounds() != image.Rect(0, 0, toastPictureSize, toastPictureSize) {
		t.Fatal(got.Bounds())
	}
	// Fitted and centred: the middle row is the colour, the top row clear.
	if c := color.NRGBAModel.Convert(got.At(128, 128)).(color.NRGBA); c != (color.NRGBA{200, 100, 50, 255}) {
		t.Fatal(c)
	}
	if c := color.NRGBAModel.Convert(got.At(128, 0)).(color.NRGBA); c.A != 0 {
		t.Fatal(c)
	}
}

func TestValidAppID(t *testing.T) {
	for id, want := range map[string]bool{
		"org.example.App": true, "qa2sys": true, "a-b_c.1": true, strings.Repeat("a", 128): true,
		"": false, ".": false, "..": false, strings.Repeat("a", 129): false, `a\b`: false,
		"a b": false, "a/b": false, "a\x00b": false, "é": false, "*": false,
	} {
		if validAppID(id) != want {
			t.Errorf("%q: %v", id, !want)
		}
	}
}
