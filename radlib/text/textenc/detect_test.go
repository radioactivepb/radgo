package textenc

import (
	"bytes"
	"strings"
	"testing"
)

// detectSamples are short texts, written for these tests, with the
// legacy encoding a file of them would most likely use.
var detectSamples = []struct {
	lang, enc, text string
}{
	{"fr", "windows-1252", "Le café était fermé, alors nous sommes allés à la bibliothèque. Là, j'ai lu un vieux livre très intéressant sur l'histoire de la région, écrit par un prêtre."},
	{"de", "windows-1252", "Die Brücke über den Fluss wurde im März geöffnet. Viele Bürger kamen, um die schöne Aussicht zu genießen, obwohl es ziemlich kalt und grau war."},
	{"es", "windows-1252", "El niño corrió por el jardín hasta la montaña. Su madre, preocupada, le llamó desde la ventana: ¿adónde vas tan rápido? Él no contestó."},
	{"pt", "windows-1252", "A informação sobre a eleição não chegou às regiões do interior. As crianças esperavam a decisão do conselho, mas ninguém sabia a razão do atraso."},
	{"sv", "windows-1252", "Vi åkte till sjön på söndag och fiskade hela dagen. På kvällen lagade vår mormor en härlig soppa med färska grönsaker från trädgården."},
	{"da", "windows-1252", "Vi gik en tur ned til søen, hvor børnene legede på græsset. Bagefter spiste vi rødgrød med fløde og så på de små både på vandet."},
	{"cs", "windows-1250", "Včera jsme šli do města koupit nové boty. Řekl jsem, že je příliš drahé, ale žena říkala, že kvalitní věci stojí za to. Nakonec jsme koupili dvoje."},
	{"pl", "windows-1250", "Wczoraj poszliśmy na spacer do lasu. Dzieci zbierały grzyby, a ja siedziałem na ławce i czytałem gazetę. Pogoda była piękna, choć trochę zimno."},
	{"hu", "windows-1250", "Tegnap a barátaimmal elmentünk a múzeumba. Nagyon érdekes kiállítás volt a régi hajókról, és utána egy kis kávézóban beszélgettünk sokáig."},
	{"pl", "ISO-8859-2", "Wczoraj poszliśmy na spacer do lasu. Dzieci zbierały grzyby, a ja siedziałem na ławce i czytałem gazetę. Pogoda była piękna, choć trochę zimno."},
	{"lt", "windows-1257", "Vakar mes ėjome į parką pasivaikščioti. Vaikai žaidė smėlio dėžėje, o aš skaičiau knygą apie Lietuvos istoriją ir senąsias pilis."},
	{"tr", "windows-1254", "Dün akşam arkadaşlarımla birlikte şehir merkezinde yürüyüş yaptık. Çok güzel bir gündü ve sonra küçük bir lokantada yemek yedik. İstanbul çok büyük."},
	{"ru", "windows-1251", "Вчера мы ходили в парк и долго гуляли по аллеям. Погода была тёплая, светило солнце, а дети играли на площадке возле старого фонтана."},
	{"ru", "KOI8-R", "Вчера мы ходили в парк и долго гуляли по аллеям. Погода была тёплая, светило солнце, а дети играли на площадке возле старого фонтана."},
	{"ru", "IBM866", "Вчера мы ходили в парк и долго гуляли по аллеям. Погода была тёплая, светило солнце, а дети играли на площадке возле старого фонтана."},
	{"uk", "windows-1251", "Учора ми ходили до парку і довго гуляли алеями. Погода була тепла, світило сонце, а діти гралися на майданчику біля старого фонтану."},
	{"uk", "KOI8-U", "Учора ми ходили до парку і довго гуляли алеями. Погода була тепла, світило сонце, а діти гралися на майданчику біля старого фонтану. Їжак ґанок."},
	{"bg", "windows-1251", "Вчера отидохме в парка и се разхождахме дълго. Времето беше топло, слънцето грееше, а децата играеха на площадката до стария фонтан."},
	{"el", "windows-1253", "Χθες πήγαμε στο πάρκο και περπατήσαμε για πολλή ώρα. Ο καιρός ήταν ζεστός, ο ήλιος έλαμπε και τα παιδιά έπαιζαν κοντά στο παλιό σιντριβάνι."},
	{"he", "windows-1255", "אתמול הלכנו לפארק וטיילנו הרבה זמן. מזג האוויר היה חם, השמש זרחה והילדים שיחקו ליד המזרקה הישנה."},
	{"ar", "windows-1256", "ذهبنا أمس إلى الحديقة وتمشينا لفترة طويلة. كان الطقس دافئا والشمس مشرقة، وكان الأطفال يلعبون بالقرب من النافورة القديمة."},
	{"th", "windows-874", "เมื่อวานเราไปเดินเล่นที่สวนสาธารณะเป็นเวลานาน อากาศอบอุ่น แดดดี และเด็กๆ เล่นกันใกล้น้ำพุเก่า"},
	{"ja", "Shift_JIS", "昨日、私たちは公園へ行って長い時間散歩しました。天気は暖かく、子供たちは古い噴水の近くで遊んでいました。"},
	{"ja", "EUC-JP", "昨日、私たちは公園へ行って長い時間散歩しました。天気は暖かく、子供たちは古い噴水の近くで遊んでいました。"},
	{"zh-Hans", "GBK", "昨天我们去公园散步了很长时间。天气很暖和，阳光明媚，孩子们在旧喷泉旁边玩耍。我们都觉得这是一个美好的下午。"},
	{"zh-Hant", "Big5", "昨天我們去公園散步了很長時間。天氣很暖和，陽光明媚，孩子們在舊噴泉旁邊玩耍。我們都覺得這是一個美好的下午。"},
	{"ko", "EUC-KR", "어제 우리는 공원에 가서 오랫동안 산책을 했습니다. 날씨가 따뜻했고 아이들은 오래된 분수 근처에서 놀았습니다."},
}

