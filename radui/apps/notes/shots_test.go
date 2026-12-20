package main

import (
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/text/spell"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// shotNote is the note shown in the README screenshots.
const shotNote = `# Trip to Lisbon

Four days in **Lisbon** in May. Flights are booked; the rest is *loose*. 🌞

## To do

- [x] Book flights
- [x] Find a place in Alfama
- [ ] Reserve a table at the fado house
- [ ] Buy a travel adaptor

## Budget

| Item | Cost |
|------|-----:|
| Flights | €240 |
| Flat, 4 nights | €360 |
| Food | €200 |

## Packing script

` + "```go" + `
for _, item := range []string{"passport", "charger", "sunscreen"} {
	fmt.Println("[ ]", item)
}
` + "```" + `

> Tram 28 gets crowded after ten; walk up to the castel early.

See [the city guide](https://www.visitlisboa.com) and [my ideas](Ideas.md).
`

// TestReadmeShots draws the screenshots in README.md. It runs only
// with RADUI_SNAP set: RADUI_SNAP=docs go test -run ReadmeShots (in apps/notes).
func TestReadmeShots(t *testing.T) {
	if os.Getenv("RADUI_SNAP") == "" {
		t.Skip("RADUI_SNAP not set")
	}
	files := map[string]string{
		"Trip to Lisbon.md":          shotNote,
		"Ideas.md":                   "# Ideas\n\n- A notes app in pure Go\n- Learn to make bread\n",
		"Recipes/Pasta.md":           "# Pasta\n\nGarlic, olive oil, chilli and parsley.\n",
		"Recipes/Bread.md":           "# Bread\n\n500 g flour, 350 g water, 10 g salt, 2 g yeast.\n",
		"Work/Roadmap.md":            "# Roadmap\n\n- Widgets\n- Notes app\n- GPU renderer\n",
		"Work/Meeting 2026-12-08.md": "# Meeting\n\nTalked about the Lisbon offsite.\n",
	}
	a, _ := newTestApp(t, files)
	h := a.root.Host().(*host)
	h.fb = gfx.NewSurface(1200, 760)

	// A dictionary of every word in the notes but one typo, so the
	// screenshot shows a single spelling mark.
	words := map[string]bool{}
	d0, err := spell.Load([]byte("SET UTF-8\n"), []byte("1\nx\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range files {
		d0.Words(text, func(w string, _ int) bool {
			if w != "castel" {
				words[w] = true
			}
			return true
		})
	}
	var dic strings.Builder
	dic.WriteString("1\n")
	for w := range words {
		dic.WriteString(w + "\n")
	}
	d, err := spell.Load([]byte("SET UTF-8\n"), []byte(dic.String()))
	if err != nil {
		t.Fatal(err)
	}
	a.setDictionary(d, "")

	a.open("Trip to Lisbon.md")
	a.open("Ideas.md")
	a.open("Trip to Lisbon.md")
	snap(t, a, "notes-light")

	a.set.Theme = "dark"
	a.applySettings()
	snap(t, a, "notes-dark")

	a.set.Theme = "light"
	a.applySettings()
	a.search.SetText("lisbon")
	a.runSearch("lisbon")
	snap(t, a, "notes-search")
}
