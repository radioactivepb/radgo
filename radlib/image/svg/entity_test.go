package svg

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// doctypeForms are ways to write a DOCTYPE with an internal subset that
// holds the declarations %s.
var doctypeForms = map[string]string{
	"plain":              `<!DOCTYPE svg [%s]>`,
	"space at the end":   "<!DOCTYPE svg [%s] \n>",
	"comment before":     `<!-- <!DOCTYPE --><!DOCTYPE svg [%s]>`,
	"]> in a comment":    `<!DOCTYPE svg [<!-- ]> -->%s]>`,
	"]> in a value":      `<!DOCTYPE svg [<!ENTITY z "]>">%s]>`,
	"[ and > in an id":   `<!DOCTYPE svg SYSTEM "a>b[c" [%s]>`,
	"> in the public id": `<!DOCTYPE svg PUBLIC ">" "]>" [%s] >`,
}

func TestEntityLimitDoctypeForms(t *testing.T) {
	ent := `<!ENTITY a "` + strings.Repeat("A", 16<<10) + `">`
	for name, form := range doctypeForms {
		doc := fmt.Sprintf(form, ent) + `<svg xmlns="http://www.w3.org/2000/svg"><text>` +
			strings.Repeat("&a;", 1100) + `</text></svg>`
		if _, err := parseXML(strings.NewReader(doc)); !errors.Is(err, ErrEntityExpansion) {
			t.Errorf("%s: err = %v, want ErrEntityExpansion", name, err)
		}
		// In attribute values too.
		doc = fmt.Sprintf(form, ent) + `<svg xmlns="http://www.w3.org/2000/svg" id="` +
			strings.Repeat("&a;", 1100) + `"/>`
		if _, err := parseXML(strings.NewReader(doc)); !errors.Is(err, ErrEntityExpansion) {
			t.Errorf("%s, attribute: err = %v, want ErrEntityExpansion", name, err)
		}
	}
}

// Every form of DOCTYPE has its entities expanded, markup in them included.
func TestEntityDoctypeForms(t *testing.T) {
	for name, form := range doctypeForms {
		doc := fmt.Sprintf(form, `<!ENTITY n "x&m;"><!ENTITY m 'yz'><!ENTITY r "<rect id='q'/>">`) +
			`<svg xmlns="http://www.w3.org/2000/svg" id="&n;">&r;<text>&n;&nbsp;&none;</text></svg>`
		root, err := parseXML(strings.NewReader(doc))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(root.children) != 2 || root.ID() != "xyz" || root.children[0].ID() != "q" ||
			root.TextContent() != "xyz\u00a0&none;" {
			t.Errorf("%s: id %q, %d children, text %q", name, root.ID(), len(root.children), root.TextContent())
		}
	}
}