func detectEncode(t *testing.T, enc, text string) []byte {
	t.Helper()
	e := Lookup(enc)
	if e == nil {
		t.Fatalf("no encoding %q", enc)
	}
	b, err := e.EncodeFile(nil, text, Fatal)
	if err != nil {
		t.Fatalf("%s: %v", enc, err)
	}
	return b
}

func TestDetectLegacySamples(t *testing.T) {
	for _, s := range detectSamples {
		b := detectEncode(t, s.enc, s.text)
		d := Detect(b, nil)
		want := Lookup(s.enc)
		if d.Encoding != want {
			// An encoding that decodes these bytes to the same text is
			// as good an answer.
			if d.Encoding == nil || d.Encoding.DecodeString(b) != s.text {
				t.Errorf("%s/%s: got %v (%.2f)", s.lang, s.enc, d.Encoding, d.Confidence)
				continue
			}
		}
		if d.Confidence < 0.5 || d.Confidence > 1 {
			t.Errorf("%s/%s: confidence %.3f", s.lang, s.enc, d.Confidence)
		}
	}
}

// Text that decodes the same in two encodings counts as detected with
// high confidence even though the encodings tie.
func TestDetectEquivalentConfidence(t *testing.T) {
	b := detectEncode(t, "windows-1252", "Grüße aus München, schöne Tage!")
	d := Detect(b, nil)
	if d.Encoding != Windows1252 || d.Confidence < 0.9 {
		t.Errorf("got %v %.3f", d.Encoding, d.Confidence)
	}
}

func TestDetectPrefer(t *testing.T) {
	// ISO-8859-2 and windows-1250 differ only for bytes 0x80-0xBF;
	// this text has none, so both read it the same and Prefer decides
	// which one is named.
	b := detectEncode(t, "windows-1250", "Hűvös idő volt, és a múzeumba mentünk.")
	e := Lookup("ISO-8859-2")
	if d := Detect(b, &DetectOptions{Prefer: e}); d.Encoding != e {
		t.Errorf("Prefer: got %v", d.Encoding)
	}
	if d := Detect(b, nil); d.Encoding != Lookup("windows-1250") {
		t.Errorf("no Prefer: got %v", d.Encoding)
	}
}

func TestDetectBOM(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want *Encoding
		bom  int
	}{
		{"\xEF\xBB\xBFhi\r\n", UTF8, 3},
		{"\xFF\xFEh\x00\r\x00\n\x00", UTF16LE, 2},
		{"\xFE\xFF\x00h\x00\n", UTF16BE, 2},
	} {
		d := Detect([]byte(tc.in), nil)
		if d.Encoding != tc.want || d.BOM != tc.bom || d.Confidence != 1 || d.Binary {
			t.Errorf("%q: %+v", tc.in, d)
		}
		if d.LineEndings.Kind() == NoLineEnding {
			t.Errorf("%q: no line ending counted", tc.in)
		}
	}
	if d := Detect([]byte("\xFF\xFE\x00\x00h\x00\x00\x00"), nil); !d.Binary || d.Encoding != nil {
		t.Errorf("UTF-32LE: %+v", d)
	}
}

