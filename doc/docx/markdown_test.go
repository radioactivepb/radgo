package docx

import (
	"bytes"
	"testing"
)

const mdSample = `# Title words

Some *emphasis*, **strong**, ` + "`code`" + `, ~~gone~~ and a [link](https://example.com/a_b).

- one
- two
  - nested
- [x] done
- [ ] todo

3. three
4. four

> quoted text

` + "```" + `
code block
  indented
` + "```" + `

| A | B |
| --- | --- |
| 1 | *2* |

Text with a note.[^n]

[^n]: The note.
`

const mdWant = `# Title words

Some *emphasis*, **strong**, ` + "`code`" + `, ~~gone~~ and a [link](https://example.com/a_b).

- one
- two
    - nested
- ☒ done
- ☐ todo

3. three
4. four

> quoted text

` + "```" + `
code block
  indented
` + "```" + `

| A | B |
| --- | --- |
| 1 | *2* |

Text with a note.[^1]

[^1]: The note.
`

func TestMarkdownRoundTrip(t *testing.T) {
	d := FromMarkdown([]byte(mdSample), nil)
	if got := d.Markdown(nil); got != mdWant {
		t.Errorf("FromMarkdown→Markdown:\n%s\nwant:\n%s", got, mdWant)
	}
	data := writeDoc(t, d)
	d2, err := Read(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d2.Markdown(nil); got != mdWant {
		t.Errorf("after Write/Read:\n%s\nwant:\n%s", got, mdWant)
	}
}

func TestMarkdownImage(t *testing.T) {
	png := testPNG(t)
	d := FromMarkdown([]byte("![alt text](pic.png)\n"), func(dest string) ([]byte, string, float64, float64, error) {
		if dest != "pic.png" {
			t.Errorf("dest %q", dest)
		}
		return png, "image/png", 0, 0, nil
	})
	img := d.Blocks[0].(*Paragraph).Runs[0].Image
	if img == nil || img.AltText != "alt text" {
		t.Fatalf("image: %+v", d.Blocks[0])
	}
	got := d.Markdown(func(*Image) string { return "img/1.png" })
	if got != "![alt text](img/1.png)\n" {
		t.Errorf("markdown: %q", got)
	}
	// Without a loader, images become their alt text.
	d = FromMarkdown([]byte("![alt text](pic.png)\n"), nil)
	if got := d.Markdown(nil); got != "alt text\n" {
		t.Errorf("no loader: %q", got)
	}
}

func TestMarkdownEscape(t *testing.T) {
	d := &Document{}
	d.Add(Para(Text("1. not a list *nor* [a link] # x_y")), Para(Text("# not heading")))
	got := d.Markdown(nil)
	d2 := FromMarkdown([]byte(got), nil)
	if a, b := d2.Text(), d.Text(); a != b {
		t.Errorf("escape round trip: %q → %q → %q", b, got, a)
	}
}
