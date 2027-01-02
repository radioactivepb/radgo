package caldav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
	"git.radon.win/radon/radgo/radlib/net/webdav"
	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davtest"
)

var ctx = context.Background()

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// counter counts requests by method and keeps the last body.
type counter struct {
	mu   sync.Mutex
	n    map[string]int
	body string
}

func newClient(t *testing.T, s http.Handler, k *counter, opt *Options) *Client {
	t.Helper()
	hc := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body == nil {
			r.Body = http.NoBody
		}
		if k != nil {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(b)))
			k.mu.Lock()
			if k.n == nil {
				k.n = map[string]int{}
			}
			k.n[r.Method]++
			k.body = string(b)
			k.mu.Unlock()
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

func event(uid, summary string, start time.Time, rrule string) *ics.Component {
	cal := ics.New("-//radgo//test//EN")
	ev := &ics.Component{Name: "VEVENT"}
	ev.AddText("UID", uid)
	ev.Add(ics.TimeProperty("DTSTAMP", ics.Time{Time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}))
	ev.Add(ics.TimeProperty("DTSTART", ics.Time{Time: start}))
	ev.Add(ics.TimeProperty("DTEND", ics.Time{Time: start.Add(time.Hour)}))
	ev.AddText("SUMMARY", summary)
	if rrule != "" {
		ev.Add(&ics.Property{Name: "RRULE", Value: rrule})
	}
	cal.AddComponent(ev)
	return cal
}

