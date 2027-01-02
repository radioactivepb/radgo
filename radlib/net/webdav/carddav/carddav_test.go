package carddav

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/vcard"
	"git.radon.win/radon/radgo/radlib/net/webdav"
	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davtest"
)

var ctx = context.Background()

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newClient(t *testing.T, s http.Handler, reports *int, opt *Options) *Client {
	t.Helper()
	hc := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body == nil {
			r.Body = http.NoBody
		}
		if reports != nil && r.Method == "REPORT" {
			*reports++
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		resp := rec.Result()
		resp.Request = r
		return resp, nil
	})}
	dav, err := webdav.New("https://dav.example.com/", &webdav.Options{Client: hc})
	if err != nil {
		t.Fatal(err)
	}
	return New(dav, opt)
}

func card(uid, fn, email string) *vcard.Card {
	c := vcard.New("3.0")
	if uid != "" {
		c.AddText("UID", uid)
	}
	c.AddText("FN", fn)
	c.AddText("N", fn)
	c.Add(&vcard.Property{Name: "EMAIL", Params: vcard.Params{"TYPE": {"work"}}, Value: email})
	return c
}

var xmlBook = xml.Name{Space: "urn:ietf:params:xml:ns:carddav", Local: "addressbook"}

func TestAddressBooks(t *testing.T) {
	s := davtest.New()
	c := newClient(t, s, nil, nil)
	homes, err := c.HomeSet(ctx)
	if err != nil || fmt.Sprint(homes) != "[/addressbooks/me/]" {
		t.Fatalf("%v %v", homes, err)
	}
	if err := c.CreateAddressBook(ctx, homes[0]+"friends/", &AddressBook{Name: "Friends", Description: "people <3"}); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateAddressBook(ctx, homes[0]+"friends/", nil); !errors.Is(err, webdav.ErrExists) {
		t.Errorf("again: %v", err)
	}
	s.SetProp("/addressbooks/me/friends/", xml.Name{Space: "urn:ietf:params:xml:ns:carddav", Local: "supported-address-data"},
		`<CR:address-data-type content-type="text/vcard"/><CR:address-data-type content-type="application/vcard+json" version="4.0"/><CR:address-data-type version="3.0"/><CR:address-data-type content-type="TEXT/VCARD" version="4.0"/>`)
	s.Mkcol("/addressbooks/me/global/", xmlBook)
	s.SetReadOnly("/addressbooks/me/global/", true)
	bs, err := c.AddressBooks(ctx, homes[0])
	if err != nil || len(bs) != 2 {
		t.Fatalf("%v %v", bs, err)
	}
	f, g := bs[0], bs[1]
	if f.Name != "Friends" || f.Description != "people <3" || f.ReadOnly || fmt.Sprint(f.Versions) != "[3.0 4.0]" || f.SyncToken == "" {
		t.Errorf("friends %+v", f)
	}
	if !g.ReadOnly {
		t.Errorf("global %+v", g)
	}
}

