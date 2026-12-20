package xmp

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// Regression test for #269: each parsed top-level property did a linear Get
// over the earlier ones, so N distinct properties cost O(N^2) (100k took
// 37 s). At 1M the old code runs far past the default test timeout.
func TestParseManyDistinctProperties(t *testing.T) {
	n := 1_000_000
	if testutil.RaceEnabled || testing.Short() {
		n = 100_000
	}
	var b strings.Builder
	b.WriteString(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:a="urn:a"`)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, ` a:p%d="1"`, i)
	}
	b.WriteString(`/></rdf:RDF></x:xmpmeta>`)
	p, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Properties) != n {
		t.Fatalf("got %d properties, want %d", len(p.Properties), n)
	}
}

// A repeated property keeps its first position and takes the later value.
func TestParseRepeatedPropertyReplaces(t *testing.T) {
	const doc = `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description xmlns:a="urn:a" a:x="1" a:y="2"/>` +
		`<rdf:Description xmlns:a="urn:a" a:z="3" a:x="4"/></rdf:RDF>`
	p, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, pr := range p.Properties {
		got = append(got, pr.Name+"="+pr.Value.Text)
	}
	if s := strings.Join(got, ","); s != "x=4,y=2,z=3" {
		t.Fatalf("got %s", s)
	}
}
