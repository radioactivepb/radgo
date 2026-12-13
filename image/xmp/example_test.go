package xmp_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/image/xmp"
)

const packet = `<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/"
    xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmp:Rating="4">
   <dc:title><rdf:Alt><rdf:li xml:lang="x-default">Harbor at dusk</rdf:li></rdf:Alt></dc:title>
   <dc:subject><rdf:Bag><rdf:li>harbor</rdf:li><rdf:li>boats</rdf:li></rdf:Bag></dc:subject>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>`

func ExampleParse() {
	p, err := xmp.Parse([]byte(packet))
	if err != nil {
		panic(err)
	}
	fmt.Println(p.Text(xmp.NsDC, "title"))
	fmt.Println(p.Strings(xmp.NsDC, "subject"))
	fmt.Println(p.Text(xmp.NsXMP, "Rating"))
	// Output:
	// Harbor at dusk
	// [harbor boats]
	// 4
}

func ExamplePacket_Marshal() {
	p, _ := xmp.Parse([]byte(packet))
	p.Set(xmp.NsDC, "subject", xmp.ArrayValue(xmp.Bag, "harbor", "boats", "sunset"))
	p.Set(xmp.NsDC, "creator", xmp.ArrayValue(xmp.Seq, "Jane Doe"))
	p.Delete(xmp.NsXMP, "Rating")

	q, _ := xmp.Parse(p.Marshal())
	fmt.Println(q.Strings(xmp.NsDC, "subject"), q.Strings(xmp.NsDC, "creator"), q.Get(xmp.NsXMP, "Rating") == nil)
	// Output:
	// [harbor boats sunset] [Jane Doe] true
}
