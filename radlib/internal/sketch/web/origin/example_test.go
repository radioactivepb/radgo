package origin_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/internal/sketch/web/origin"
	"git.radon.win/radon/radgo/radlib/net/url"
)

func ExampleResolver_FromURL() {
	var r origin.Resolver // file: URLs opaque, no blob store
	for _, s := range []string{
		"https://user:pw@EXAMPLE.com:443/path?q#f",
		"http://例え.jp:8080/",
		"data:text/html,hi",
		"blob:https://example.com/0b6c", // no store entry: never trusted
	} {
		u, _ := url.Parse(s)
		o := r.FromURL(u)
		fmt.Println(o, o.IsOpaque())
	}
	// Output:
	// https://example.com false
	// http://xn--r8jz45g.jp:8080 false
	// null true
	// null true
}

func ExampleOrigin_SameSite() {
	parse := func(s string) origin.Origin {
		u, _ := url.Parse(s)
		return origin.Resolver{}.FromURL(u)
	}
	a := parse("https://a.example.co.uk")
	fmt.Println(a.SameSite(parse("https://b.example.co.uk:8443")))
	fmt.Println(a.SameSite(parse("http://a.example.co.uk"))) // schemeful
	fmt.Println(parse("https://foo.github.io").SameSite(parse("https://bar.github.io")))
	fmt.Println(a.Site())
	// Output:
	// true
	// false
	// false
	// https://example.co.uk
}

func ExampleFromHeader() {
	expected, _ := origin.NewTuple("https", "app.example", 443)
	for _, h := range []string{"https://app.example", "https://app.example/", "null"} {
		o, ok := origin.FromHeader(h)
		fmt.Printf("%q ok=%v same=%v\n", h, ok, ok && o.SameOrigin(expected))
	}
	// Output:
	// "https://app.example" ok=true same=true
	// "https://app.example/" ok=false same=false
	// "null" ok=true same=false
}

func ExampleOrigin_MarshalBinary() {
	parent, _ := origin.NewTuple("https", "a.example", -1)
	sandboxed := origin.ForSandbox(parent, origin.SandboxOrigin)

	b, _ := sandboxed.MarshalBinary() // to another process
	var got origin.Origin
	if err := got.UnmarshalBinary(b); err != nil {
		panic(err)
	}
	fmt.Println(got, got.SameOrigin(sandboxed), got.Precursor())
	fmt.Println(got.SameOrigin(origin.ForSandbox(parent, origin.SandboxOrigin)))
	// Output:
	// null true https://a.example
	// false
}

func ExampleRelateChain() {
	o := func(s string) origin.Origin {
		u, _ := url.Parse(s)
		return origin.Resolver{}.FromURL(u)
	}
	initiator := o("https://a.example")
	fmt.Println(origin.RelateChain(initiator, false, []origin.Origin{o("https://a.example/x")}))
	fmt.Println(origin.RelateChain(initiator, false, []origin.Origin{o("https://a.example"), o("https://cdn.a.example")}))
	fmt.Println(origin.RelateChain(initiator, false, []origin.Origin{o("https://b.example"), o("https://a.example")}))
	fmt.Println(origin.RelateChain(initiator, true, []origin.Origin{o("https://b.example")}))
	fmt.Printf("%q\n", origin.Relation(0))
	// Output:
	// same-origin
	// same-site
	// cross-site
	// none
	// ""
}

// The package doc's quick start: resolve two URLs, then compare and key them.
func Example() {
	var r origin.Resolver // file: URLs opaque, no blob store
	page, _ := url.Parse("https://shop.example.com/cart")
	img, _ := url.Parse("https://cdn.example.com/a.png")
	a, b := r.FromURL(page), r.FromURL(img)

	fmt.Println(a.SameOrigin(b))      // hosts differ
	fmt.Println(a.SameSite(b))        // both https://example.com
	fmt.Println(a.Site().Serialize()) // a partition key
	fmt.Println(origin.Relate(a, b))  // Sec-Fetch-Site
	fmt.Println(a.Serialize())        // for headers only, never for decisions

	sandboxed := origin.ForSandbox(a, origin.SandboxOrigin)
	fmt.Println(sandboxed, sandboxed.SameOrigin(a), sandboxed.Precursor())
	// Output:
	// false
	// true
	// https://example.com
	// same-site
	// https://shop.example.com
	// null false https://shop.example.com
}
