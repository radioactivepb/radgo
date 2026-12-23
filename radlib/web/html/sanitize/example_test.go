package sanitize_test

import (
	"fmt"
	"net/url"

	"git.radon.win/radon/radgo/radlib/web/html"
	"git.radon.win/radon/radgo/radlib/web/html/sanitize"
)

func Example() {
	untrusted := `<p onclick="steal()">Hi <b>there</b>!<script>alert(1)</script></p>` +
		`<a href="javascript:alert(1)">bad</a> <a href="https://example.com/">good</a>`
	clean, err := sanitize.Basic().Sanitize(untrusted)
	if err != nil {
		panic(err)
	}
	fmt.Println(clean)
	// Output:
	// <p>Hi <b>there</b>!</p><a>bad</a> <a href="https://example.com/" rel="noopener noreferrer nofollow">good</a>
}

// Feed content: relative links and images are made absolute against the
// feed item's URL.
func ExamplePolicy_baseURL() {
	p := sanitize.UGC()
	p.BaseURL, _ = url.Parse("https://podcast.example/episodes/42/")
	clean, _ := p.Sanitize(`<img src="cover.jpg" alt="Cover"><a href="../41/">Previous</a>`)
	fmt.Println(clean)
	// Output:
	// <img src="https://podcast.example/episodes/42/cover.jpg" alt="Cover"><a href="https://podcast.example/episodes/41/" rel="noopener noreferrer nofollow ugc">Previous</a>
}

func ExamplePlainText() {
	nodes := html.ParseFragment(`<p>Show notes</p><ul><li>Intro</li><li>Interview</li></ul><p>Thanks<br>for listening</p>`, nil)
	fmt.Println(sanitize.PlainText(nodes...))
	// Output:
	// Show notes
	//
	// - Intro
	// - Interview
	//
	// Thanks
	// for listening
}
