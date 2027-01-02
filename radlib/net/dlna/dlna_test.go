package dlna

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/net/download"
)

// fake is a media server and renderer in one, on loopback.
type fake struct {
	*httptest.Server
	mu    sync.Mutex
	calls []string // "Action body"

	description string                           // "" : the usual one
	result      func(action, body string) string // DIDL and counts; "" : a fault
	sink        string
}

const usualDescription = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
<device><deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType><friendlyName>Router</friendlyName>
<deviceList><device>
 <deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType><friendlyName>Films` + "\x1b[31m\u202e" + `
of mine</friendlyName><UDN>uuid:server</UDN><manufacturer>M</manufacturer><modelName>N</modelName><modelNumber>2</modelNumber>
 <iconList><icon><mimetype>image/png</mimetype><width>48</width><height>48</height><url>/icon.png</url></icon>
  <icon><url>http://example.com/track.png</url></icon></iconList>
 <serviceList><service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
  <controlURL>/cd</controlURL></service></serviceList>
</device><device>
 <deviceType>urn:schemas-upnp-org:device:MediaRenderer:2</deviceType><friendlyName>TV</friendlyName><UDN>uuid:tv</UDN>
 <serviceList>
  <service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><controlURL>av</controlURL></service>
  <service><serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType><controlURL>rc</controlURL><SCPDURL>/rc.xml</SCPDURL></service>
  <service><serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType><controlURL>cm</controlURL></service>
 </serviceList>
</device></deviceList>
</device></root>`

func newFake(t *testing.T) *fake {
	f := &fake{sink: "http-get:*:video/quicktime:*,http-get:*:audio/*:*,rtsp-rtp-udp:*:video/webm:*"}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/desc.xml":
		d := f.description
		if d == "" {
			d = usualDescription
		}
		io.WriteString(w, d)
		return
	case "/rc.xml":
		io.WriteString(w, `<scpd><serviceStateTable><stateVariable><name>Volume</name><allowedValueRange><minimum>0</minimum><maximum>50</maximum></allowedValueRange></stateVariable></serviceStateTable></scpd>`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	soap := r.Header.Get("Soapaction")
	kind, action, _ := strings.Cut(strings.Trim(soap, `"`), "#")
	f.mu.Lock()
	f.calls = append(f.calls, action+" "+string(body))
	f.mu.Unlock()
	var result string
	switch action {
	case "GetProtocolInfo":
		result = "<Source></Source><Sink>" + escape(f.sink) + "</Sink>"
	case "GetTransportInfo":
		result = "<CurrentTransportState>PAUSED_PLAYBACK</CurrentTransportState>"
	case "GetPositionInfo":
		result = "<RelTime>0:01:02.500</RelTime><TrackDuration>NOT_IMPLEMENTED</TrackDuration><TrackURI>x</TrackURI>"
	case "GetVolume":
		result = "<CurrentVolume>25</CurrentVolume>"
	case "GetMute":
		result = "<CurrentMute>1</CurrentMute>"
	case "Browse", "Search":
		if f.result != nil {
			result = f.result(action, string(body))
		}
		if result == "" {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `<s:Envelope xmlns:s="e"><s:Body><s:Fault><detail><UPnPError><errorCode>701</errorCode><errorDescription>No such object</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
			return
		}
	}
	fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:%sResponse xmlns:u="%s">%s</u:%[1]sResponse></s:Body></s:Envelope>`, action, kind, result)
}

