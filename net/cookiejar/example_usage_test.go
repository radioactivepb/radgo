package cookiejar_test

import (
	"bytes"
	"fmt"
	"net/url"

	"git.radon.win/radon/radlib-go/v2/net/cookiejar"
)

// Save writes the jar to a writer and Load restores it, so cookies can
// survive a restart of the program. Only persistent cookies (those with
// Max-Age or Expires) are saved; session cookies are not.
func ExampleJar_Save() {
	jar := cookiejar.New(nil)
	u, _ := url.Parse("https://example.com/")
	jar.SetCookieHeaders(u, []string{"lang=en; Path=/; Max-Age=3600"}, cookiejar.Context{})

	var buf bytes.Buffer
	if err := jar.Save(&buf); err != nil {
		panic(err)
	}
	restored := cookiejar.New(nil)
	if err := restored.Load(&buf); err != nil {
		panic(err)
	}
	fmt.Println(restored.CookieHeader(u, cookiejar.Context{}))
	// Output:
	// lang=en
}