func TestPutGetQuery(t *testing.T) {
	s := davtest.New()
	s.Mkcol("/addressbooks/me/c/", xmlBook)
	n := 0
	c := newClient(t, s, &n, &Options{MultigetBatch: 2})
	if _, err := c.Put(ctx, "/addressbooks/me/c/x.vcf", card("", "No UID", "x@example.com"), nil); !errors.Is(err, ErrInvalidObject) {
		t.Errorf("no UID: %v", err)
	}
	people := [][2]string{{"Ann Example", "ann@example.com"}, {"Bob Other", "bob@other.org"}, {"Cyrus Daboo", "cyrus@example.com"}}
	var paths []string
	for i, p := range people {
		path := fmt.Sprintf("/addressbooks/me/c/%d.vcf", i)
		paths = append(paths, path)
		if _, err := c.Put(ctx, path, card(fmt.Sprint("u", i), p[0], p[1]), &webdav.Conditions{MustNotExist: true}); err != nil {
			t.Fatal(err)
		}
	}
	o, err := c.Get(ctx, paths[0])
	if err != nil || o.Card.FormattedName() != "Ann Example" || o.ETag == "" {
		t.Fatalf("get %+v %v", o, err)
	}
	objs, err := c.Query(ctx, "/addressbooks/me/c/", &Query{Props: []PropFilter{{Name: "EMAIL", Matches: []TextMatch{{Text: "@example.com", MatchType: EndsWith}}}}})
	if err != nil || len(objs) != 2 {
		t.Fatalf("ends-with %d %v", len(objs), err)
	}
	objs, err = c.Query(ctx, "/addressbooks/me/c/", &Query{Test: AllOf, Props: []PropFilter{
		{Name: "EMAIL", Matches: []TextMatch{{Text: "example.com"}}},
		{Name: "FN", Matches: []TextMatch{{Text: "cyrus", MatchType: StartsWith}}},
	}})
	if err != nil || len(objs) != 1 || objs[0].Path != paths[2] {
		t.Fatalf("allof %v %v", objs, err)
	}
	objs, err = c.Query(ctx, "/addressbooks/me/c/", &Query{Limit: 1})
	if err != nil || len(objs) != 1 {
		t.Fatalf("limit %d %v", len(objs), err)
	}
	n = 0
	got, err := c.Multiget(ctx, "/addressbooks/me/c/", append(paths, "/addressbooks/me/c/gone.vcf"))
	if err != nil || len(got) != 3 || n != 2 {
		t.Fatalf("multiget %d in %d requests, %v", len(got), n, err)
	}
}