// didl makes the results of a Browse.
func didl(total int, entries ...string) string {
	return fmt.Sprintf("<Result>%s</Result><NumberReturned>%d</NumberReturned><TotalMatches>%d</TotalMatches>",
		escape(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:sec="http://www.sec.co.kr/" xmlns:pv="http://www.pv.com/pvns/">`+strings.Join(entries, "")+`</DIDL-Lite>`),
		len(entries), total)
}

// ssdp answers searches on loopback with what answers gives.
func ssdp(t *testing.T, answers func(st string) []string) *Options {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Skip(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, st, ok := strings.Cut(string(buf[:n]), "\r\nST: ")
			if !ok || !strings.HasPrefix(string(buf[:n]), "M-SEARCH * HTTP/1.1\r\n") {
				continue
			}
			for _, location := range answers(strings.TrimSpace(st)) {
				fmt.Fprintf(datagram{c, from}, "HTTP/1.1 200 OK\r\nLocation: %s\r\nST: %s\r\n\r\n", location, strings.TrimSpace(st))
			}
		}
	}()
	t.Cleanup(func() { c.Close(); <-done })
	return &Options{Wait: 300 * time.Millisecond, group: c.LocalAddr().String(), local: []net.IP{net.IPv4(127, 0, 0, 1)}}
}

func TestFind(t *testing.T) {
	f := newFake(t)
	other := newFake(t)
	other.description = strings.NewReplacer("uuid:server", "uuid:other", "Films", "Archive", "uuid:tv", "uuid:tv").Replace(usualDescription)
	o := ssdp(t, func(string) []string {
		return []string{
			f.URL + "/desc.xml", other.URL + "/desc.xml",
			"http://192.168.1.1/desc.xml", // not the machine that answers
			"http://localhost:1/desc.xml", // a name
			f.URL + "/nothing",
			"file:///etc/passwd",
		}
	})
	found, err := Find(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range found.Servers {
		names = append(names, s.Name)
	}
	// The one TV answers at two addresses.
	if len(names) != 2 || len(found.Renderers) != 1 {
		t.Fatalf("servers %q, %d renderers", names, len(found.Renderers))
	}
	s := found.Servers[1]
	if s.Name != "Films [31m of mine" || s.Model != "N 2" || s.ID != "uuid:server" || s.Location != f.URL+"/desc.xml" {
		t.Errorf("%+v", s.Device)
	}
	if len(s.Icons) != 1 || s.Icons[0].URL != f.URL+"/icon.png" || s.Icons[0].Width != 48 {
		t.Errorf("icons %+v", s.Icons)
	}
}

// A device can't send commands elsewhere by a redirect, also with AnyHost.
func TestCommandsStay(t *testing.T) {
	var reached bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer elsewhere.Close()
	away := strings.Replace(elsewhere.URL, "127.0.0.1", "localhost", 1)
	f := newFake(t)
	f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cd" {
			http.Redirect(w, r, away, http.StatusTemporaryRedirect)
			return
		}
		f.serve(w, r)
	})
	s := openServer(t, f, &Options{AnyHost: true})
	if _, err := s.Browse(context.Background(), "", 0, 0); !errors.Is(err, ErrForeign) || reached {
		t.Error(err, reached)
	}
	// Files may be anywhere then.
	if _, err := s.Fetch(context.Background(), away, 0); err != nil || !reached {
		t.Error(err, reached)
	}
}

// The search as it goes over a real network, to a device that has joined
// SSDP's group on this computer. It needs a network that carries multicast, and
// a firewall that lets it.
func TestFindByMulticast(t *testing.T) {
	if os.Getenv("RADLIB_DLNA_MULTICAST") == "" {
		t.Skip("RADLIB_DLNA_MULTICAST is not set")
	}
	testutil.SkipIfNoLocalNetwork(t)
	group, _ := net.ResolveUDPAddr("udp4", ssdpGroup)
	c, err := net.ListenMulticastUDP("udp4", nil, group)
	if err != nil {
		t.Fatal(err)
	}
	hearOwn(c)
	h, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	web := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Replace(usualDescription, "Films", "Multicast test", 1))
	})}
	go web.Serve(h)
	defer web.Close()
	done := make(chan struct{})
	defer func() { c.Close(); <-done }()
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if !strings.HasPrefix(string(buf[:n]), "M-SEARCH ") {
				continue
			}
			t.Log("search from", from)
			fmt.Fprintf(datagram{c, from}, "HTTP/1.1 200 OK\r\nLocation: http://%s/desc.xml\r\n\r\n",
				net.JoinHostPort(from.IP.String(), strconv.Itoa(h.Addr().(*net.TCPAddr).Port)))
		}
	}()
	found, err := Find(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range found.Servers {
		if strings.HasPrefix(s.Name, "Multicast test") {
			return
		}
	}
	t.Fatalf("not found among %d servers", len(found.Servers))
}

func TestFindEndsWithContext(t *testing.T) {
	o := ssdp(t, func(string) []string { return nil })
	o.Wait = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Find(ctx, o); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Error("took", d)
	}
}

func TestAnswered(t *testing.T) {
	local := netip.MustParsePrefix("203.0.113.5/24")
	for _, c := range []struct {
		src, location string
		ok            bool
	}{
		{"192.168.1.2", "http://192.168.1.2:80/d", true},
		{"10.0.0.2", "https://10.0.0.2/d", true},
		{"169.254.1.2", "http://169.254.1.2/d", true},
		{"203.0.113.9", "http://203.0.113.9/d", true}, // on the network asked from
		{"8.8.8.8", "http://8.8.8.8/d", false},        // from outside
		{"192.168.1.2", "http://192.168.1.3/d", false},
		{"192.168.1.2", "http://127.0.0.1/d", false},
		{"192.168.1.2", "http://u@192.168.1.2/d", false},
		{"192.168.1.2", "ftp://192.168.1.2/d", false},
		{"192.168.1.2", "http://nas.local/d", false},
		{"192.168.1.2", "http://192.168.1.2/" + strings.Repeat("a", maxAddress), false},
	} {
		data := "HTTP/1.1 200 OK\r\nLOCATION: " + c.location + "\r\n\r\n"
		if got := answered([]byte(data), netip.MustParseAddr(c.src), local); (got != "") != c.ok {
			t.Errorf("%s says %.80s: %q", c.src, c.location, got)
		}
	}
	for _, bad := range []string{"", "NOTIFY * HTTP/1.1\r\n\r\n", "HTTP/1.1 404 No\r\nLocation: http://10.0.0.2/\r\n\r\n"} {
		if got := answered([]byte(bad), netip.MustParseAddr("10.0.0.2"), local); got != "" {
			t.Errorf("%q: %q", bad, got)
		}
	}
}

func openServer(t *testing.T, f *fake, o *Options) *Server {
	t.Helper()
	s, err := OpenServer(context.Background(), f.URL+"/desc.xml", o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBrowse(t *testing.T) {
	f := newFake(t)
	f.result = func(action, body string) string {
		return didl(0,
			`<container id="a&amp;b" parentID="0" childCount="3"><dc:title>Series</dc:title><upnp:class>object.container</upnp:class></container>`,
			`<item id="1" parentID="0"><dc:title>Film&#10;two</dc:title><upnp:class>object.item.videoItem.movie</upnp:class>`+
				`<dc:date>2001-02-03</dc:date><upnp:originalTrackNumber>4</upnp:originalTrackNumber>`+
				`<res protocolInfo="http-get:*:video/mpeg:DLNA.ORG_CI=1" resolution="1920x1080">/converted</res>`+
				`<res protocolInfo="http-get:*:video/x-matroska:*" duration="1:02:03.5" size="77" resolution="1280x720" nrAudioChannels="6" sampleFrequency="48000">/film.mkv</res>`+
				`<res protocolInfo="http-get:*:video/mp4:*">http://example.com/elsewhere.mp4</res>`+
				`<res protocolInfo="http-get:*:image/jpeg:DLNA.ORG_PN=JPEG_TN">/thumb.jpg</res>`+
				`<res protocolInfo="http-get:*:text/srt:*" pv:subtitleFileUri="/pv.srt">/a.srt</res>`+
				`<res protocolInfo="http-get:*:application/octet-stream:*">/b.ASS</res>`+
				`<sec:CaptionInfoEx sec:type="srt">/a.srt</sec:CaptionInfoEx>`+
				`<sec:CaptionInfo>file:///etc/passwd</sec:CaptionInfo></item>`,
			`<item id="2"><dc:title>Photo</dc:title><upnp:class>object.item.imageItem.photo</upnp:class>`+
				`<res protocolInfo="http-get:*:image/jpeg:*">/photo.jpg</res>`+
				`<res protocolInfo="http-get:*:image/jpeg:DLNA.ORG_PN=JPEG_TN">/small.jpg</res></item>`,
			`<item><dc:title>No ID</dc:title></item>`,
		)
	}
	s := openServer(t, f, nil)
	p, err := s.Browse(context.Background(), "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Entries) != 3 || p.Total != 0 {
		t.Fatalf("%+v", p)
	}
	folder, film, photo := p.Entries[0], p.Entries[1], p.Entries[2]
	if folder.Kind != Folder || folder.ID != "a&b" || folder.Children != 3 {
		t.Errorf("folder %+v", folder)
	}
	if film.Kind != Video || film.Title != "Film two" || film.Track != 4 || film.Date != "2001-02-03" || film.Children != -1 {
		t.Errorf("film %+v", film)
	}
	if film.Duration() != time.Hour+2*time.Minute+3*time.Second+500*time.Millisecond {
		t.Error("duration", film.Duration())
	}
	var media []string
	for _, m := range film.Media {
		media = append(media, strings.TrimPrefix(m.URL, f.URL))
	}
	if fmt.Sprint(media) != "[/film.mkv /converted]" || !film.Media[1].Converted {
		t.Error("media", media)
	}
	if m := film.Media[0]; m.Width != 1280 || m.Height != 720 || m.Size != 77 || m.Channels != 6 || m.SampleRate != 48000 || m.MIME != "video/x-matroska" {
		t.Errorf("%+v", m)
	}
	var subs []string
	for _, sub := range film.Subtitles {
		subs = append(subs, strings.TrimPrefix(sub.URL, f.URL))
	}
	if fmt.Sprint(subs) != "[/pv.srt /a.srt /b.ASS]" {
		t.Error("subtitles", subs)
	}
	if film.Cover != f.URL+"/thumb.jpg" {
		t.Error("cover", film.Cover)
	}
	if photo.Kind != Image || len(photo.Media) != 1 || photo.Cover != f.URL+"/small.jpg" {
		t.Errorf("photo %+v", photo)
	}

	// AnyHost takes what is elsewhere, but only files.
	s = openServer(t, f, &Options{AnyHost: true})
	p, err = s.Browse(context.Background(), "", 0, 0)
	if err != nil || len(p.Entries[1].Media) != 3 || len(s.Icons) != 2 {
		t.Error(p.Entries[1].Media, s.Icons, err)
	}
}