func TestDetectUTF16NoBOM(t *testing.T) {
	for _, text := range []string{
		"Hello, world.\nThis is plain text.\n",
		"Grüße, Привет, 你好.\r\nSecond line\r\n",
		"昨天我们去公园散步了很长时间。\n天气很暖和。\n",
	} {
		for _, e := range []*Encoding{UTF16LE, UTF16BE} {
			b := detectEncode(t, e.Name(), text)
			d := Detect(b, nil)
			if d.Encoding != e || d.BOM != 0 || d.Binary {
				t.Errorf("%s %q: %+v", e, text, d)
			}
			if d.LineEndings.Kind() == NoLineEnding {
				t.Errorf("%s %q: no line endings", e, text)
			}
		}
	}
}

func TestDetectBinary(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x10")
	for _, b := range [][]byte{
		png,
		[]byte("text with a \x00 NUL"),
		bytes.Repeat([]byte("ab\x01\x02\x03"), 20),
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	} {
		if d := Detect(b, nil); !d.Binary || d.Encoding != nil {
			t.Errorf("%q: %+v", b, d)
		}
	}
	// A rare control byte (a bell, a DOS end-of-file mark) and ANSI
	// escapes stay text.
	text := strings.Repeat("A line of an old log file.\n", 10) + "\x1b[1mbold\x1b[0m\a\x1a"
	if d := Detect([]byte(text), nil); d.Binary || d.Encoding != UTF8 {
		t.Errorf("log: %+v", d)
	}
}

func TestDetectUTF8(t *testing.T) {
	for _, tc := range []struct {
		in      string
		minConf float64
	}{
		{"", 1},
		{"plain ascii\n", 1},
		{"café", 0.85},
		{"Привет, мир! Как дела?", 0.99},
		{"日本語のテキスト", 0.99},
		{"truncated \xE6\x97", 0}, // an incomplete last sequence
		{"truncated \xF0\x9F\x98", 0},
	} {
		d := Detect([]byte(tc.in), nil)
		if d.Encoding != UTF8 || d.Confidence < tc.minConf || d.Binary {
			t.Errorf("%q: %+v", tc.in, d)
		}
	}
	// Not UTF-8: a lead byte not at the end, and a bad continuation.
	for _, in := range []string{"caf\xE9 au lait", "x\xE6\x97 ", "x\xE0\x80"} {
		if d := Detect([]byte(in), nil); d.Encoding == UTF8 {
			t.Errorf("%q detected as UTF-8", in)
		}
	}
}

func TestDetectUTF8LaterInFile(t *testing.T) {
	// Non-ASCII bytes after the first MaxBytes still decide.
	b := append(bytes.Repeat([]byte("ascii line\n"), 100), detectEncode(t, "windows-1252", "Le café était fermé.\n")...)
	d := Detect(b, &DetectOptions{MaxBytes: 64})
	if d.Encoding != Windows1252 {
		t.Errorf("got %v", d.Encoding)
	}
}

func TestDetectISO2022JP(t *testing.T) {
	b := detectEncode(t, "ISO-2022-JP", "昨日、公園へ行きました。")
	if d := Detect(b, nil); d.Encoding != Lookup("ISO-2022-JP") {
		t.Errorf("got %+v", d)
	}
	// A broken escape sequence is not ISO-2022-JP.
	if d := Detect([]byte("\x1b$B\x80"), nil); d.Encoding == Lookup("ISO-2022-JP") {
		t.Errorf("broken: %+v", d)
	}
}

func TestDetectGB18030FourByte(t *testing.T) {
	text := "昨天我们去公园散步了很长时间。€ ¤ 天气很暖和。" + "\u0100"
	b := detectEncode(t, "gb18030", text)
	if d := Detect(b, nil); d.Encoding != Lookup("gb18030") {
		t.Errorf("got %v", d.Encoding)
	}
}

