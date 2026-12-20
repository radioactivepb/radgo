package davtest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func do(t *testing.T, h http.Handler, method, path, body string, hdr ...string) *http.Response {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func text(r *http.Response) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

const event = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//t//t//EN\r\nBEGIN:VEVENT\r\nUID:e1\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20261220T100000Z\r\nDTEND:20261220T110000Z\r\nSUMMARY:Lunch with Ann\r\nRRULE:FREQ=WEEKLY;COUNT=3\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

const contact = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:c1\r\nFN:Ann Example\r\nEMAIL;TYPE=work:ann@example.com\r\nEND:VCARD\r\n"

func TestFilesAndLocks(t *testing.T) {
	s := New()
	if r := do(t, s, "PUT", "/files/a.txt", "hello"); r.StatusCode != 201 || r.Header.Get("ETag") == "" {
		t.Fatalf("put %d", r.StatusCode)
	}
	etag := strings.Trim(s.nodes["/files/a.txt"].etag, `"`)
	if r := do(t, s, "PUT", "/files/a.txt", "x", "If-Match", `"nope"`); r.StatusCode != 412 {
		t.Errorf("if-match %d", r.StatusCode)
	}
	if r := do(t, s, "PUT", "/files/a.txt", "x", "If-None-Match", "*"); r.StatusCode != 412 {
		t.Errorf("if-none-match %d", r.StatusCode)
	}
	if r := do(t, s, "PUT", "/nope/a.txt", "x"); r.StatusCode != 409 {
		t.Errorf("no parent %d", r.StatusCode)
	}
	if r := do(t, s, "GET", "/files/a.txt", "", "Range", "bytes=1-2"); r.StatusCode != 206 || text(r) != "el" {
		t.Errorf("range %d", r.StatusCode)
	}
	r := do(t, s, "PROPFIND", "/files/", "", "Depth", "1")
	if b := text(r); r.StatusCode != 207 || !strings.Contains(b, "<D:href>/files/a.txt</D:href>") || !strings.Contains(b, etag) {
		t.Errorf("propfind %d %s", r.StatusCode, b)
	}
	r = do(t, s, "LOCK", "/files/a.txt", `<D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner>me</D:owner></D:lockinfo>`, "Timeout", "Second-60")
	tok := strings.Trim(r.Header.Get("Lock-Token"), "<>")
	if r.StatusCode != 200 || tok == "" || !strings.Contains(text(r), "Second-60") {
		t.Fatalf("lock %d", r.StatusCode)
	}
	if r := do(t, s, "PUT", "/files/a.txt", "x"); r.StatusCode != 423 {
		t.Errorf("locked put %d", r.StatusCode)
	}
	if r := do(t, s, "PUT", "/files/a.txt", "x", "If", "(<"+tok+">)"); r.StatusCode != 204 {
		t.Errorf("put with token %d", r.StatusCode)
	}
	if r := do(t, s, "UNLOCK", "/files/a.txt", "", "Lock-Token", "<"+tok+">"); r.StatusCode != 204 {
		t.Errorf("unlock %d", r.StatusCode)
	}
	if r := do(t, s, "MOVE", "/files/a.txt", "", "Destination", "http://x/files/b.txt"); r.StatusCode != 201 || s.Exists("/files/a.txt") || string(s.Data("/files/b.txt")) != "x" {
		t.Errorf("move %d", r.StatusCode)
	}
}

func TestSync(t *testing.T) {
	s := New()
	s.Mkcol("/files/s/")
	s.Put("/files/s/1", []byte("a"), "")
	s.Put("/files/s/2", []byte("b"), "")
	body := func(tok string) string {
		return `<D:sync-collection xmlns:D="DAV:"><D:sync-token>` + tok + `</D:sync-token><D:sync-level>1</D:sync-level><D:prop><D:getetag/></D:prop></D:sync-collection>`
	}
	b := text(do(t, s, "REPORT", "/files/s/", body("")))
	if !strings.Contains(b, "/files/s/1") || !strings.Contains(b, "/files/s/2") {
		t.Fatal(b)
	}
	tok := b[strings.Index(b, "<D:sync-token>")+14 : strings.Index(b, "</D:sync-token>")]
	do(t, s, "DELETE", "/files/s/1", "")
	s.Put("/files/s/3", []byte("c"), "")
	b = text(do(t, s, "REPORT", "/files/s/", body(tok)))
	if !strings.Contains(b, "<D:href>/files/s/1</D:href><D:status>HTTP/1.1 404") || !strings.Contains(b, "/files/s/3") || strings.Contains(b, "/files/s/2") {
		t.Errorf("incremental %s", b)
	}
	s.Faults.SyncLimit = 1
	b = text(do(t, s, "REPORT", "/files/s/", body("")))
	if !strings.Contains(b, "507") {
		t.Errorf("truncated %s", b)
	}
	s.Faults.ExpireTokens = true
	if r := do(t, s, "REPORT", "/files/s/", body(tok)); r.StatusCode != 403 || !strings.Contains(text(r), "valid-sync-token") {
		t.Errorf("expired %d", r.StatusCode)
	}
}

func TestQueries(t *testing.T) {
	s := New()
	s.Mkcol("/calendars/me/work/", cal("calendar"))
	s.Put("/calendars/me/work/e1.ics", []byte(event), "text/calendar")
	q := func(start, end, text string) string {
		return `<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop><D:getetag/><C:calendar-data/></D:prop><C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="VEVENT"><C:time-range start="` + start + `" end="` + end + `"/><C:prop-filter name="SUMMARY"><C:text-match>` + text + `</C:text-match></C:prop-filter></C:comp-filter></C:comp-filter></C:filter></C:calendar-query>`
	}
	if b := text(do(t, s, "REPORT", "/calendars/me/work/", q("20261227T000000Z", "20261228T000000Z", "lunch"))); !strings.Contains(b, "e1.ics") || !strings.Contains(b, "UID:e1") {
		t.Errorf("second occurrence not found: %s", b)
	}
	if b := text(do(t, s, "REPORT", "/calendars/me/work/", q("20270201T000000Z", "20270202T000000Z", "lunch"))); strings.Contains(b, "e1.ics") {
		t.Errorf("out of range matched")
	}
	if b := text(do(t, s, "REPORT", "/calendars/me/work/", q("20261220T000000Z", "20261221T000000Z", "dinner"))); strings.Contains(b, "e1.ics") {
		t.Errorf("text mismatch matched")
	}
	if r := do(t, s, "PUT", "/calendars/me/work/bad.ics", "not ics"); r.StatusCode != 403 {
		t.Errorf("bad calendar data %d", r.StatusCode)
	}
	s.Mkcol("/addressbooks/me/c/", card("addressbook"))
	s.Put("/addressbooks/me/c/c1.vcf", []byte(contact), "text/vcard")
	aq := `<CR:addressbook-query xmlns:D="DAV:" xmlns:CR="urn:ietf:params:xml:ns:carddav"><D:prop><D:getetag/><CR:address-data/></D:prop><CR:filter test="anyof"><CR:prop-filter name="EMAIL"><CR:text-match match-type="ends-with">@example.com</CR:text-match></CR:prop-filter></CR:filter></CR:addressbook-query>`
	if b := text(do(t, s, "REPORT", "/addressbooks/me/c/", aq)); !strings.Contains(b, "c1.vcf") || !strings.Contains(b, "FN:Ann Example") {
		t.Errorf("addressbook-query %s", b)
	}
	mg := `<CR:addressbook-multiget xmlns:D="DAV:" xmlns:CR="urn:ietf:params:xml:ns:carddav"><D:prop><D:getetag/></D:prop><D:href>/addressbooks/me/c/c1.vcf</D:href><D:href>/addressbooks/me/c/gone.vcf</D:href></CR:addressbook-multiget>`
	if b := text(do(t, s, "REPORT", "/addressbooks/me/c/", mg)); !strings.Contains(b, "gone.vcf</D:href><D:status>HTTP/1.1 404") {
		t.Errorf("multiget %s", b)
	}
	r := do(t, s, "MKCALENDAR", "/calendars/me/new/", `<C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:set><D:prop><D:displayname>New</D:displayname></D:prop></D:set></C:mkcalendar>`)
	if r.StatusCode != 201 {
		t.Fatalf("mkcalendar %d", r.StatusCode)
	}
	if b := text(do(t, s, "PROPFIND", "/calendars/me/new/", "", "Depth", "0")); !strings.Contains(b, "<C:calendar/>") || !strings.Contains(b, "New") {
		t.Errorf("mkcalendar props %s", b)
	}
}

func TestLockCoverage(t *testing.T) {
	s := New()
	s.Mkcol("/files/d/")
	s.Put("/files/d/x.txt", []byte("x"), "")
	li := `<D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype></D:lockinfo>`
	r := do(t, s, "LOCK", "/files/d/x.txt", li, "Depth", "0")
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	if r := do(t, s, "DELETE", "/files/d/", ""); r.StatusCode != 423 || !s.Exists("/files/d/x.txt") {
		t.Errorf("delete over a locked member %d", r.StatusCode)
	}
	if r := do(t, s, "LOCK", "/files/d/", li); r.StatusCode != 423 {
		t.Errorf("overlapping lock %d", r.StatusCode)
	}
	if r := do(t, s, "LOCK", "/files/d/x.txt/new", li); r.StatusCode == 200 || r.StatusCode == 201 {
		t.Errorf("lock under a file %d", r.StatusCode)
	}
	r = do(t, s, "LOCK", "/files/", li, "Depth", "0")
	if r.StatusCode != 200 {
		t.Fatalf("lock /files/ %d", r.StatusCode)
	}
	if r := do(t, s, "MKCOL", "/files/sub/", ""); r.StatusCode != 423 {
		t.Errorf("mkcol in locked collection %d", r.StatusCode)
	}
	if r := do(t, s, "LOCK", "/files/new.txt", li); r.StatusCode != 423 || s.Exists("/files/new.txt") {
		t.Errorf("lock-null in locked collection %d", r.StatusCode)
	}
	if r := do(t, s, "COPY", "/files/d/", "", "Destination", "/files/"); r.StatusCode != 403 {
		t.Errorf("copy onto ancestor %d", r.StatusCode)
	}
	s.Put("/files/ro.txt", []byte("r"), "")
	s.SetReadOnly("/files/ro.txt", true)
	if r := do(t, s, "DELETE", "/files/ro.txt", "", "If", "(<"+strings.Trim(r.Header.Get("Lock-Token"), "<>")+">)"); r.StatusCode != 403 {
		t.Errorf("delete read-only %d", r.StatusCode)
	}
	s.SetReadOnly("/calendars/me/", true)
	if r := do(t, s, "MKCALENDAR", "/calendars/me/x/", ""); r.StatusCode != 403 {
		t.Errorf("mkcalendar in read-only %d", r.StatusCode)
	}
}
