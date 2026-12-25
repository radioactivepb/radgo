package ics

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRFCExample(t *testing.T) {
	cals, err := Parse(readTestdata(t, "rfc5545-3.6.1.ics"), nil)
	if err != nil || len(cals) != 1 {
		t.Fatalf("Parse: %v, %d calendars", err, len(cals))
	}
	cal := cals[0]
	if cal.Name != "VCALENDAR" || cal.Get("version").Value != "2.0" {
		t.Fatalf("bad calendar %+v", cal)
	}
	ev := cal.Sub("VEVENT")
	if ev == nil {
		t.Fatal("no VEVENT")
	}
	want := "Networld+Interop Conference and Exhibit\nAtlanta World Congress Center\nAtlanta, Georgia"
	if got := ev.Get("DESCRIPTION").Text(); got != want {
		t.Errorf("DESCRIPTION = %q, want %q", got, want)
	}
	st, err := ev.Get("DTSTART").Time(nil)
	if err != nil || !st.Time.Equal(time.Date(1996, 9, 18, 14, 30, 0, 0, time.UTC)) || st.Floating || st.Date {
		t.Errorf("DTSTART = %+v, %v", st, err)
	}
}

func TestParsePlanner(t *testing.T) {
	cals, err := Parse(readTestdata(t, "planner.ics"), nil)
	if err != nil || len(cals) != 1 {
		t.Fatalf("Parse: %v", err)
	}
	cal := cals[0]
	if len(cal.Components) != 3 || cal.Sub("VTIMEZONE").Sub("STANDARD") == nil {
		t.Fatalf("components: %+v", cal.Components)
	}
	ev := cal.Sub("VEVENT")
	if got := ev.Get("SUMMARY").Text(); got != "Lunch, with; friends" {
		t.Errorf("SUMMARY = %q", got)
	}
	if got := ev.Get("LOCATION").Text(); got != "Café Zußer" {
		t.Errorf("LOCATION = %q", got)
	}
	if got := ev.Get("ATTENDEE").Params.Get("cn"); got != "Doe, Jane" {
		t.Errorf("CN = %q", got)
	}
	if got := ev.Get("X-NOTE").Params.Get("X-PARAM"); got != "a\"b\nc^d" {
		t.Errorf("X-PARAM = %q", got)
	}
	if !strings.Contains(ev.Get("DESCRIPTION").Text(), "fold at seventy-five") {
		t.Errorf("DESCRIPTION = %q", ev.Get("DESCRIPTION").Text())
	}
	loc, _ := time.LoadLocation("UTC")
	berlin := time.FixedZone("CET", 3600)
	tm, err := ev.Get("DTSTART").Time(func(id string) (*time.Location, error) {
		if id != "Europe/Berlin" {
			t.Errorf("TZID %q", id)
		}
		return berlin, nil
	})
	if err != nil || !tm.Time.Equal(time.Date(2026, 12, 14, 11, 0, 0, 0, loc)) {
		t.Errorf("DTSTART = %v, %v", tm, err)
	}
	d, err := ev.Get("DURATION").Duration()
	if err != nil || d != 90*time.Minute {
		t.Errorf("DURATION = %v, %v", d, err)
	}
	ex, err := ev.Get("EXDATE").Times(nil)
	if err != nil || len(ex) != 2 || !ex[1].Date || ex[1].Time.Day() != 28 {
		t.Errorf("EXDATE = %+v, %v", ex, err)
	}
	if a := ev.Sub("VALARM"); a == nil || a.Get("TRIGGER").Value != "-PT15M" {
		t.Errorf("VALARM = %+v", a)
	}
	if got := cal.Sub("VTODO").Get("PRIORITY").Value; got != "1" {
		t.Errorf("PRIORITY = %q", got)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, name := range []string{"rfc5545-3.6.1.ics", "planner.ics"} {
		cals, err := Parse(readTestdata(t, name), nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := cals[0].Bytes()
		if err != nil {
			t.Fatal(err)
		}
		again, err := Parse(out, nil)
		if err != nil || len(again) != 1 {
			t.Fatalf("%s: reparse: %v", name, err)
		}
		out2, _ := again[0].Bytes()
		if !bytes.Equal(out, out2) {
			t.Errorf("%s: not stable:\n%s\n%s", name, out, out2)
		}
		for _, line := range strings.Split(strings.TrimSuffix(string(out), "\r\n"), "\r\n") {
			if len(line) > 75 {
				t.Errorf("%s: line over 75 octets: %q", name, line)
			}
		}
	}
}

func TestFoldUTF8(t *testing.T) {
	cal := New("-//t//EN")
	ev := &Component{Name: "VEVENT"}
	text := strings.Repeat("日本語€😀", 40)
	ev.AddText("SUMMARY", text)
	cal.AddComponent(ev)
	out, err := cal.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\r\n"), "\r\n") {
		if len(line) > 75 {
			t.Errorf("line of %d octets", len(line))
		}
		if !strings.HasPrefix(line, " ") && !isValidUTF8(line) {
			t.Errorf("split sequence in %q", line)
		}
	}
	back, err := Parse(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := back[0].Sub("VEVENT").Get("SUMMARY").Text(); got != text {
		t.Errorf("round trip lost text")
	}
}

func isValidUTF8(s string) bool { return strings.ToValidUTF8(s, "") == s }

func TestUnfoldMidSequence(t *testing.T) {
	// "€" is e2 82 ac; fold between the bytes.
	in := "BEGIN:VCALENDAR\nSUMMARY:a\xe2\n \x82\xacb\nEND:VCALENDAR\n"
	cals, err := Parse([]byte(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cals[0].Get("SUMMARY").Value; got != "a€b" {
		t.Errorf("got %q", got)
	}
}

func TestEscapeText(t *testing.T) {
	for _, s := range []string{"", "plain", "a,b;c\\d", "line1\nline2", "x\r\ny", "\\n"} {
		p := &Property{Value: EscapeText(s)}
		want := strings.ReplaceAll(s, "\r\n", "\n")
		if got := p.Text(); got != want {
			t.Errorf("Text(EscapeText(%q)) = %q", s, got)
		}
	}
	p := &Property{Value: `a\,b,c\\,d`}
	if got := p.Values(); len(got) != 3 || got[0] != "a,b" || got[1] != `c\` || got[2] != "d" {
		t.Errorf("Values = %q", got)
	}
}

func TestParamQuoting(t *testing.T) {
	c := &Component{Name: "VEVENT", Properties: []*Property{{
		Name:   "ATTENDEE",
		Params: Params{"CN": {"Doe, Jane", "x"}, "X-Q": {"say \"hi\"\n^"}, "EMPTY": {""}},
		Value:  "mailto:j@example.com",
	}}}
	out, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := "BEGIN:VEVENT\r\nATTENDEE;CN=\"Doe, Jane\",x;EMPTY=;X-Q=say ^'hi^'^n^^:mailto:j@example.com\r\nEND:VEVENT\r\n"
	if string(out) != want {
		t.Errorf("got  %q\nwant %q", out, want)
	}
	back, err := Parse(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := back[0].Properties[0].Params
	if got["CN"][0] != "Doe, Jane" || got["X-Q"][0] != "say \"hi\"\n^" || len(got["EMPTY"]) != 1 {
		t.Errorf("params = %q", got)
	}
}

func TestWriteErrors(t *testing.T) {
	deep := &Component{Name: "A"}
	deep.Components = []*Component{deep}
	tests := map[string]*Component{
		"bad component": {Name: "BAD NAME"},
		"bad property":  {Name: "X", Properties: []*Property{{Name: "A:B"}}},
		"bad param":     {Name: "X", Properties: []*Property{{Name: "A", Params: Params{"B C": {"v"}}}}},
		"newline value": {Name: "X", Properties: []*Property{{Name: "A", Value: "a\nb"}}},
		"nul param":     {Name: "X", Properties: []*Property{{Name: "A", Params: Params{"B": {"a\x00"}}}}},
		"cycle":         deep,
		"nil property":  {Name: "X", Properties: []*Property{nil}},
	}
	for name, c := range tests {
		var b bytes.Buffer
		if n, err := c.WriteTo(&b); err == nil || n != 0 || b.Len() != 0 {
			t.Errorf("%s: n=%d err=%v wrote %q", name, n, err, b.String())
		}
	}
}

func TestSyntaxErrors(t *testing.T) {
	tests := []struct{ name, in, msg string }{
		{"no colon", "BEGIN:VCALENDAR\nFOO\nEND:VCALENDAR\n", "no colon"},
		{"bad name", "BEGIN:VCALENDAR\nF O:x\nEND:VCALENDAR\n", "bad property name"},
		{"bare param", "BEGIN:VCALENDAR\nFOO;BAR:x\nEND:VCALENDAR\n", "bad parameter"},
		{"mismatch", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nEND:VTODO\nEND:VCALENDAR\n", "does not match"},
		{"unterminated", "BEGIN:VCALENDAR\nBEGIN:VEVENT\n", "missing END:VEVENT"},
		{"unclosed quote", "BEGIN:VCALENDAR\nFOO;A=\"b:c\nEND:VCALENDAR\n", "no colon"},
		{"bad begin", "BEGIN:VCALENDAR\nBEGIN:\nEND:VCALENDAR\n", "bad component name"},
	}
	for _, tt := range tests {
		_, err := Parse([]byte(tt.in), nil)
		var se *SyntaxError
		if !errors.As(err, &se) || !strings.Contains(se.Msg, tt.msg) {
			t.Errorf("%s: err = %v, want syntax error containing %q", tt.name, err, tt.msg)
		}
	}
}

func TestDecoderRecovers(t *testing.T) {
	in := "BEGIN:VCALENDAR\nBROKEN\nBEGIN:VEVENT\nA:b\nEND:VEVENT\nEND:VCALENDAR\njunk\nBEGIN:VCALENDAR\nX:1\nEND:VCALENDAR\n"
	d := NewDecoder(strings.NewReader(in), nil)
	if _, err := d.Decode(); err == nil {
		t.Fatal("want syntax error")
	}
	c, err := d.Decode()
	if err != nil || c.Get("X").Value != "1" {
		t.Fatalf("second: %+v, %v", c, err)
	}
	if _, err := d.Decode(); err != io.EOF {
		t.Fatalf("third: %v", err)
	}
}

func TestLimits(t *testing.T) {
	cal := func(body string) string { return "BEGIN:VCALENDAR\n" + body + "END:VCALENDAR\n" }
	tests := []struct {
		name string
		in   string
		opt  Options
	}{
		{"line", cal("X:" + strings.Repeat("a", 100) + "\n"), Options{MaxLineLength: 50}},
		{"folded line", cal("X:" + strings.Repeat("a\n b", 100) + "\n"), Options{MaxLineLength: 50}},
		{"size", cal(strings.Repeat("X:aaaa\n", 10)), Options{MaxSize: 40}},
		{"properties", cal(strings.Repeat("X:a\n", 10)), Options{MaxProperties: 5}},
		{"params", cal("X;A=1;B=2;C=3:a\n"), Options{MaxParams: 2}},
		{"components", cal(strings.Repeat("BEGIN:VEVENT\nEND:VEVENT\n", 10)), Options{MaxComponents: 5}},
		{"depth", cal(strings.Repeat("BEGIN:A\n", 5) + strings.Repeat("END:A\n", 5)), Options{MaxDepth: 4}},
		{"calendars", strings.Repeat(cal(""), 3), Options{MaxCalendars: 2}},
	}
	for _, tt := range tests {
		if _, err := Parse([]byte(tt.in), &tt.opt); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", tt.name, err)
		}
		// Negative means no limit.
		neg := Options{MaxLineLength: -1, MaxSize: -1, MaxProperties: -1, MaxParams: -1, MaxComponents: -1, MaxDepth: -1, MaxCalendars: -1}
		if _, err := Parse([]byte(tt.in), &neg); err != nil {
			t.Errorf("%s: unlimited: %v", tt.name, err)
		}
	}
	// A limit error is sticky.
	d := NewDecoder(strings.NewReader(tests[2].in), &Options{MaxSize: 40})
	_, e1 := d.Decode()
	_, e2 := d.Decode()
	if !errors.Is(e1, ErrTooLarge) || e1 != e2 {
		t.Errorf("not sticky: %v, %v", e1, e2)
	}
}

func TestDeepNestingDefault(t *testing.T) {
	in := strings.Repeat("BEGIN:A\n", 100000)
	if _, err := Parse([]byte(in), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v", err)
	}
}

func TestParseDateTime(t *testing.T) {
	berlin := time.FixedZone("B", 3600)
	tests := []struct {
		in   string
		loc  *time.Location
		want time.Time
		ok   bool
	}{
		{"20261214T120000Z", nil, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), true},
		{"20261214T120000", berlin, time.Date(2026, 12, 14, 12, 0, 0, 0, berlin), true},
		{"20261214T120000", nil, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), true},
		{"20261214T120000Z", berlin, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), true},
		{"20261314T120000Z", nil, time.Time{}, false},
		{"20261214T240000", nil, time.Time{}, false},
		{"20261214", nil, time.Time{}, false},
		{"2026-12-14T12:00:00Z", nil, time.Time{}, false},
		{"", nil, time.Time{}, false},
		{"20261214T12000", nil, time.Time{}, false},
		{"2026121aT120000", nil, time.Time{}, false},
		{"20161231T235960Z", nil, time.Date(2017, 1, 1, 0, 0, 0, 0, time.UTC), true},
		{"20161231T235960", berlin, time.Date(2017, 1, 1, 0, 0, 0, 0, berlin), true},
		{"20261214T120061Z", nil, time.Time{}, false},
	}
	for _, tt := range tests {
		got, err := ParseDateTime(tt.in, tt.loc)
		if (err == nil) != tt.ok || (tt.ok && !got.Equal(tt.want)) {
			t.Errorf("ParseDateTime(%q) = %v, %v", tt.in, got, err)
		}
	}
	if _, err := ParseDate("20260230"); err == nil {
		t.Error("Feb 30 accepted")
	}
	if d, err := ParseDate("20261214"); err != nil || d.Day() != 14 {
		t.Errorf("ParseDate = %v, %v", d, err)
	}
}

func TestTimeProperty(t *testing.T) {
	berlin := time.FixedZone("Europe/Berlin", 3600)
	resolve := func(id string) (*time.Location, error) { return berlin, nil }
	tests := []struct {
		name string
		t    Time
		line string
	}{
		{"utc", Time{Time: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}, "DTSTART:20261214T120000Z\r\n"},
		{"tzid", Time{Time: time.Date(2026, 12, 14, 12, 0, 0, 0, berlin)}, "DTSTART;TZID=Europe/Berlin:20261214T120000\r\n"},
		{"floating", Time{Time: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), Floating: true}, "DTSTART:20261214T120000\r\n"},
		{"date", Time{Time: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), Date: true}, "DTSTART;VALUE=DATE:20261214\r\n"},
	}
	for _, tt := range tests {
		c := &Component{Name: "X", Properties: []*Property{TimeProperty("dtstart", tt.t)}}
		out, _ := c.Bytes()
		if want := "BEGIN:X\r\n" + tt.line + "END:X\r\n"; string(out) != want {
			t.Errorf("%s: %q, want %q", tt.name, out, want)
		}
		back, err := Parse(out, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := back[0].Get("DTSTART").Time(resolve)
		if err != nil || !got.Time.Equal(tt.t.Time) || got.Date != tt.t.Date || got.Floating != tt.t.Floating {
			t.Errorf("%s: read back %+v, %v", tt.name, got, err)
		}
	}
}

// A time in time.Local or in an unnamed zone has no TZID a reader can
// resolve ("Local", ""), so it is written as UTC (same instant).
func TestTimePropertyLocal(t *testing.T) {
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for name, loc := range map[string]*time.Location{
		"local":   time.Local,
		"unnamed": time.FixedZone("", -5*3600),
	} {
		p := TimeProperty("DTSTART", Time{Time: at.In(loc)})
		if p.Params.Get("TZID") != "" || p.Value != "20261214T120000Z" {
			t.Errorf("%s: params %v value %q, want 20261214T120000Z and no TZID", name, p.Params, p.Value)
		}
	}
}

func TestTimeErrors(t *testing.T) {
	failing := func(string) (*time.Location, error) { return nil, errors.New("unknown zone") }
	tests := []*Property{
		{Name: "A", Value: "garbage"},
		{Name: "A", Params: Params{"TZID": {"Nowhere"}}, Value: "20261214T120000"},
		{Name: "A", Params: Params{"VALUE": {"PERIOD"}}, Value: "20261214T120000Z/PT1H"},
		{Name: "A", Params: Params{"VALUE": {"DATE"}}, Value: "20261214T120000"},
	}
	for _, p := range tests {
		if _, err := p.Time(failing); err == nil {
			t.Errorf("%+v: no error", p)
		}
	}
	var nilp *Property
	if _, err := nilp.Time(nil); !errors.Is(err, ErrNoProperty) {
		t.Errorf("nil property: %v", err)
	}
	if nilp.Text() != "" || nilp.Values() != nil {
		t.Error("nil property helpers")
	}
}

func TestDuration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		ok   bool
		out  string // FormatDuration of want, if ok
	}{
		{"PT15M", 15 * time.Minute, true, "PT15M"},
		{"P1DT2H", 26 * time.Hour, true, "P1DT2H"},
		{"-PT30S", -30 * time.Second, true, "-PT30S"},
		{"+P2W", 14 * 24 * time.Hour, true, "P2W"},
		{"P7D", 7 * 24 * time.Hour, true, "P1W"},
		{"PT0S", 0, true, "PT0S"},
		{"PT1H30M15S", 5415 * time.Second, true, "PT1H30M15S"},
		{"P15DT5H0M20S", (15*24+5)*time.Hour + 20*time.Second, true, "P15DT5H20S"},
		{"", 0, false, ""},
		{"P", 0, false, ""},
		{"PT", 0, false, ""},
		{"P1H", 0, false, ""},
		{"PT1D", 0, false, ""},
		{"P1DT", 0, false, ""},
		{"P1W2D", 0, false, ""},
		{"P1WT1H", 0, false, ""},
		{"P1WT", 0, false, ""},
		{"PT1M1H", 0, false, ""},
		{"PT1.5H", 0, false, ""},
		{"P1", 0, false, ""},
		{"1D", 0, false, ""},
		{"PT-5M", 0, false, ""},
		{"P999999999999999999W", 0, false, ""},
		{"P99999999999999D", 0, false, ""},
		{"PT9223372036S", 9223372036 * time.Second, true, "P106751DT23H47M16S"},
	}
	for _, tt := range tests {
		got, err := ParseDuration(tt.in)
		if (err == nil) != tt.ok || (tt.ok && got != tt.want) {
			t.Errorf("ParseDuration(%q) = %v, %v", tt.in, got, err)
			continue
		}
		if tt.ok {
			if s := FormatDuration(got); s != tt.out {
				t.Errorf("FormatDuration(%v) = %q, want %q", got, s, tt.out)
			}
		}
	}
	if s := FormatDuration(1500 * time.Millisecond); s != "PT1S" {
		t.Errorf("sub-second: %q", s)
	}
	if p := DurationProperty("duration", time.Hour); p.Name != "DURATION" || p.Value != "PT1H" {
		t.Errorf("%+v", p)
	}
}

func TestNew(t *testing.T) {
	out, _ := New("-//a\\b//EN").Bytes()
	if want := "BEGIN:VCALENDAR\r\nPRODID:-//a\\\\b//EN\r\nVERSION:2.0\r\nEND:VCALENDAR\r\n"; string(out) != want {
		t.Errorf("%q", out)
	}
}

func TestBOMAndLF(t *testing.T) {
	cals, err := Parse([]byte("\xef\xbb\xbfBEGIN:vcalendar\nversion:2.0\nend:vcalendar"), nil)
	if err != nil || len(cals) != 1 || cals[0].Name != "VCALENDAR" || cals[0].Get("VERSION") == nil {
		t.Fatalf("%+v, %v", cals, err)
	}
}

func TestInvalidUTF8(t *testing.T) {
	cals, err := Parse([]byte("BEGIN:X\nA:b\xffc\nEND:X\n"), nil)
	if err != nil || cals[0].Get("A").Value != "b�c" {
		t.Fatalf("%+v, %v", cals, err)
	}
}

func TestManyFoldsLinear(t *testing.T) {
	// One byte per fold used to copy the whole line each time (quadratic).
	in := "BEGIN:VCALENDAR\nX:" + strings.Repeat("a\n ", 400000) + "\nEND:VCALENDAR\n"
	done := make(chan error, 1)
	go func() { _, err := Parse([]byte(in), nil); done <- err }()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestParamListCountsAgainstLimit(t *testing.T) {
	in := "BEGIN:VCALENDAR\nX;A=" + strings.Repeat(",", 5000) + ":v\nEND:VCALENDAR\n"
	_, err := Parse([]byte(in), &Options{MaxParams: 100})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
	if _, err := Parse([]byte(in), &Options{MaxParams: -1}); err != nil {
		t.Fatal(err)
	}
}

func TestFormatDurationExtremes(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-1 << 63:                "-P106751DT23H47M16S",
		1<<63 - 1:               "P106751DT23H47M16S",
		-500 * time.Millisecond: "PT0S",
		-time.Second:            "-PT1S",
	} {
		if got := FormatDuration(d); got != want {
			t.Errorf("FormatDuration(%d) = %q, want %q", d, got, want)
		}
	}
}