func TestDetectTruncatedCJK(t *testing.T) {
	b := detectEncode(t, "Shift_JIS", "昨日、私たちは公園へ行って長い時間散歩しました。天気は暖かく")
	b = b[:len(b)-1] // cut inside the last character
	if d := Detect(b, nil); d.Encoding != Lookup("Shift_JIS") {
		t.Errorf("got %v", d.Encoding)
	}
}

func TestLineEndings(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want LineEndingCounts
		kind LineEnding
		most LineEnding
	}{
		{"", LineEndingCounts{}, NoLineEnding, NoLineEnding},
		{"a\nb\n", LineEndingCounts{LF: 2}, LF, LF},
		{"a\r\nb\r\n", LineEndingCounts{CRLF: 2}, CRLF, CRLF},
		{"a\rb\r", LineEndingCounts{CR: 2}, CR, CR},
		{"a\r\nb\nc\n\r", LineEndingCounts{LF: 2, CRLF: 1, CR: 1}, MixedLineEndings, LF},
		{"\r\r\n\r", LineEndingCounts{CRLF: 1, CR: 2}, MixedLineEndings, CR},
		{"\n\r\n", LineEndingCounts{LF: 1, CRLF: 1}, MixedLineEndings, LF},
	} {
		c := CountLineEndings([]byte(tc.in), nil)
		if c != tc.want || c.Kind() != tc.kind || c.Most() != tc.most {
			t.Errorf("%q: %+v %v %v", tc.in, c, c.Kind(), c.Most())
		}
		if d := Detect([]byte(tc.in), nil); d.LineEndings != tc.want {
			t.Errorf("Detect %q: %+v", tc.in, d.LineEndings)
		}
		for _, e := range []*Encoding{UTF16LE, UTF16BE} {
			b := detectEncode(t, e.Name(), tc.in)
			if c := CountLineEndings(append(b, 'x'), e); c != tc.want {
				t.Errorf("%s %q: %+v", e, tc.in, c)
			}
		}
	}
	// 0x0A and 0x0D inside a UTF-16 code unit are not line breaks.
	if c := CountLineEndings([]byte("\x0a\x01\x0d\x02"), UTF16LE); c != (LineEndingCounts{}) {
		t.Errorf("UTF-16 units: %+v", c)
	}
	if s := MixedLineEndings.String() + CRLF.String() + LineEnding(9).String(); s != "mixedCRLFLineEnding(9)" {
		t.Errorf("String: %q", s)
	}
}

func TestDetectMaxBytes(t *testing.T) {
	// A long single line is cut at a safe byte, not inside a character.
	line := strings.Repeat("昨日、私たちは公園へ行って長い時間散歩しました。 ", 200)
	b := detectEncode(t, "EUC-JP", line)
	for _, max := range []int{1, 7, 100, 1001, len(b) + 10} {
		if d := Detect(b, &DetectOptions{MaxBytes: max}); max >= 100 && d.Encoding != Lookup("EUC-JP") {
			t.Errorf("MaxBytes %d: got %v", max, d.Encoding)
		}
		s := nonASCIILines(b, max)
		if len(s) > max && max > 1 {
			t.Errorf("MaxBytes %d: sample of %d bytes", max, len(s))
		}
	}
}

func FuzzDetect(f *testing.F) {
	for _, s := range detectSamples {
		if b, err := Lookup(s.enc).EncodeFile(nil, s.text, Fatal); err == nil {
			f.Add(b, 0)
		}
	}
	f.Add([]byte("\xFF\xFEh\x00"), 0)
	f.Add([]byte("h\x00i\x00\n\x00"), 3)
	f.Add([]byte("\x1b$B$3\x1b(B"), 0)
	f.Fuzz(func(t *testing.T, b []byte, max int) {
		d := Detect(b, &DetectOptions{MaxBytes: max % 4096})
		if d.Binary != (d.Encoding == nil) {
			t.Fatalf("Binary %v with Encoding %v", d.Binary, d.Encoding)
		}
		if !(d.Confidence >= 0 && d.Confidence <= 1) {
			t.Fatalf("confidence %v", d.Confidence)
		}
		if d.BOM < 0 || d.BOM > 3 || d.BOM > len(b) {
			t.Fatalf("BOM %d", d.BOM)
		}
		c := d.LineEndings
		if c.LF < 0 || c.CR < 0 || c.CRLF < 0 || c.LF+c.CR+2*c.CRLF > len(b) {
			t.Fatalf("counts %+v", c)
		}
	})
}