func TestCalendars(t *testing.T) {
	s := davtest.New()
	c := newClient(t, s, nil, nil)
	homes, err := c.HomeSet(ctx)
	if err != nil || fmt.Sprint(homes) != "[/calendars/me/]" {
		t.Fatalf("home set %v %v", homes, err)
	}
	tz := &ics.Component{Name: "VTIMEZONE"}
	tz.AddText("TZID", "Europe/Berlin")
	err = c.CreateCalendar(ctx, homes[0]+"work/", &Calendar{Name: "Work", Description: "Job & stuff", Color: "#FF0000FF", Components: []string{"VEVENT", "vtodo"}, TimeZone: tz})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CreateCalendar(ctx, homes[0]+"work/", nil); !errors.Is(err, webdav.ErrExists) {
		t.Errorf("second create: %v", err)
	}
	s.Mkcol("/calendars/me/shared/", xmlCal)
	s.SetReadOnly("/calendars/me/shared/", true)
	s.Mkcol("/calendars/me/plain/")
	cals, err := c.Calendars(ctx, homes[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(cals) != 2 {
		t.Fatalf("%d calendars", len(cals))
	}
	ro, w := cals[0], cals[1]
	if !ro.ReadOnly || ro.Path != "/calendars/me/shared/" {
		t.Errorf("shared %+v", ro)
	}
	if w.Name != "Work" || w.Description != "Job & stuff" || w.Color != "#FF0000FF" || fmt.Sprint(w.Components) != "[VEVENT VTODO]" || w.ReadOnly || w.CTag == "" || w.SyncToken == "" {
		t.Errorf("work %+v", w)
	}
	if w.TimeZone == nil || w.TimeZone.Get("TZID").Text() != "Europe/Berlin" {
		t.Errorf("time zone %v", w.TimeZone)
	}
}

func TestPutGetCheck(t *testing.T) {
	s := davtest.New()
	s.Mkcol("/calendars/me/c/", xmlCal)
	c := newClient(t, s, nil, nil)
	ev := event("u1", "Lunch", time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), "")
	etag, err := c.Put(ctx, "/calendars/me/c/u1.ics", ev, &webdav.Conditions{MustNotExist: true})
	if err != nil || etag == "" {
		t.Fatal(etag, err)
	}
	if _, err := c.Put(ctx, "/calendars/me/c/u1.ics", ev, &webdav.Conditions{MustNotExist: true}); !errors.Is(err, webdav.ErrPreconditionFailed) {
		t.Errorf("create over existing: %v", err)
	}
	o, err := c.Get(ctx, "/calendars/me/c/u1.ics")
	if err != nil || o.ETag != etag || o.Data.Sub("VEVENT").Get("SUMMARY").Text() != "Lunch" {
		t.Fatalf("get %+v %v", o, err)
	}
	bad := []*ics.Component{
		nil,
		{Name: "VEVENT"},
		ics.New("x"),
		func() *ics.Component {
			k := event("a", "x", time.Now(), "")
			k.Add(&ics.Property{Name: "METHOD", Value: "REQUEST"})
			return k
		}(),
		func() *ics.Component {
			k := event("a", "x", time.Now(), "")
			k.AddComponent(event("b", "y", time.Now(), "").Sub("VEVENT"))
			return k
		}(),
		func() *ics.Component {
			k := event("a", "x", time.Now(), "")
			td := &ics.Component{Name: "VTODO"}
			td.AddText("UID", "a")
			k.AddComponent(td)
			return k
		}(),
		func() *ics.Component { k := ics.New("x"); k.AddComponent(&ics.Component{Name: "VEVENT"}); return k }(),
	}
	for i, b := range bad {
		if _, err := c.Put(ctx, "/calendars/me/c/bad.ics", b, nil); !errors.Is(err, ErrInvalidObject) {
			t.Errorf("bad %d: %v", i, err)
		}
	}
	s.Lock()
	s.Faults.NoETagOnPut = true
	s.Unlock()
	if etag, err := c.Put(ctx, "/calendars/me/c/u1.ics", ev, nil); err != nil || etag != "" {
		t.Errorf("no etag: %q %v", etag, err)
	}
}

func TestQueryAndMultiget(t *testing.T) {
	s := davtest.New()
	s.Mkcol("/calendars/me/c/", xmlCal)
	k := &counter{}
	c := newClient(t, s, k, &Options{MultigetBatch: 2})
	day := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	var paths []string
	for i := 0; i < 5; i++ {
		rr := ""
		if i == 0 {
			rr = "FREQ=WEEKLY;COUNT=3"
		}
		p := fmt.Sprintf("/calendars/me/c/e%d.ics", i)
		paths = append(paths, p)
		if _, err := c.Put(ctx, p, event(fmt.Sprintf("e%d", i), fmt.Sprintf("Meeting %d", i), day.AddDate(0, 0, i), rr), nil); err != nil {
			t.Fatal(err)
		}
	}
	// Only the weekly event has an instance a week later.
	objs, err := c.Query(ctx, "/calendars/me/c/", &Query{Filter: CompFilter{Comps: []CompFilter{{Name: "VEVENT", Start: day.AddDate(0, 0, 7), End: day.AddDate(0, 0, 7).Add(time.Hour)}}}})
	if err != nil || len(objs) != 1 || objs[0].Path != paths[0] || objs[0].ETag == "" {
		t.Fatalf("time range %v %v", objs, err)
	}
	objs, err = c.Query(ctx, "/calendars/me/c/", &Query{Filter: CompFilter{Comps: []CompFilter{{Name: "VEVENT", Props: []PropFilter{{Name: "SUMMARY", Match: &TextMatch{Text: "meeting 3"}}}}}}})
	if err != nil || len(objs) != 1 || objs[0].Path != paths[3] {
		t.Fatalf("text match %v %v", objs, err)
	}
	all, err := c.Query(ctx, "/calendars/me/c/", nil)
	if err != nil || len(all) != 5 {
		t.Fatalf("all %d %v", len(all), err)
	}
	k.mu.Lock()
	k.n = nil
	k.mu.Unlock()
	got, err := c.Multiget(ctx, "/calendars/me/c/", append(paths, "/calendars/me/c/missing.ics"))
	if err != nil || len(got) != 5 {
		t.Fatalf("multiget %d %v", len(got), err)
	}
	if k.n["REPORT"] != 3 {
		t.Errorf("%d multiget requests for 6 hrefs in batches of 2", k.n["REPORT"])
	}
	if !strings.Contains(k.body, "<D:href>/calendars/me/c/missing.ics</D:href>") {
		t.Errorf("last multiget body %s", k.body)
	}
}

// RFC 4791 section 7.8.7: events with an attendee who has not answered.
// Expected body as this package writes it (prefixes and attribute order
// as in the RFC). Source: RFC 4791 (IETF Trust, code components under
// the Simplified BSD License).
func TestQueryBodyRFC4791(t *testing.T) {
	q := &Query{Filter: CompFilter{Comps: []CompFilter{{Name: "VEVENT", Props: []PropFilter{{
		Name:   "ATTENDEE",
		Match:  &TextMatch{Text: "mailto:lisa@example.com", Collation: "i;ascii-casemap"},
		Params: []ParamFilter{{Name: "PARTSTAT", Match: &TextMatch{Text: "NEEDS-ACTION", Collation: "i;ascii-casemap"}}},
	}}}}}}
	want := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop><D:getetag/><C:calendar-data/></D:prop>` +
		`<C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="VEVENT">` +
		`<C:prop-filter name="ATTENDEE"><C:text-match collation="i;ascii-casemap">mailto:lisa@example.com</C:text-match>` +
		`<C:param-filter name="PARTSTAT"><C:text-match collation="i;ascii-casemap">NEEDS-ACTION</C:text-match></C:param-filter>` +
		`</C:prop-filter></C:comp-filter></C:comp-filter></C:filter></C:calendar-query>`
	if got := string(queryBody(q)); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	// Section 7.8.1's time range, and is-not-defined and negation.
	q = &Query{Filter: CompFilter{Comps: []CompFilter{
		{Name: "VEVENT", Start: time.Date(2006, 1, 4, 0, 0, 0, 0, time.UTC), End: time.Date(2006, 1, 5, 0, 0, 0, 0, time.UTC)},
		{Name: "VTODO", Props: []PropFilter{{Name: "COMPLETED", IsNotDefined: true}, {Name: "STATUS", Match: &TextMatch{Text: "CANCELLED", Negate: true}}}},
	}}}
	got := string(queryBody(q))
	for _, s := range []string{
		`<C:comp-filter name="VEVENT"><C:time-range start="20060104T000000Z" end="20060105T000000Z"/></C:comp-filter>`,
		`<C:prop-filter name="COMPLETED"><C:is-not-defined/></C:prop-filter>`,
		`<C:text-match negate-condition="yes">CANCELLED</C:text-match>`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %s in\n%s", s, got)
		}
	}
}

func TestSync(t *testing.T) {
	s := davtest.New()
	s.Mkcol("/calendars/me/c/", xmlCal)
	c := newClient(t, s, nil, nil)
	day := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		c.Put(ctx, fmt.Sprintf("/calendars/me/c/e%d.ics", i), event(fmt.Sprintf("e%d", i), "x", day, ""), nil)
	}
	s.Lock()
	s.Faults.SyncLimit = 2
	s.Unlock()
	res, err := c.Sync(ctx, "/calendars/me/c/", "")
	if err != nil || len(res.Changed) != 3 || len(res.Removed) != 0 || res.Token == "" {
		t.Fatalf("initial %+v %v", res, err)
	}
	c.Delete(ctx, "/calendars/me/c/e1.ics", nil)
	ev := event("e2", "renamed", day, "")
	c.Put(ctx, "/calendars/me/c/e2.ics", ev, nil)
	res2, err := c.Sync(ctx, "/calendars/me/c/", res.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Changed) != 1 || res2.Changed[0].Data.Sub("VEVENT").Get("SUMMARY").Text() != "renamed" || fmt.Sprint(res2.Removed) != "[/calendars/me/c/e1.ics]" {
		t.Errorf("incremental %+v", res2)
	}
	s.Lock()
	s.Faults.ExpireTokens = true
	s.Unlock()
	if _, err := c.Sync(ctx, "/calendars/me/c/", res.Token); !errors.Is(err, webdav.ErrSyncTokenInvalid) {
		t.Errorf("expired: %v", err)
	}
}

// A changed object that the multiget then answers 404 for is removed; one
// it leaves out is reported changed with ErrNoData, never as removed.
func TestSyncMultigetGaps(t *testing.T) {
	s := davtest.New()
	s.Mkcol("/calendars/me/c/", xmlCal)
	day := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	c := newClient(t, s, nil, nil)
	for i := 0; i < 3; i++ {
		c.Put(ctx, fmt.Sprintf("/calendars/me/c/e%d.ics", i), event(fmt.Sprintf("e%d", i), "x", day, ""), nil)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "calendar-multiget") {
			del := httptest.NewRequest("DELETE", "https://dav.example.com/calendars/me/c/e0.ics", nil)
			s.ServeHTTP(httptest.NewRecorder(), del)
			b = []byte(strings.Replace(string(b), "<D:href>/calendars/me/c/e1.ics</D:href>", "", 1))
		}
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		s.ServeHTTP(w, r)
	})
	c = newClient(t, h, nil, nil)
	res, err := c.Sync(ctx, "/calendars/me/c/", "")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(res.Removed) != "[/calendars/me/c/e0.ics]" {
		t.Errorf("removed %v", res.Removed)
	}
	var ok, missing int
	for _, o := range res.Changed {
		switch {
		case o.Path == "/calendars/me/c/e2.ics" && o.Err == nil && o.Data != nil:
			ok++
		case o.Path == "/calendars/me/c/e1.ics" && errors.Is(o.Err, ErrNoData) && o.Data == nil:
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
	const refused = `<D:response><D:href>/c/a.ics</D:href><D:status>HTTP/1.1 403 Forbidden</D:status></D:response>`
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
	if len(res.Changed) != 1 || res.Changed[0].Path != "/c/a.ics" || !errors.Is(res.Changed[0].Err, ErrNoData) || len(res.Removed) != 0 {
		t.Errorf("%+v", res)
	}
}

// A server that leaves results out says so with 507 for the collection
// (RFC 6352 section 8.6.2 shows the form). What is left must not look like
// all there is.
func TestTruncatedAnswer(t *testing.T) {
	c := newClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(207)
		io.WriteString(w, `<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">`+
			`<D:response><D:href>/c/a.ics</D:href><D:propstat><D:prop><D:getetag>"1"</D:getetag><C:calendar-data>BEGIN:VCALENDAR`+"\n"+`VERSION:2.0`+"\n"+`END:VCALENDAR`+"\n"+`</C:calendar-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`+
			`<D:response><D:href>/c/</D:href><D:status>HTTP/1.1 507 Insufficient Storage</D:status></D:response></D:multistatus>`)
	}), nil, nil)
	for name, do := range map[string]func() ([]*Object, error){
		"query":    func() ([]*Object, error) { return c.Query(ctx, "c/", nil) },
		"multiget": func() ([]*Object, error) { return c.Multiget(ctx, "c/", []string{"c/a.ics", "c/b.ics"}) },
	} {
		objs, err := do()
		if len(objs) != 1 || !errors.Is(err, webdav.ErrTruncated) {
			t.Errorf("%s: %d objects, %v", name, len(objs), err)
		}
	}
}
