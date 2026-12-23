package sysproxy_test

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"git.radon.win/radon/radgo/radlib/net/sysproxy"
)

// An HTTP client that goes through the desktop's proxy.
func Example() {
	r := sysproxy.New(context.Background(), nil)
	defer r.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: r.Proxy}}
	resp, err := client.Get("https://example.com/")
	if err != nil {
		fmt.Println(err)
		return
	}
	resp.Body.Close()
}

// Telling the user that the desktop's proxy settings name a PAC script
// this app cannot use.
func ExampleResolver_Status() {
	r := sysproxy.New(context.Background(), &sysproxy.Options{Timeout: 5 * time.Second})
	defer r.Close()
	if st := r.Status(); st.UnresolvedPAC {
		fmt.Printf("The system proxy uses an automatic configuration script (%s) that this app cannot read; connecting directly.\n", st.PACURL)
	}
}
