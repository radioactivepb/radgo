package httpencoding_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/sketch/net/httpencoding"
	"git.radon.win/radon/radgo/radlib/net/httpcache"
)

// A client that decodes gzip, deflate, br and zstd above a cache that
// stores the encoded bodies. Compile-only: it needs the network.
func ExampleTransport() {
	client := &http.Client{Timeout: 30 * time.Second, Transport: &httpencoding.Transport{
		Base: &httpcache.Transport{
			Base: &http.Transport{DisableCompression: true},
		},
		Limits: httpencoding.Limits{MaxDecodedBytes: 64 << 20},
	}}
	// Stats survives the body wrapper http.Client adds for Timeout; a
	// type assertion on resp.Body to *httpencoding.Reader would not.
	var stats httpencoding.Stats
	req, err := http.NewRequestWithContext(httpencoding.WithStats(context.Background(), &stats), "GET", "https://example.com/", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer resp.Body.Close()
	n, err := io.Copy(io.Discard, resp.Body)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(stats.Codings(), stats.EncodedBytes(), "->", n)
}

// Decoding a stored body without HTTP.
func ExampleNewReader() {
	var stored io.Reader // e.g. a file holding a "br" then "gzip" body
	r, err := httpencoding.NewReader([]string{"br", "gzip"}, stored, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer r.Close()
	_, err = io.Copy(io.Discard, r)
	fmt.Println(err)
}

// ParseCodings normalizes Content-Encoding: x-gzip is gzip, identity and
// empty members are dropped, and unknown codings are reported.
func ExampleParseCodings() {
	h := http.Header{}
	h.Add("Content-Encoding", "X-GZIP, identity")
	h.Add("Content-Encoding", "br")
	codings, err := httpencoding.ParseCodings(h)
	fmt.Println(codings, err)

	h.Set("Content-Encoding", "compress")
	_, err = httpencoding.ParseCodings(h)
	fmt.Println(errors.Is(err, httpencoding.ErrUnsupported), err)
	// Output:
	// [gzip br] <nil>
	// true httpencoding: compress: unsupported content coding
}

// The zero Limits are the defaults; set a field to change one limit.
func ExampleLimits() {
	fmt.Println("decoded bytes per stage:", httpencoding.DefaultMaxDecodedBytes>>20, "MiB")
	fmt.Println("expansion ratio:", httpencoding.DefaultMaxExpansion, "after", httpencoding.ExpansionGrace>>20, "MiB")
	documents := httpencoding.Limits{MaxDecodedBytes: 64 << 20} // MaxExpansion stays 1000
	fmt.Println(documents.MaxDecodedBytes>>20, "MiB,", documents.MaxExpansion, "(zero: default)")
	// Output:
	// decoded bytes per stage: 1024 MiB
	// expansion ratio: 1000 after 64 MiB
	// 64 MiB, 0 (zero: default)
}

// Limit errors match ErrTooLarge whichever limit was hit.
func ExampleDecodeError() {
	err := error(&httpencoding.DecodeError{Coding: "gzip", Stage: 0, Offset: 512, Err: httpencoding.ErrExpansion})
	var de *httpencoding.DecodeError
	fmt.Println(errors.Is(err, httpencoding.ErrTooLarge), errors.As(err, &de) && de.Coding == "gzip")
	fmt.Println(err)
	// Output:
	// true true
	// httpencoding: gzip: expansion ratio exceeded
}
