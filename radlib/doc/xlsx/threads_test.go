package xlsx

import (
	"archive/zip"
	"bytes"
	"io"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
	"git.radon.win/radon/radgo/radlib/doc/internal/soffice"
)

func testThreads() []Thread {
	at := func(m int) time.Time { return time.Date(2026, 12, 20, 9, m, 30, 0, time.UTC) }
	return []Thread{
		{Col: 1, Row: 1, Posts: []Post{{Author: "Ann <A>", Date: at(0), Text: "Is \"this\" right & final?"}, {Author: "Bo", Date: at(5), Text: "Yes.\nSecond line."}}},
		{Col: 0, Row: 4, Done: true, Posts: []Post{{Author: "Bo", Text: "Done with _x0041_ and \x01."}}},
	}
}

func threadsWorkbook(t testing.TB) []byte {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("Threads")
	s.WriteRow("a", "b")
	s.WriteRow("c", 2)
	for _, th := range testThreads() {
		if err := s.AddThread(th); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddComment(Comment{Col: 3, Row: 0, Author: "Cy", Text: "A note."}); err != nil {
		t.Fatal(err)
	}
	s2, _ := w.NewSheet("Plain")
	s2.WriteRow("x")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestThreads(t *testing.T) {
	data := threadsWorkbook(t)
	keep(t, "threads.xlsx", data)
	wb := openBytes(t, data)
	got, err := wb.Sheets[0].Threads()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, testThreads()) {
		t.Errorf("threads %+v", got)
	}
	if other, err := wb.Sheets[1].Threads(); err != nil || other != nil {
		t.Errorf("second sheet: %v %v", other, err)
	}
	// Each thread has a note that holds all of it, for programs without
	// threaded comments.
	notes, err := wb.Sheets[0].Comments()
	if err != nil || len(notes) != 3 {
		t.Fatalf("notes %v %v", notes, err)
	}
	for _, n := range notes {
		if n.Row == 1 && (!strings.HasPrefix(n.Author, "tc={") || !strings.HasSuffix(n.Text, "Reply:\n    Yes.\nSecond line.")) {
			t.Errorf("note %+v", n)
		}
	}
	part := partOf(t, data, "xl/threadedComments/threadedComment1.xml")
	inOrder(t, part, `<threadedComment ref="B2" dT="2026-12-20T09:00:30.00" personId="{`, `" id="{`, `<threadedComment ref="B2"`, `parentId="{`, `<threadedComment ref="A5" personId=`, `done="1"`)
	persons := partOf(t, data, "xl/persons/person.xml")
	if strings.Count(persons, "<person ") != 2 || !strings.Contains(persons, `displayName="Ann &lt;A&gt;"`) {
		t.Errorf("persons %s", persons)
	}
	types := partOf(t, data, "[Content_Types].xml")
	for _, ct := range []string{ctThreads, ctPersons} {
		if !strings.Contains(types, ct) {
			t.Errorf("no content type %s", ct)
		}
	}
	if !strings.Contains(partOf(t, data, "xl/_rels/workbook.xml.rels"), relPersons) || !strings.Contains(partOf(t, data, "xl/worksheets/_rels/sheet1.xml.rels"), relThreads) {
		t.Error("relationships missing")
	}
	// The same workbook again is the same.
	again := threadsWorkbook(t)
	if partOf(t, again, "xl/threadedComments/threadedComment1.xml") != part {
		t.Error("IDs differ between runs")
	}
}

func TestAddThreadErrors(t *testing.T) {
	w := NewWriter(io.Discard, nil)
	s, _ := w.NewSheet("S")
	ok := Post{Author: "a", Text: "t"}
	for _, th := range []Thread{
		{},
		{Posts: []Post{{Text: "t"}}},
		{Posts: []Post{{Author: "a"}}},
		{Posts: []Post{{Author: strings.Repeat("a", 256), Text: "t"}}},
		{Posts: []Post{{Author: "a", Text: strings.Repeat("t", 32768)}}},
		{Col: -1, Posts: []Post{ok}},
	} {
		if err := s.AddThread(th); err == nil {
			t.Errorf("accepted %+v", th)
		}
	}
	// A long thread's note is cut to what a comment holds.
	long := Post{Author: "a", Text: strings.Repeat("\U0001F600", 16000)}
	for _, at := range [][2]int{{-1, 0}, {0, -1}, {MaxCols, 0}, {0, MaxRows}, {math.MaxInt, 0}} {
		if err := s.AddThread(Thread{Col: at[0], Row: at[1], Posts: []Post{ok}}); err == nil {
			t.Errorf("no error for a thread at %v", at)
		}
	}
	if err := s.AddThread(Thread{Posts: []Post{long, long, long}}); err != nil {
		t.Fatal(err)
	}
	if n := utf16Len(s.comments[0].Text); n > 32767 || n < 32000 {
		t.Errorf("note of %d characters", n)
	}
	// One comment or thread to a cell.
	if s.AddThread(Thread{Posts: []Post{ok}}) == nil || s.AddComment(Comment{}) == nil {
		t.Error("two on a cell")
	}
}

func TestThreadsLibreOffice(t *testing.T) {
	re := soffice.Convert(t, "threads.xlsx", threadsWorkbook(t), "xlsx")
	notes, err := openBytes(t, re).Sheets[0].Comments()
	if err != nil || len(notes) != 3 {
		t.Fatalf("notes after LibreOffice: %v %v", notes, err)
	}
	for _, n := range notes {
		if n.Row == 1 && !strings.Contains(n.Text, "Second line.") {
			t.Errorf("note %q", n.Text)
		}
	}
}

// IDs are kept outside the text budget, so only ones the size of a GUID
// are: longer ones join no replies.
func TestThreadsLongIDs(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, nil)
	s, _ := w.NewSheet("S")
	if err := s.AddThread(Thread{Posts: []Post{{Author: "a", Text: "one"}, {Author: "a", Text: "two"}}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	wb := openBytes(t, b.Bytes())
	got, err := wb.Sheets[0].Threads()
	if err != nil || len(got) != 1 || len(got[0].Posts) != 2 || got[0].Posts[0].Author != "a" {
		t.Fatalf("GUIDs: %+v %v", got, err)
	}
	if id := guid("thread"); threadID(id) != id {
		t.Errorf("GUID %q not kept", id)
	}

	long := strings.Repeat("A", maxThreadID+1)
	rd := &threadReader{byID: map[string]int{}, budget: 1 << 20}
	part := `<ThreadedComments><threadedComment ref="A1" id="` + long + `"><text>one</text></threadedComment>` +
		`<threadedComment ref="A1" id="b" parentId="` + long + `"><text>two</text></threadedComment></ThreadedComments>`
	if err := rd.read(onePart(t, "t.xml", part), "t.xml"); err != nil {
		t.Fatal(err)
	}
	if len(rd.out) != 2 || len(rd.byID) != 1 {
		t.Errorf("%d threads, %d IDs kept", len(rd.out), len(rd.byID))
	}
}

// onePart is a package holding one part.
func onePart(t *testing.T, name, content string) *opc.Reader {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range [][2]string{{"[Content_Types].xml", "<Types/>"}, {name, content}} {
		f, err := z.Create(p[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, p[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	pkg, err := opc.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()), 0)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

// Excel writes a thread's first message first; other programs need not.
func TestReplyBeforeFirstMessage(t *testing.T) {
	m := func(id, parent, text string) string {
		return `<threadedComment ref="B2" id="` + id + `" parentId="` + parent + `"><text>` + text + `</text></threadedComment>`
	}
	part := `<ThreadedComments>` +
		m("r1", "root", "reply 1") + m("x", "r1", "to reply 1") + m("lost", "none", "lost") +
		m("r2", "root", "reply 2") + m("other", "", "other") + m("root", "", "first") +
		m("r3", "root", "reply 3") + m("y", "r1", "to reply 1 again") +
		`</ThreadedComments>`
	s := openBytes(t, excelFiles(t, "", "", `<Relationship Id="t1" Type="`+relThreads+`" Target="../threads.xml"/>`,
		map[string]string{"xl/threads.xml": part})).Sheets[0]
	ts, err := s.Threads()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, th := range ts {
		var posts []string
		for _, p := range th.Posts {
			posts = append(posts, p.Text)
		}
		got = append(got, strings.Join(posts, ", "))
	}
	want := []string{"lost", "other", "first, reply 1, to reply 1, reply 2, reply 3, to reply 1 again"}
	if !slices.Equal(got, want) {
		t.Errorf("threads %q", got)
	}
}
