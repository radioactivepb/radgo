package subtitle

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

const ttmlHead = `<?xml version="1.0" encoding="UTF-8"?>
<!-- made for a test --><tt:tt xmlns:tt="http://www.w3.org/ns/ttml" xmlns:tts="http://www.w3.org/ns/ttml#styling" xmlns:ttp="http://www.w3.org/ns/ttml#parameter" xmlns:ttm="http://www.w3.org/ns/ttml#metadata" xml:lang="en" `

// say writes cues short: times in seconds, text with its runs, and the place.
func say(cs []Cue) string {
	var b strings.Builder
	for _, c := range cs {
		end := fmt.Sprint(c.End.Seconds())
		if c.End == math.MaxInt64 {
			end = "on"
		}
		fmt.Fprintf(&b, "%v-%s %q %d", c.Start.Seconds(), end, c.Text, c.Align)
		if c.Position != nil {
			fmt.Fprintf(&b, "@%.3g,%.3g", c.Position.X, c.Position.Y)
		}
		for _, r := range c.Runs {
			if r.Style == (Style{}) {
				continue
			}
			fmt.Fprintf(&b, " [%q", r.Text)
			for _, x := range []struct {
				on bool
				s  string
			}{{r.Bold, "b"}, {r.Italic, "i"}, {r.Underline, "u"}, {r.Strike, "s"}} {
				if x.on {
					b.WriteString(" " + x.s)
				}
			}
			for i, c := range []struct{ R, G, B, A uint8 }{{r.Color.R, r.Color.G, r.Color.B, r.Color.A}, {r.Back.R, r.Back.G, r.Back.B, r.Back.A}, {r.Outline.R, r.Outline.G, r.Outline.B, r.Outline.A}} {
				if c.R|c.G|c.B|c.A != 0 {
					fmt.Fprintf(&b, " %s%02x%02x%02x%02x", []string{"", "back:", "line:"}[i], c.R, c.G, c.B, c.A)
				}
			}
			if r.Font != "" {
				b.WriteString(" " + r.Font)
			}
			if r.Size != 0 {
				fmt.Fprintf(&b, " %.3g", r.Size)
			}
			b.WriteString("]")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestTTML(t *testing.T) {
	for _, c := range []struct{ name, attrs, head, body, want string }{
		{"plain", ``, ``, `<tt:body><tt:div><tt:p begin="00:00:01.500" end="00:00:02">One
			two<tt:br/>  three </tt:p><tt:p begin="3s" dur="500ms">&lt;4&gt;</tt:p></tt:div></tt:body>`,
			`1.5-2 "One two\nthree" 2
3-3.5 "<4>" 2
`},
		{"units", `ttp:frameRate="24" ttp:frameRateMultiplier="1000 1001" ttp:tickRate="1000"`, ``,
			`<tt:body><tt:p begin="00:00:10:12" end="11.5s">f</tt:p><tt:p begin="0.5m" end="0.01h">m</tt:p><tt:p begin="40000t" end="1001f">t</tt:p></tt:body>`,
			`10.5005-11.5 "f" 2
30-36 "m" 2
40-41.750041667 "t" 2
`},
		{"ticks of frames", `ttp:frameRate="25"`, ``, `<tt:body><tt:p begin="50t" end="75f">a</tt:p></tt:body>`, "2-3 \"a\" 2\n"},
		{"within", ``, ``, `<tt:body begin="10s" end="20s"><tt:div begin="1s"><tt:p begin="1s" end="100s">a<tt:span begin="1s" dur="2s"> b</tt:span></tt:p></tt:div>
			<tt:div timeContainer="seq"><tt:p dur="1s">x</tt:p><tt:p begin="1s" dur="1s">y</tt:p><tt:p>never</tt:p></tt:div></tt:body>`,
			`10-11 "x" 2
12-13 "a\ny" 2
13-15 "a b" 2
15-20 "a" 2
`},
		{"styles", `ttp:cellResolution="40 20"`, `<tt:styling><tt:style xml:id="b" style="c" tts:fontWeight="bold"/><tt:style xml:id="c" style="b" tts:color="#ff0000"/>
			<tt:style xml:id="d" style="b" tts:color="rgba(0,0,255,128)" tts:backgroundColor="black" tts:fontFamily="proportionalSansSerif" tts:fontSize="100%"/></tt:styling>`,
			`<tt:body tts:textDecoration="underline"><tt:p begin="1s" end="2s" style="d">a<tt:span tts:color="lime" tts:fontStyle="italic" tts:textDecoration="lineThrough" tts:backgroundColor="transparent" tts:fontFamily="'Arial', serif" tts:fontSize="150%" tts:textOutline="red 1px">b</tt:span></tt:p></tt:body>`,
			`1-2 "ab" 2 ["a" b u 0000ff80 back:000000ff] ["b" b i s 00ff00ff line:ff0000ff Arial 0.09]
`},
		{"regions", `tts:extent="1000px 500px"`, `<tt:styling><tt:style xml:id="r" tts:displayAlign="after" tts:textAlign="center"/></tt:styling>
			<tt:layout><tt:region xml:id="low" style="r" tts:origin="10% 80%" tts:extent="80% 15%"/>
			<tt:region xml:id="high"><tt:style tts:origin="100px 50px"/><tt:style tts:extent="50% 20%"/><tt:style tts:color="yellow"/><tt:style tts:fontSize="2c"/></tt:region>
			<tt:region xml:id="mid" tts:extent="40% 10%" tts:position="right 50%" tts:displayAlign="center" tts:textAlign="end"/>
			<tt:region xml:id="late" begin="5s" end="6s" tts:displayAlign="before" tts:textAlign="center"/>
			<tt:region xml:id="none" tts:display="none"/></tt:layout>`,
			`<tt:body><tt:div region="low"><tt:p begin="1s" end="3s">a</tt:p><tt:p begin="2s" end="4s">b</tt:p></tt:div>
			<tt:p region="high" begin="1s" end="2s">c</tt:p><tt:p region="mid" begin="1s" end="2s" >d</tt:p><tt:p region="late">e</tt:p><tt:p region="none" begin="1s">f</tt:p></tt:body>`,
			`1-2 "a" 2@0.5,0.95
1-2 "c" 7@0.1,0.1 ["c" ffff00ff 0.16]
1-2 "d" 6@1,0.5
2-3 "a\nb" 2@0.5,0.95
3-4 "b" 2@0.5,0.95
5-6 "e" 8
`},
		{"hidden", ``, `<ttm:title>A  film</ttm:title>`, `<tt:body><tt:metadata><tt:p>no</tt:p></tt:metadata><tt:p begin="1s" end="2s" xml:space="preserve">a  b<tt:span tts:ruby="container"><tt:span tts:ruby="base">c</tt:span><tt:span tts:ruby="text">R</tt:span></tt:span><tt:span tts:visibility="hidden">d</tt:span><ttm:desc>e</ttm:desc></tt:p></tt:body>`,
			"1-2 \"a  bc\" 2\n"},
		{"blanks", ``, ``, `<tt:body><tt:p begin="1s" end="2s"> <tt:span tts:fontStyle="italic"> a </tt:span> b <tt:br/> c</tt:p><tt:p begin="2s" end="3s"> x <tt:br/> y </tt:p><tt:p begin="3s" end="4s">  </tt:p></tt:body>`,
			`1-2 "a b\nc" 2 ["a " i]
2-3 "x\ny" 2
`},
		{"no end", ``, ``, `<tt:body><tt:p begin="1s">a</tt:p><tt:p begin="9s" end="8s">b</tt:p><tt:p begin="oh" end="0.5s">c</tt:p></tt:body>`, `0-0.5 "c" 2
1-on "a" 2
`},
	} {
		doc := ttmlHead + c.attrs + `><tt:head>` + c.head + `</tt:head>` + c.body + `</tt:tt>`
		s, err := Parse(strings.NewReader(doc))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := say(s.Cues); got != c.want || s.Format != TTML {
			t.Errorf("%s (%v):\n%s\nwant\n%s", c.name, s.Format, got, c.want)
		}
		if c.name == "hidden" && s.Title != "A film" {
			t.Errorf("Title %q", s.Title)
		}
	}
}

func TestTTMLErrors(t *testing.T) {
	deep := strings.Repeat("<div>", 100) + strings.Repeat("</div>", 100)
	refs := `<head><styling>`
	for i := range 9000 {
		refs += fmt.Sprintf(`<style id="s%d" style="s%d s%d" color="red"/>`, i, i+1, i+2)
	}
	refs += `</styling></head><body>` + strings.Repeat(`<p style="s0 s1 s2" end="1s">a</p>`, 10000) + `</body>`
	// A hundred long texts that stay while another one changes.
	var stay strings.Builder
	stay.WriteString(`<body>` + strings.Repeat(`<p>`+strings.Repeat("x", 100<<10)+`</p>`, 100))
	for i := range 1000 {
		fmt.Fprintf(&stay, `<p begin="%ds" end="%ds">a</p>`, i, i+1)
	}
	stay.WriteString(`</body>`)
	many := `<body>` + strings.Repeat(`<p end="1s">a</p>`, 100_000) + `</body>`
	for _, c := range []struct {
		name, doc string
		want      error
	}{
		{"cut off", `<tt><body><p>a</p>`, ErrFormat}, {"crossed", `<tt><body></p></body></tt>`, ErrFormat}, {"no XML", `<tt><body a=></body></tt>`, ErrFormat},
		{"deep", `<tt>` + deep + `</tt>`, ErrTooLarge}, {"refs", `<tt>` + refs + `</tt>`, nil}, {"stay", `<tt>` + stay.String() + `</tt>`, ErrTooLarge}, {"many", `<tt>` + many + `</tt>`, nil},
		{"entity", `<!DOCTYPE tt [<!ENTITY a "b">]><tt><body><p end="1s">&a;</p></body></tt>`, ErrFormat},
		{"html", `<html><body>no</body></html>`, ErrFormat},
	} {
		began := time.Now()
		if _, err := Parse(strings.NewReader(c.doc)); !errors.Is(err, c.want) || c.want == nil && err != nil {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if d := time.Since(began); d > 5*time.Second {
			t.Errorf("%s: %v", c.name, d)
		}
	}
}

func TestTTMLTrack(t *testing.T) {
	d, err := NewDecoder(media.Track{Codec: media.CodecTTML, Kind: media.KindSubtitle, Timescale: 1000})
	if err != nil {
		t.Fatal(err)
	}
	doc := ttmlHead + `><tt:body><tt:p begin="9s" end="12s">a</tt:p><tt:p begin="13s" end="21s">b</tt:p><tt:p begin="30s" end="31s">c</tt:p></tt:body></tt:tt>`
	got, err := d.Decode(media.Packet{PTS: 10000, Duration: 10000, Data: []byte(doc)})
	if want := "10-12 \"a\" 2\n13-20 \"b\" 2\n"; err != nil || say(got) != want {
		t.Errorf("%v\n%s\nwant\n%s", err, say(got), want)
	}
	if got, err := d.Decode(media.Packet{PTS: 0, Data: []byte("\n\x00")}); err != nil || got != nil {
		t.Errorf("an empty packet: %v %v", got, err)
	}
}

func FuzzTTML(f *testing.F) {
	f.Add(ttmlHead + `tts:extent="100px 50px"><tt:head><tt:styling><tt:style xml:id="a" tts:color="red"/></tt:styling><tt:layout><tt:region xml:id="r" tts:origin="1% 2%" tts:extent="10px 3c"/></tt:layout></tt:head><tt:body timeContainer="seq"><tt:div><tt:p begin="1s" region="r" style="a">a<tt:br/><tt:span end="00:00:03:04">b </tt:span></tt:p></tt:div></tt:body></tt:tt>`)
	f.Add(`<tt frameRate="25" tickRate="10"><body><p begin="5t" dur="9f">x</p></body></tt>`)
	f.Fuzz(func(t *testing.T, s string) {
		if !ttmlRoot(s) {
			s = "<tt>" + s + "</tt>"
		}
		p := &parser{maxCues: 1000, runsLeft: maxRuns}
		if _, err := p.ttml(s); err != nil {
			return
		}
		for _, c := range p.cues {
			all := ""
			for _, r := range c.Runs {
				all += r.Text
			}
			if c.Start < 0 || c.End <= c.Start || c.Text == "" || c.Runs != nil && all != c.Text || c.Align < 1 || c.Align > 9 {
				t.Fatalf("%+v", c)
			}
			if p := c.Position; p != nil && !(p.X >= 0 && p.X <= 1 && p.Y >= 0 && p.Y <= 1) {
				t.Fatalf("%+v", *p)
			}
		}
	})
}

// What a stranger can write costs about as much as it is long.
func TestTTMLHostile(t *testing.T) {
	doc := func(head, body string) string {
		return `<tt xml:space="preserve"><head>` + head + `</head><body><div>` + body + `</div></body></tt>`
	}
	blanks := strings.Repeat(" ", 1<<20)
	many := strings.Repeat("a ", 499)
	for name, d := range map[string]string{
		"blanks":        doc("", `<p>a`+blanks+"\nb</p>"),
		"styled blanks": doc("", `<p color="red">a`+blanks+"\nb</p>"),
		"styles": doc(`<style id="s" fontFamily="`+strings.Repeat(",", 1000)+`" textOutline="`+many+`" textDecoration="`+many+`"/>`,
			`<p style="s">`+strings.Repeat("a<br/>", 200000)+`</p>`),
	} {
		began := time.Now()
		s, err := Parse(strings.NewReader(d))
		if err != nil || len(s.Cues) != 1 || !strings.HasPrefix(s.Cues[0].Text, "a\n") {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(began); d > 5*time.Second { // it is a part of one, without the race detector
			t.Errorf("%s: %v", name, d)
		}
	}
	s, err := Parse(strings.NewReader(`<tt cellResolution="1e-320 1e-320"><head><layout><region xml:id="r" origin="1c 1c" position="50% 50%"/>
		<region xml:id="q" position="1e300% 50%" extent="1e300% 1%"/></layout></head><body><div><p region="r">a</p><p region="q">b</p></div></body></tt>`))
	if err != nil || len(s.Cues) != 2 {
		t.Fatal(s, err)
	}
	for _, c := range s.Cues {
		if p := c.Position; p != nil && !(p.X >= 0 && p.X <= 1 && p.Y >= 0 && p.Y <= 1) {
			t.Errorf("a cue at %v", *p)
		}
	}
}

func TestTrimLines(t *testing.T) {
	c := Cue{Text: " a  \n  \nb ", Runs: []Run{{Text: " a "}, {Text: " "}, {Text: "\n "}, {Text: " \nb "}}}
	plain := Cue{Text: c.Text}
	trimLines(&c)
	trimLines(&plain)
	if want := " a\n\nb "; c.Text != want || plain.Text != want || len(c.Runs) != 3 || c.Runs[1].Text != "\n" {
		t.Errorf("%q, %q, %+v", c.Text, plain.Text, c.Runs)
	}
}