func TestSearchAndErrors(t *testing.T) {
	f := newFake(t)
	s := openServer(t, f, nil)
	_, err := s.Browse(context.Background(), `x"<y>`, 5, 5000)
	var e *Error
	if !errors.As(err, &e) || e.Code != 701 || !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	_, _ = s.Search(context.Background(), "", TitleContains(`a"b\`), 0, 0)
	if c := f.calls[0]; !strings.Contains(c, "<ObjectID>x&quot;&lt;y&gt;</ObjectID>") ||
		!strings.Contains(c, "<StartingIndex>5</StartingIndex><RequestedCount>1000</RequestedCount>") {
		t.Error(c)
	}
	if c := f.calls[1]; !strings.Contains(c, `<SearchCriteria>dc:title contains &quot;a\&quot;b\\&quot;</SearchCriteria>`) {
		t.Error(c)
	}
}

func TestAll(t *testing.T) {
	f := newFake(t)
	total := 5
	f.result = func(action, body string) string {
		_, after, _ := strings.Cut(body, "<StartingIndex>")
		start, _ := strconv.Atoi(after[:strings.Index(after, "<")])
		var items []string
		for i := start; i < min(start+2, 5); i++ { // fewer than asked for
			items = append(items, fmt.Sprintf(`<item id="%d"/>`, i))
		}
		return didl(total, items...)
	}
	s := openServer(t, f, nil)
	for _, total = range []int{5, 0} {
		var ids string
		for e, err := range s.All(context.Background(), "") {
			if err != nil {
				t.Fatal(err)
			}
			ids += e.ID
		}
		if ids != "01234" {
			t.Errorf("total %d: %q", total, ids)
		}
	}
}

// An entry with no usable ID is left out, and All goes on behind it all the
// same, also behind a whole part of such entries.
func TestAllPastEntriesWithoutID(t *testing.T) {
	f := newFake(t)
	items := []string{`<item id="a"/>`, `<item/>`, `<item id="b"/>`, `<item/>`, `<item id=""/>`, `<item id="c"/>`}
	f.result = func(action, body string) string {
		_, after, _ := strings.Cut(body, "<StartingIndex>")
		start, _ := strconv.Atoi(after[:strings.Index(after, "<")])
		start = min(start, len(items))
		return didl(len(items), items[start:min(start+2, len(items))]...)
	}
	s := openServer(t, f, nil)
	var ids string
	for e, err := range s.All(context.Background(), "") {
		if err != nil {
			t.Fatal(err)
		}
		ids += e.ID
	}
	if ids != "abc" {
		t.Errorf("All gives %q", ids)
	}
	if p, err := s.Browse(context.Background(), "", 2, 0); err != nil || p.Next != 4 || p.Total != 6 {
		t.Errorf("Browse from 2: next %d of %d, %v", p.Next, p.Total, err)
	}
}

func TestStaysOnTheDevice(t *testing.T) {
	var reached bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer elsewhere.Close()
	// Loopback by another name is another host to the guard.
	away := strings.Replace(elsewhere.URL, "127.0.0.1", "localhost", 1)
	f := newFake(t)
	s := openServer(t, f, nil)
	if _, err := s.Fetch(context.Background(), away, 0); !errors.Is(err, ErrForeign) {
		t.Error(err)
	}
	redirect := httptest.NewServer(http.RedirectHandler(away, http.StatusFound))
	defer redirect.Close()
	if _, err := s.Fetch(context.Background(), redirect.URL, 0); !errors.Is(err, ErrForeign) {
		t.Error(err)
	}
	if reached {
		t.Error("reached the other host")
	}
	if _, err := s.Fetch(context.Background(), f.URL+"/desc.xml", 10); !errors.Is(err, ErrTooLarge) {
		t.Error(err)
	}

	// Commands are never sent elsewhere.
	f.description = strings.ReplaceAll(usualDescription, "<controlURL>/cd</controlURL>", "<controlURL>"+away+"/cd</controlURL>")
	if _, err := OpenServer(context.Background(), f.URL+"/desc.xml", &Options{AnyHost: true}); !errors.Is(err, ErrNotDevice) {
		t.Error(err)
	}
	// A type with more in it than a type is not sent in a header.
	f.description = strings.ReplaceAll(usualDescription, "ContentDirectory:1", `ContentDirectory:1"&lt;x`)
	if _, err := OpenServer(context.Background(), f.URL+"/desc.xml", nil); !errors.Is(err, ErrNotDevice) {
		t.Error(err)
	}
	if _, err := OpenServer(context.Background(), "ftp://127.0.0.1/", nil); !errors.Is(err, ErrForeign) {
		t.Error(err)
	}
}

// A file smaller than a block, from a server that refuses a range past its end
// as MiniDLNA does, can still be read in parts.
func TestRangePastTheEnd(t *testing.T) {
	data := strings.Repeat("abcdefgh", 100)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var from, to int
		if n, _ := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &from, &to); n == 2 && to >= len(data) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		http.ServeContent(w, r, "f", time.Time{}, strings.NewReader(data))
	}))
	defer files.Close()
	s := openServer(t, newFake(t), nil)
	r, err := download.NewReader(context.Background(), files.URL, &download.ReaderOptions{Client: s.Client(), BlockSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := io.ReadAll(io.NewSectionReader(r, 0, r.Size()))
	if err != nil || string(got) != data {
		t.Fatal(len(got), err)
	}
}

// A device's name leads only where it did when the device was opened.
func TestNameIsPinned(t *testing.T) {
	f := newFake(t)
	at, err := url.Parse(f.URL)
	if err != nil {
		t.Fatal(err)
	}
	ips := []net.IPAddr{{IP: net.ParseIP(at.Hostname())}}
	// No look-up knows this name: only the pinned address can answer.
	address := "http://nas.invalid:" + at.Port() + "/desc.xml"
	for _, anyHost := range []bool{false, true} {
		c := &http.Client{Transport: pinned("nas.invalid", ips, anyHost)}
		if _, err := get(context.Background(), c, address, maxDescription); err != nil {
			t.Error(err)
		}
	}
	c := &http.Client{Transport: pinned("nas.invalid", nil, false)}
	if _, err := get(context.Background(), c, address, maxDescription); !errors.Is(err, ErrForeign) {
		t.Error(err)
	}
	s, err := OpenServer(context.Background(), "http://localhost:"+at.Port()+"/desc.xml", nil)
	if err != nil || s.Name == "" {
		t.Fatal(err)
	}
}

// A search that can't be sent says so.
func TestFindCantSend(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs a send that fails: Linux refuses port 0")
	}
	o := &Options{Wait: 50 * time.Millisecond, group: "127.0.0.1:0", local: []net.IP{net.IPv4(127, 0, 0, 1)}}
	if _, err := Find(context.Background(), o); err == nil {
		t.Error("no error")
	}
}