// RFC 6352 section 8.6.4: cards whose FN or EMAIL contains "daboo". The
// expected body is this package's form (test attributes always written).
// Source: RFC 6352 (IETF Trust, code components under the Simplified BSD
// License).
func TestQueryBodyRFC6352(t *testing.T) {
	m := []TextMatch{{Text: "daboo", Collation: "i;unicode-casemap"}}
	got := string(queryBody(&Query{Props: []PropFilter{{Name: "FN", Matches: m}, {Name: "EMAIL", Matches: m}}}))
	want := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<CR:addressbook-query xmlns:D="DAV:" xmlns:CR="urn:ietf:params:xml:ns:carddav"><D:prop><D:getetag/><CR:address-data/></D:prop>` +
		`<CR:filter test="anyof">` +
		`<CR:prop-filter name="FN" test="anyof"><CR:text-match collation="i;unicode-casemap" match-type="contains">daboo</CR:text-match></CR:prop-filter>` +
		`<CR:prop-filter name="EMAIL" test="anyof"><CR:text-match collation="i;unicode-casemap" match-type="contains">daboo</CR:text-match></CR:prop-filter>` +
		`</CR:filter></CR:addressbook-query>`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	got = string(queryBody(&Query{Limit: 5, Props: []PropFilter{{Name: "TEL", IsNotDefined: true}, {Name: "EMAIL", Params: []ParamFilter{{Name: "type", Match: &TextMatch{Text: "work", MatchType: Equals, Negate: true}}}}}}))
	for _, s := range []string{
		`<CR:prop-filter name="TEL" test="anyof"><CR:is-not-defined/></CR:prop-filter>`,
		`<CR:param-filter name="TYPE"><CR:text-match negate-condition="yes" match-type="equals">work</CR:text-match></CR:param-filter>`,
		`<CR:limit><CR:nresults>5</CR:nresults></CR:limit>`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %s in\n%s", s, got)
		}
	}
}

func TestSync(t *testing.T) {
	s := davtest.New()
	s.Mkcol("/addressbooks/me/c/", xmlBook)
	c := newClient(t, s, nil, nil)
	for i := 0; i < 3; i++ {
		c.Put(ctx, fmt.Sprintf("/addressbooks/me/c/%d.vcf", i), card(fmt.Sprint("u", i), fmt.Sprint("P", i), "p@example.com"), nil)
	}
	s.Lock()
	s.Faults.SyncLimit = 2
	s.Unlock()
	res, err := c.Sync(ctx, "/addressbooks/me/c/", "")
	if err != nil || len(res.Changed) != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	c.Delete(ctx, "/addressbooks/me/c/0.vcf", nil)
	res2, err := c.Sync(ctx, "/addressbooks/me/c/", res.Token)
	if err != nil || len(res2.Changed) != 0 || fmt.Sprint(res2.Removed) != "[/addressbooks/me/c/0.vcf]" {
		t.Errorf("%+v %v", res2, err)
	}
}

// A changed card that the multiget then answers 404 for is removed; one
// it leaves out is reported changed with ErrNoData, never as removed.
func TestSyncMultigetGaps(t *testing.T) {
	s := davtest.New()
	s.Mkcol("/addressbooks/me/c/", xmlBook)
	c := newClient(t, s, nil, nil)
	for i := 0; i < 3; i++ {
		c.Put(ctx, fmt.Sprintf("/addressbooks/me/c/%d.vcf", i), card(fmt.Sprint("u", i), fmt.Sprint("P", i), "p@example.com"), nil)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "addressbook-multiget") {
			del := httptest.NewRequest("DELETE", "https://dav.example.com/addressbooks/me/c/0.vcf", nil)
			s.ServeHTTP(httptest.NewRecorder(), del)
			b = []byte(strings.Replace(string(b), "<D:href>/addressbooks/me/c/1.vcf</D:href>", "", 1))
		}
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		s.ServeHTTP(w, r)
	})
	c = newClient(t, h, nil, nil)
	res, err := c.Sync(ctx, "/addressbooks/me/c/", "")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(res.Removed) != "[/addressbooks/me/c/0.vcf]" {
		t.Errorf("removed %v", res.Removed)
	}
	var ok, missing int
	for _, o := range res.Changed {
		switch {
		case o.Path == "/addressbooks/me/c/2.vcf" && o.Err == nil && o.Card != nil:
			ok++
		case o.Path == "/addressbooks/me/c/1.vcf" && errors.Is(o.Err, ErrNoData) && o.Card == nil:
			missing++
		default:
			t.Errorf("changed %+v", o)
		}
	}
	if ok != 1 || missing != 1 {
		t.Errorf("changed %+v", res.Changed)
	}
}

// A member the sync answer refuses is changed with ErrNoData, not dropped.
func TestSyncRefusedMember(t *testing.T) {
	const refused = `<D:response><D:href>/c/a.vcf</D:href><D:status>HTTP/1.1 403 Forbidden</D:status></D:response>`
	c := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		token := "<D:sync-token>urn:t2</D:sync-token>"
		if strings.Contains(string(b), "-multiget") {
			token = ""
		}
		w.WriteHeader(207)
		io.WriteString(w, `<D:multistatus xmlns:D="DAV:">`+refused+token+`</D:multistatus>`)
	}), nil, nil)
	res, err := c.Sync(ctx, "/c/", "urn:t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 1 || res.Changed[0].Path != "/c/a.vcf" || !errors.Is(res.Changed[0].Err, ErrNoData) || len(res.Removed) != 0 {
		t.Errorf("%+v", res)
	}
}

// A server that leaves results out says so with 507 for the collection
// (RFC 6352 section 8.6.2). What is left must not look like all there is,
// unless the query asked for a limit.
func TestTruncatedAnswer(t *testing.T) {
	c := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(207)
		io.WriteString(w, `<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">`+
			`<D:response><D:href>/b/a.vcf</D:href><D:propstat><D:prop><D:getetag>"1"</D:getetag><C:address-data>BEGIN:VCARD`+"\n"+`VERSION:3.0`+"\n"+`UID:a`+"\n"+`FN:A`+"\n"+`END:VCARD`+"\n"+`</C:address-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`+
			`<D:response><D:href>/b/</D:href><D:status>HTTP/1.1 507 Insufficient Storage</D:status></D:response></D:multistatus>`)
	}), nil, nil)
	for name, do := range map[string]func() ([]*Object, error){
		"query":    func() ([]*Object, error) { return c.Query(ctx, "b/", nil) },
		"multiget": func() ([]*Object, error) { return c.Multiget(ctx, "b/", []string{"b/a.vcf", "b/b.vcf"}) },
	} {
		objs, err := do()
		if len(objs) != 1 || !errors.Is(err, webdav.ErrTruncated) {
			t.Errorf("%s: %d cards, %v", name, len(objs), err)
		}
	}
	if objs, err := c.Query(ctx, "b/", &Query{Limit: 1}); len(objs) != 1 || err != nil {
		t.Errorf("with Limit: %d cards, %v", len(objs), err)
	}
}