func BenchmarkDetectLegacy(b *testing.B) {
	var text []byte
	for len(text) < DefaultMaxDetectBytes {
		for _, s := range detectSamples[:3] {
			enc, _ := Lookup(s.enc).EncodeFile(nil, s.text+"\n", Fatal)
			text = append(text, enc...)
		}
	}
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		Detect(text, nil)
	}
}

func TestDetectPreferGBK(t *testing.T) {
	// Big5 and GBK both read these bytes; Prefer gb18030 picks GBK,
	// reported as GBK since there are no four-byte sequences.
	b := detectEncode(t, "GBK", "中文")
	d := Detect(b, &DetectOptions{Prefer: Lookup("gb18030")})
	if d.Encoding != Lookup("GBK") {
		t.Errorf("got %v", d.Encoding)
	}
}

func TestDetectConcurrent(t *testing.T) {
	done := make(chan bool)
	for i := range 4 {
		go func() {
			s := detectSamples[i*5%len(detectSamples)]
			b, _ := Lookup(s.enc).EncodeFile(nil, s.text, Fatal)
			for range 20 {
				Detect(b, nil)
			}
			done <- true
		}()
	}
	for range 4 {
		<-done
	}
}

// TestDetectRuleEdges pins rules of the detector that the other tests
// do not reach: each case fails when its rule is loosened.
func TestDetectRuleEdges(t *testing.T) {
	// E0 must be followed by A0..BF: "abc\xE0\x80" is an overlong
	// start, not a UTF-8 sequence cut by the end.
	if _, ok := validUTF8Prefix([]byte("abc\xE0\x80")); ok {
		t.Error(`validUTF8Prefix("abc\xE0\x80") = ok`)
	}
	if _, ok := validUTF8Prefix([]byte("abc\xE0\xA0")); !ok {
		t.Error(`validUTF8Prefix("abc\xE0\xA0") = not ok`)
	}
	// utf8.FullRune already sends the bad second bytes above away
	// before validUTF8Start sees them; check its own ranges directly.
	for p, want := range map[string]bool{
		"\xE0\x80": false, "\xE0\x9F": false, "\xE0\xA0": true,
		"\xED\x9F": true, "\xED\xA0": false,
		"\xF0\x8F": false, "\xF0\x90": true, "\xF4\x8F": true, "\xF4\x90": false,
		"\xC3": true, "\xC1": false, "\xF5": false,
	} {
		if got := validUTF8Start([]byte(p)); got != want {
			t.Errorf("validUTF8Start(%q) = %v", p, got)
		}
	}

	// UTF-16BE text with one zero byte at an odd offset (U+0100 is
	// 01 00): the zeros at even offsets still outnumber it more than
	// three to one, so it is big-endian.
	be := detectEncode(t, "UTF-16BE", "Hello \u0100 world, plain text here.\n")
	if d := Detect(be, nil); d.Encoding != UTF16BE {
		t.Errorf("UTF-16BE with one odd zero: %+v", d)
	}

	// Letters spread evenly over three script groups do not read as
	// UTF-16 text: the two largest groups must hold 80% of them.
	var mixed []byte
	for range 10 {
		for _, r := range "a\u00e9\u0430\u03b1 " { // Latin, Cyrillic, Greek
			mixed = append(mixed, byte(r), byte(r>>8))
		}
	}
	if e, _ := detectUTF16(mixed); e != nil {
		t.Errorf("three even script groups read as %v", e)
	}
	// Two groups are fine.
	var two []byte
	for range 10 {
		for _, r := range "a\u00e9\u0430 " {
			two = append(two, byte(r), byte(r>>8))
		}
	}
	if e, _ := detectUTF16(two); e != UTF16LE {
		t.Errorf("two script groups read as %v", e)
	}

	// ASCII and a cut sequence: neither sure UTF-8 nor zero.
	if d := Detect([]byte("abc\xC3"), nil); d.Encoding != UTF8 || d.Confidence != 0.5 {
		t.Errorf(`Detect("abc\xC3") = %+v`, d)
	}

	// A line cut by the budget is cut after an ASCII byte below '0', so
	// no legacy character is split.
	got := nonASCIILines([]byte("\xe9\xe9\xe9 \xe9\xe9\xe9\xe9\xe9\xe9\xe9\nx"), 10)
	if want := "\xe9\xe9\xe9 \n"; string(got) != want {
		t.Errorf("nonASCIILines = %q, want %q", got, want)
	}
}