func TestRenderer(t *testing.T) {
	f := newFake(t)
	r, err := OpenRenderer(context.Background(), f.URL+"/desc.xml", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	film := Entry{ID: "7", Title: `A <"film">`, Kind: Video, Cover: "http://c/x.jpg",
		Media: []Resource{
			{URL: "http://s/a.mkv", MIME: "video/x-matroska"},
			{URL: "http://s/b.mp4?x=1&y=2", MIME: "video/mp4", Duration: 90 * time.Minute, Size: 9},
		},
		Subtitles: []Subtitle{{URL: "http://s/b.srt"}},
	}
	if err := r.Load(ctx, film); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	// video/quicktime stands for MP4.
	if !strings.HasPrefix(last, "SetAVTransportURI ") || !strings.Contains(last, "<CurrentURI>http://s/b.mp4?x=1&amp;y=2</CurrentURI>") {
		t.Fatal(last)
	}
	sent, err := parseXML([]byte(last[strings.Index(last, "<"):]))
	if err != nil {
		t.Fatal(err)
	}
	meta, err := parseXML([]byte(sent.child("Body").child("SetAVTransportURI").value("CurrentURIMetaData")))
	if err != nil {
		t.Fatal(err)
	}
	item := meta.child("item")
	if item.value("title") != film.Title || item.value("CaptionInfoEx") != "http://s/b.srt" || item.value("res") != "http://s/b.mp4?x=1&y=2" ||
		item.child("res").at("duration") != "1:30:00" || item.value("class") != "object.item.videoItem" {
		t.Errorf("%s", last)
	}
	f.sink = ""
	if err := r.Load(ctx, film); err != nil || !strings.Contains(f.calls[len(f.calls)-1], "http://s/a.mkv") {
		t.Error("without a list, the best", err)
	}
	if err := r.Load(ctx, Entry{}); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Error(err)
	}

	f.calls = nil
	for _, err := range []error{r.Play(ctx), r.Pause(ctx), r.Seek(ctx, time.Hour+61*time.Second), r.Stop(ctx),
		r.SetVolume(ctx, 0.5), r.SetVolume(ctx, 7), r.SetMuted(ctx, true)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	all := strings.Join(f.calls, "\n")
	for _, want := range []string{"<Speed>1</Speed>", "<Target>1:01:01</Target>", "<DesiredVolume>25</DesiredVolume>",
		"<DesiredVolume>50</DesiredVolume>", "<DesiredMute>1</DesiredMute>"} {
		if !strings.Contains(all, want) {
			t.Error("missing", want)
		}
	}
	st, err := r.Status(ctx)
	if err != nil || st != (Status{State: Paused, Position: 62*time.Second + 500*time.Millisecond, URL: "x"}) {
		t.Error(st, err)
	}
	if v, err := r.Volume(ctx); v != 0.5 || err != nil {
		t.Error(v, err)
	}
	if m, err := r.Muted(ctx); !m || err != nil {
		t.Error(m, err)
	}
	if got, _ := r.Accepts(ctx); len(got) != 0 {
		t.Error(got)
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"0:00:05":         5 * time.Second,
		"12:34:56.25":     12*time.Hour + 34*time.Minute + 56250*time.Millisecond,
		"0:00:01.1/2":     1500 * time.Millisecond,
		"":                0,
		"NOT_IMPLEMENTED": 0,
		"-1:00:00":        0,
		"0:61:00":         0,
		"999999999:00:00": 0,
		"0:00:01.9/0":     time.Second,
		"0:00:01.NaN":     time.Second,
		"00:01:00":        time.Minute,
		"1:00":            0,
	} {
		if got := parseDuration(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

func TestXMLLimits(t *testing.T) {
	for name, doc := range map[string]string{
		"deep":  strings.Repeat("<a>", 100) + strings.Repeat("</a>", 100),
		"many":  "<a>" + strings.Repeat("<b/>", maxNodes+1) + "</a>",
		"attrs": "<a " + manyAttrs(maxAttrs+1) + "/>",
	} {
		if _, err := parseXML([]byte(doc)); !errors.Is(err, ErrTooLarge) {
			t.Error(name, err)
		}
	}
	for _, doc := range []string{"", "x", "<a>", "<a></b>",
		`<!DOCTYPE a [<!ENTITY x "yyyy">]><a>&x;</a>`} {
		if _, err := parseXML([]byte(doc)); err == nil {
			t.Errorf("%q read", doc)
		}
	}
	// A control character from a file name doesn't lose the document.
	if n, err := parseXML([]byte("<a>x\x01y\xff</a>")); err != nil || string(n.text) != "x y\uFFFD" {
		t.Error(n, err)
	}
	if got := clean(strings.Repeat("é", maxText)); len(got) > maxText || !strings.HasSuffix(got, "é") {
		t.Error(len(got))
	}
}

func manyAttrs(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `a%d="" `, i)
	}
	return b.String()
}

func FuzzEntries(f *testing.F) {
	f.Add(`<DIDL-Lite><item id="1"><title>a</title><res protocolInfo="http-get:*:video/mp4:*" duration="0:00:01.1/2" resolution="1x1">a.mp4</res></item><container id="2" childCount="x"/></DIDL-Lite>`)
	base, _ := url.Parse("http://10.0.0.1/c")
	s := &Server{Device: Device{guard: &guard{hosts: map[string]bool{"10.0.0.1": true}}}}
	f.Fuzz(func(t *testing.T, doc string) {
		list, _, err := s.entries(base, doc)
		if err != nil {
			return
		}
		for _, e := range list {
			for _, m := range e.Media {
				if u, err := url.Parse(m.URL); err != nil || u.Hostname() != "10.0.0.1" {
					t.Fatalf("media %q", m.URL)
				}
				_ = metadata(e, m)
			}
		}
	})
}

func FuzzAnswered(f *testing.F) {
	f.Add([]byte("HTTP/1.1 200 OK\r\nLocation: http://10.0.0.1/\r\n\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		answered(data, netip.MustParseAddr("10.0.0.1"), netip.MustParsePrefix("10.0.0.2/24"))
	})
}
