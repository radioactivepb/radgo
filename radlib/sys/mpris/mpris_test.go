package mpris

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// startBus runs a private session bus for the test, one that starts no
// services (#187), and points DBUS_SESSION_BUS_ADDRESS at it.
func startBus(t *testing.T) {
	t.Helper()
	testutil.StartBus(t, testutil.SessionBusEnv)
}

// recorder collects callback invocations.
type recorder struct {
	mu    sync.Mutex
	calls []string
	ch    chan string
}

func newRecorder() *recorder { return &recorder{ch: make(chan string, 64)} }

func (r *recorder) add(s string) {
	r.mu.Lock()
	r.calls = append(r.calls, s)
	r.mu.Unlock()
	r.ch <- s
}

func (r *recorder) fn(s string) func() { return func() { r.add(s) } }

func (r *recorder) want(t *testing.T, s string) {
	t.Helper()
	select {
	case got := <-r.ch:
		if got != s {
			t.Fatalf("callback %q, want %q", got, s)
		}
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatalf("no callback, want %q", s)
	}
}

// none checks that no callback ran: a Ping round trip after the calls
// makes sure the player's handlers have run.
func (r *recorder) none(t *testing.T, c *dbus.Client, name string) {
	t.Helper()
	if _, err := c.Call(context.Background(), name, ObjectPath, "org.freedesktop.DBus.Peer", "Ping", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-r.ch:
		t.Fatalf("unexpected callback %q", got)
	default:
	}
}

func controller(t *testing.T) *dbus.Client {
	t.Helper()
	c, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func fullOptions(r *recorder) *Options {
	return &Options{
		Identity:            "Test Player",
		DesktopEntry:        "org.example.Test",
		SupportedURISchemes: []string{"https"},
		SupportedMIMETypes:  []string{"audio/mpeg"},
		OnRaise:             r.fn("raise"),
		OnQuit:              r.fn("quit"),
		OnPlay:              r.fn("play"),
		OnPause:             r.fn("pause"),
		OnPlayPause:         r.fn("playpause"),
		OnStop:              r.fn("stop"),
		OnNext:              r.fn("next"),
		OnPrevious:          r.fn("previous"),
		OnSetPosition: func(id string, pos time.Duration) {
			r.add("setpos " + id + " " + pos.String())
		},
		OnOpenURI: func(uri string) error {
			if strings.Contains(uri, "bad") {
				return errors.New("cannot open")
			}
			if strings.Contains(uri, "denied") {
				return &dbus.CallError{Name: "org.freedesktop.DBus.Error.AccessDenied", Message: "no"}
			}
			r.add("open " + uri)
			return nil
		},
		OnVolume:  func(v float64) error { r.add("volume"); return nil },
		OnShuffle: func(b bool) error { r.add("shuffle"); return nil },
		OnLoop:    func(l Loop) error { r.add("loop " + string(l)); return nil },
	}
}

func TestProperties(t *testing.T) {
	startBus(t)
	r := newRecorder()
	p, err := New(context.Background(), "test", fullOptions(r))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.BusName() != "org.mpris.MediaPlayer2.test" {
		t.Fatal(p.BusName())
	}
	c := controller(t)
	ctx := context.Background()

	root, err := c.GetAllProperties(ctx, p.BusName(), ObjectPath, rootIface)
	if err != nil {
		t.Fatal(err)
	}
	wantRoot := map[string]any{
		"CanQuit": true, "CanRaise": true, "HasTrackList": false,
		"Identity": "Test Player", "DesktopEntry": "org.example.Test",
		"SupportedUriSchemes": []string{"https"}, "SupportedMimeTypes": []string{"audio/mpeg"},
	}
	if !reflect.DeepEqual(root, wantRoot) {
		t.Fatalf("root properties\n got %v\nwant %v", root, wantRoot)
	}

	pl, err := c.GetAllProperties(ctx, p.BusName(), ObjectPath, playerIface)
	if err != nil {
		t.Fatal(err)
	}
	wantPlayer := map[string]any{
		"PlaybackStatus": "Stopped", "LoopStatus": "None", "Rate": 1.0, "Shuffle": false,
		"Metadata": map[string]any{"mpris:trackid": NoTrack}, "Volume": 1.0, "Position": int64(0),
		"MinimumRate": 1.0, "MaximumRate": 1.0, "CanGoNext": true, "CanGoPrevious": true,
		"CanPlay": true, "CanPause": true, "CanSeek": true, "CanControl": true,
	}
	if !reflect.DeepEqual(pl, wantPlayer) {
		t.Fatalf("player properties\n got %v\nwant %v", pl, wantPlayer)
	}

	if err := p.SetMetadata(Metadata{
		TrackID: "a/b 1", Title: "Song", Album: "Album", Artists: []string{"Band"},
		AlbumArtists: []string{"Band"}, Length: 3 * time.Second, ArtURL: "file:///a.png",
		URL: "https://example.com/1", TrackNumber: 2, DiscNumber: 1,
		Extra: map[string]any{"xesam:genre": []string{"Rock"}},
	}); err != nil {
		t.Fatal(err)
	}
	md, err := c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Metadata")
	if err != nil {
		t.Fatal(err)
	}
	wantMD := map[string]any{
		"mpris:trackid": "/test/track/a_2fb_201", "mpris:length": int64(3_000_000),
		"xesam:title": "Song", "xesam:album": "Album", "xesam:artist": []string{"Band"},
		"xesam:albumArtist": []string{"Band"}, "mpris:artUrl": "file:///a.png",
		"xesam:url": "https://example.com/1", "xesam:trackNumber": int32(2),
		"xesam:discNumber": int32(1), "xesam:genre": []string{"Rock"},
	}
	if !reflect.DeepEqual(md, wantMD) {
		t.Fatalf("metadata\n got %v\nwant %v", md, wantMD)
	}

	// A new track replaces all of the old metadata.
	p.SetMetadata(Metadata{TrackID: "2", Title: "Other"})
	md, _ = c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Metadata")
	if want := map[string]any{"mpris:trackid": "/test/track/2", "xesam:title": "Other"}; !reflect.DeepEqual(md, want) {
		t.Fatalf("metadata after replace: %v", md)
	}

	p.SetPosition(1500 * time.Millisecond)
	pos, _ := c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Position")
	if pos != int64(1_500_000) {
		t.Fatalf("position %v", pos)
	}

	// Introspection lists both interfaces and the Seeked signal.
	vs, err := c.Call(ctx, p.BusName(), ObjectPath, "org.freedesktop.DBus.Introspectable", "Introspect", "")
	if err != nil {
		t.Fatal(err)
	}
	xml := vs[0].(string)
	for _, s := range []string{rootIface, playerIface, `"Seeked"`, `"SetPosition"`} {
		if !strings.Contains(xml, s) {
			t.Errorf("introspection lacks %s", s)
		}
	}
}

func TestMethods(t *testing.T) {
	startBus(t)
	r := newRecorder()
	p, err := New(context.Background(), "test", fullOptions(r))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	ctx := context.Background()
	call := func(iface, member, sig string, args ...any) error {
		_, err := c.Call(ctx, p.BusName(), ObjectPath, iface, member, sig, args...)
		return err
	}
	for _, m := range []struct{ iface, member, want string }{
		{rootIface, "Raise", "raise"}, {rootIface, "Quit", "quit"},
		{playerIface, "Play", "play"}, {playerIface, "Pause", "pause"},
		{playerIface, "PlayPause", "playpause"}, {playerIface, "Stop", "stop"},
		{playerIface, "Next", "next"}, {playerIface, "Previous", "previous"},
	} {
		if err := call(m.iface, m.member, ""); err != nil {
			t.Fatal(m.member, err)
		}
		r.want(t, m.want)
	}

	// SetPosition: only for the current track, within its length.
	p.SetMetadata(Metadata{TrackID: "t1", Length: 10 * time.Second})
	if err := call(playerIface, "SetPosition", "ox", "/test/track/t1", int64(2_000_000)); err != nil {
		t.Fatal(err)
	}
	r.want(t, "setpos t1 2s")
	call(playerIface, "SetPosition", "ox", "/test/track/other", int64(2_000_000))
	call(playerIface, "SetPosition", "ox", "/test/track/t1", int64(-1))
	call(playerIface, "SetPosition", "ox", "/test/track/t1", int64(11_000_000))
	call(playerIface, "SetPosition", "ox", NoTrack, int64(0))
	r.none(t, c, p.BusName())

	// Seek without OnSeek becomes SetPosition from the reported position.
	p.SetPosition(5 * time.Second)
	call(playerIface, "Seek", "x", int64(1_000_000))
	r.want(t, "setpos t1 6s")
	call(playerIface, "Seek", "x", int64(-60_000_000))
	r.want(t, "setpos t1 0s")
	call(playerIface, "Seek", "x", int64(math.MaxInt64))
	r.want(t, "next") // past the end
	call(playerIface, "Seek", "x", int64(math.MinInt64))
	r.want(t, "setpos t1 0s")

	// OpenUri checks the scheme and passes errors back.
	if err := call(playerIface, "OpenUri", "s", "https://example.com/x"); err != nil {
		t.Fatal(err)
	}
	r.want(t, "open https://example.com/x")
	if err := call(playerIface, "OpenUri", "s", "ftp://example.com/x"); err == nil {
		t.Fatal("ftp accepted")
	}
	if err := call(playerIface, "OpenUri", "s", "https://bad"); err == nil || !strings.Contains(err.Error(), "cannot open") {
		t.Fatalf("OnOpenURI error not passed back: %v", err)
	}
	var ce *dbus.CallError
	if err := call(playerIface, "OpenUri", "s", "https://denied"); !errors.As(err, &ce) || ce.Name != "org.freedesktop.DBus.Error.AccessDenied" {
		t.Fatalf("OnOpenURI CallError not sent as it is: %v", err)
	}

	// Writable properties call back and take the value.
	if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Volume", dbus.Variant{Sig: "d", Value: -0.5}); err != nil {
		t.Fatal(err)
	}
	r.want(t, "volume")
	if v, _ := c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Volume"); v != 0.0 {
		t.Fatalf("volume %v, want 0", v)
	}
	if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Volume", dbus.Variant{Sig: "d", Value: math.NaN()}); err == nil {
		t.Fatal("NaN volume accepted")
	}
	if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Shuffle", dbus.Variant{Sig: "b", Value: true}); err != nil {
		t.Fatal(err)
	}
	r.want(t, "shuffle")
	if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, "LoopStatus", dbus.Variant{Sig: "s", Value: "Track"}); err != nil {
		t.Fatal(err)
	}
	r.want(t, "loop Track")
	if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, "LoopStatus", dbus.Variant{Sig: "s", Value: "Sometimes"}); err == nil {
		t.Fatal("bad loop accepted")
	}
	if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Volume", dbus.Variant{Sig: "s", Value: "loud"}); err == nil {
		t.Fatal("string volume accepted")
	}
	// Read-only properties stay read-only.
	if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Rate", dbus.Variant{Sig: "d", Value: 2.0}); err == nil {
		t.Fatal("Rate set")
	}

	// A capability turned off ignores its method.
	p.SetCanGoNext(false)
	call(playerIface, "Next", "")
	r.none(t, c, p.BusName())
	p.SetCanGoNext(true)
	call(playerIface, "Next", "")
	r.want(t, "next")
}

func TestSignals(t *testing.T) {
	startBus(t)
	p, err := New(context.Background(), "sig", &Options{OnNext: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	got := make(chan *dbus.Message, 16)
	cancel, err := c.Subscribe(context.Background(), dbus.Match{Sender: p.BusName(), Path: ObjectPath}, func(m *dbus.Message) { got <- m })
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	next := func() (string, []any) {
		t.Helper()
		select {
		case m := <-got:
			vs, err := m.Values()
			if err != nil {
				t.Fatal(err)
			}
			return m.Member, vs
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Fatal("no signal")
		}
		return "", nil
	}
	changed := func(prop string, want any) {
		t.Helper()
		member, vs := next()
		if member != "PropertiesChanged" || vs[0] != playerIface {
			t.Fatalf("got %s %v", member, vs)
		}
		ch := vs[1].(map[string]any)
		if len(ch) != 1 || !reflect.DeepEqual(ch[prop], want) {
			t.Fatalf("changed %v, want %s=%v", ch, prop, want)
		}
	}

	p.SetStatus(Playing)
	changed("PlaybackStatus", "Playing")
	p.SetStatus(Playing) // unchanged: no signal
	p.SetVolume(0.5)
	changed("Volume", 0.5)
	p.SetShuffle(true)
	changed("Shuffle", true)
	p.SetLoop(LoopPlaylist)
	changed("LoopStatus", "Playlist")
	p.SetCanGoNext(false)
	changed("CanGoNext", false)
	p.SetCanGoPrevious(false) // no OnPrevious: stays false, no signal
	p.SetMetadata(Metadata{TrackID: "x"})
	changed("Metadata", map[string]any{"mpris:trackid": "/sig/track/x"})
	p.Seeked(2 * time.Second)
	if member, vs := next(); member != "Seeked" || vs[0] != int64(2_000_000) {
		t.Fatalf("got %s %v", member, vs)
	}

	if err := p.SetStatus("Rewinding"); !errors.Is(err, ErrInvalidValue) {
		t.Fatal(err)
	}
	if err := p.SetLoop("Forever"); !errors.Is(err, ErrInvalidValue) {
		t.Fatal(err)
	}
	if err := p.SetVolume(math.NaN()); !errors.Is(err, ErrInvalidValue) {
		t.Fatal(err)
	}
}

func TestCapabilitiesFollowCallbacks(t *testing.T) {
	startBus(t)
	p, err := New(context.Background(), "bare", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	ctx := context.Background()
	pl, err := c.GetAllProperties(ctx, p.BusName(), ObjectPath, playerIface)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"CanGoNext", "CanGoPrevious", "CanPlay", "CanPause", "CanSeek", "CanControl"} {
		if pl[k] != false {
			t.Errorf("%s = %v, want false", k, pl[k])
		}
	}
	root, _ := c.GetAllProperties(ctx, p.BusName(), ObjectPath, rootIface)
	if root["Identity"] != "bare" || root["CanRaise"] != false {
		t.Errorf("root %v", root)
	}
	if _, ok := root["DesktopEntry"]; ok {
		t.Error("empty DesktopEntry exported")
	}
	if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Volume", dbus.Variant{Sig: "d", Value: 0.3}); err == nil {
		t.Error("Volume writable without OnVolume")
	}
	if _, err := c.Call(ctx, p.BusName(), ObjectPath, playerIface, "OpenUri", "s", "https://x"); err == nil {
		t.Error("OpenUri accepted without OnOpenURI")
	}
	// Methods without callbacks succeed and do nothing.
	for _, m := range []string{"Play", "Pause", "PlayPause", "Stop", "Next", "Previous"} {
		if _, err := c.Call(ctx, p.BusName(), ObjectPath, playerIface, m, ""); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	if _, err := c.Call(ctx, p.BusName(), ObjectPath, rootIface, "Raise", ""); err != nil {
		t.Error(err)
	}
}

func TestPlayPauseOnly(t *testing.T) {
	startBus(t)
	r := newRecorder()
	p, err := New(context.Background(), "pp", &Options{OnPlayPause: r.fn("toggle")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	call := func(m string) {
		if _, err := c.Call(context.Background(), p.BusName(), ObjectPath, playerIface, m, ""); err != nil {
			t.Fatal(err)
		}
	}
	call("Pause") // stopped: nothing to pause
	r.none(t, c, p.BusName())
	call("Play")
	r.want(t, "toggle")
	p.SetStatus(Playing)
	call("Play") // already playing
	r.none(t, c, p.BusName())
	call("Pause")
	r.want(t, "toggle")
}

func TestPlayPauseFromPlayAndPause(t *testing.T) {
	startBus(t)
	r := newRecorder()
	p, err := New(context.Background(), "pp2", &Options{OnPlay: r.fn("play"), OnPause: r.fn("pause")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	c.Call(context.Background(), p.BusName(), ObjectPath, playerIface, "PlayPause", "")
	r.want(t, "play")
	p.SetStatus(Playing)
	c.Call(context.Background(), p.BusName(), ObjectPath, playerIface, "PlayPause", "")
	r.want(t, "pause")
}

func TestOnSeek(t *testing.T) {
	startBus(t)
	got := make(chan time.Duration, 4)
	p, err := New(context.Background(), "seek", &Options{OnSeek: func(d time.Duration) { got <- d }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	c.Call(context.Background(), p.BusName(), ObjectPath, playerIface, "Seek", "x", int64(-2_500_000))
	if d := <-got; d != -2500*time.Millisecond {
		t.Fatal(d)
	}
}

func TestNames(t *testing.T) {
	startBus(t)
	ctx := context.Background()
	for _, n := range []string{"", "a..b", "1abc", "a.1b", "has space", "dot.", "ü"} {
		if _, err := New(ctx, n, nil); !errors.Is(err, ErrInvalidName) {
			t.Errorf("New(%q): %v", n, err)
		}
	}
	p, err := New(ctx, "dup-name.x", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, "dup-name.x", nil); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("second New: %v", err)
	}
	p.SetMetadata(Metadata{TrackID: "z"})
	c := controller(t)
	md, _ := c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Metadata")
	if id := md.(map[string]any)["mpris:trackid"]; id != "/dup_name/x/track/z" {
		t.Fatal(id)
	}
	u, err := New(ctx, "dup-name.x", &Options{Unique: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := "org.mpris.MediaPlayer2.dup-name.x.instance" + itoa(os.Getpid()); u.BusName() != want {
		t.Fatal(u.BusName())
	}
	u.Close()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal("second Close:", err)
	}
	if err := p.SetStatus(Playing); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := p.Seeked(0); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	// The name is free again.
	q, err := New(ctx, "dup-name.x", nil)
	if err != nil {
		t.Fatal(err)
	}
	q.Close()
}

func TestSharedBus(t *testing.T) {
	startBus(t)
	ctx := context.Background()
	bus := controller(t)
	p, err := New(ctx, "shared", &Options{Bus: bus})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	// The bus stays open and the name is released.
	has, err := bus.NameHasOwner(ctx, "org.mpris.MediaPlayer2.shared")
	if err != nil || has {
		t.Fatalf("name still owned (%v) or bus closed: %v", has, err)
	}
}

func TestUnavailable(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "none"))
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	if _, err := New(ctx, "x", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func TestDuration(t *testing.T) {
	for _, c := range []struct {
		us   int64
		want time.Duration
	}{
		{0, 0}, {1, time.Microsecond}, {-1, -time.Microsecond},
		{math.MaxInt64, math.MaxInt64}, {math.MinInt64, math.MinInt64},
	} {
		if got := duration(c.us); got != c.want {
			t.Errorf("duration(%d) = %v, want %v", c.us, got, c.want)
		}
	}
}

// FuzzTrackPath checks that every track ID gives a valid object path and
// that different IDs give different paths.
func FuzzTrackPath(f *testing.F) {
	f.Add("1440833098", "a/b")
	f.Add("_2f", "/")
	f.Add("", "x")
	f.Fuzz(func(t *testing.T, a, b string) {
		pa, pb := trackPath("/p/track/", a), trackPath("/p/track/", b)
		if (a == b) != (pa == pb) {
			t.Fatalf("%q -> %s, %q -> %s", a, pa, b, pb)
		}
		if a == "" {
			if pa != NoTrack {
				t.Fatal(pa)
			}
			return
		}
		el := strings.TrimPrefix(pa, "/p/track/")
		if el == "" || strings.Trim(el, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") != "" {
			t.Fatalf("invalid path element %q", el)
		}
	})
}

// TestResendAfterFailedSend checks that a value whose PropertiesChanged
// could not be sent is sent when it is set again.
func TestResendAfterFailedSend(t *testing.T) {
	startBus(t)
	ctx := context.Background()
	p, err := New(ctx, "resend", &Options{OnNext: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	got := make(chan map[string]any, 16)
	cancel, err := c.Subscribe(ctx, dbus.Match{Sender: p.BusName(), Path: ObjectPath, Member: "PropertiesChanged"}, func(m *dbus.Message) {
		if vs, err := m.Values(); err == nil {
			got <- vs[1].(map[string]any)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	closed, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	for _, tc := range []struct {
		prop string
		want any
		set  func() error
	}{
		{"PlaybackStatus", "Playing", func() error { return p.SetStatus(Playing) }},
		{"Volume", 0.5, func() error { return p.SetVolume(0.5) }},
		{"Shuffle", true, func() error { return p.SetShuffle(true) }},
		{"LoopStatus", "Track", func() error { return p.SetLoop(LoopTrack) }},
		{"CanGoNext", false, func() error { return p.SetCanGoNext(false) }},
	} {
		bus := p.bus
		p.bus = closed
		err := tc.set()
		p.bus = bus
		if err == nil {
			t.Fatalf("%s: no error on a closed bus", tc.prop)
		}
		for range 2 { // the second is unchanged and sends nothing
			if err := tc.set(); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case m := <-got:
			if len(m) != 1 || m[tc.prop] != tc.want {
				t.Errorf("signal %v, want %s %v", m, tc.prop, tc.want)
			}
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Errorf("%s: no signal for the retry", tc.prop)
		}
	}
	if err := p.SetStatus(Paused); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m["PlaybackStatus"] != "Paused" {
		t.Errorf("an unchanged value was sent again: %v", m)
	}
}

// TestRefusedChange checks that OnVolume, OnShuffle and OnLoop
// can refuse the desktop's change.
func TestRefusedChange(t *testing.T) {
	startBus(t)
	ctx := context.Background()
	var refuse atomic.Bool
	answer := func() error {
		if refuse.Load() {
			return errors.New("not now")
		}
		return nil
	}
	p, err := New(ctx, "refuse", &Options{
		OnVolume:  func(float64) error { return answer() },
		OnShuffle: func(bool) error { return answer() },
		OnLoop:    func(Loop) error { return answer() },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	if v, _ := c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, "CanControl"); v != true {
		t.Errorf("CanControl %v", v)
	}
	for _, tc := range []struct {
		prop     string
		from, to any
		sig      string
	}{{"Volume", 1.0, 0.25, "d"}, {"Shuffle", false, true, "b"}, {"LoopStatus", "None", "Track", "s"}} {
		for _, no := range []bool{true, false} {
			refuse.Store(no)
			err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, tc.prop, dbus.Variant{Sig: tc.sig, Value: tc.to})
			want := tc.to
			if no {
				want = tc.from
				var ce *dbus.CallError
				if !errors.As(err, &ce) || ce.Name != dbus.ErrNameFailed || ce.Message != "not now" {
					t.Errorf("%s refused: %v", tc.prop, err)
				}
			} else if err != nil {
				t.Errorf("%s: %v", tc.prop, err)
			}
			if v, _ := c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, tc.prop); v != want {
				t.Errorf("%s is %v, want %v (refused: %v)", tc.prop, v, want, no)
			}
		}
	}
}

// A value the callback sets itself is not overwritten by the desktop's,
// also when the property had that value already.
func TestCallbackSetsValue(t *testing.T) {
	startBus(t)
	ctx := context.Background()
	var player atomic.Pointer[Player]
	p, err := New(ctx, "clamp", &Options{
		OnVolume: func(v float64) error {
			if v > 1 {
				return player.Load().SetVolume(1)
			}
			return player.Load().SetShuffle(false) // another property's setter does not count
		},
		OnShuffle: func(bool) error { return player.Load().SetShuffle(false) },
		OnLoop:    func(Loop) error { return player.Load().SetLoop(LoopPlaylist) },
	})
	if err != nil {
		t.Fatal(err)
	}
	player.Store(p)
	defer p.Close()
	c := controller(t)
	for _, tc := range []struct {
		prop, sig string
		to, want  any
	}{
		{"Volume", "d", 1.5, 1.0}, // unchanged by the clamp
		{"Volume", "d", 0.5, 0.5},
		{"Volume", "d", 1.5, 1.0}, // changed by the clamp
		{"Shuffle", "b", true, false},
		{"LoopStatus", "s", "Track", "Playlist"},
	} {
		if err := c.SetProperty(ctx, p.BusName(), ObjectPath, playerIface, tc.prop, dbus.Variant{Sig: tc.sig, Value: tc.to}); err != nil {
			t.Fatalf("%s: %v", tc.prop, err)
		}
		if v, _ := c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, tc.prop); v != tc.want {
			t.Errorf("%s set to %v is %v, want %v", tc.prop, tc.to, v, tc.want)
		}
	}
}

// A New that cannot have the name closes the connection it opened.
func TestNameTakenClosesConnection(t *testing.T) {
	startBus(t)
	ctx := context.Background()
	c := controller(t)
	connections := func() (n int) {
		t.Helper()
		vs, err := c.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "ListNames", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range vs[0].([]string) {
			if strings.HasPrefix(name, ":") {
				n++
			}
		}
		return n
	}
	p, err := New(ctx, "taken", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	before := connections()
	for range 5 {
		if _, err := New(ctx, "taken", nil); !errors.Is(err, ErrNameTaken) {
			t.Fatal(err)
		}
	}
	// The bus notices a closed connection a moment later.
	deadline := time.Now().Add(testutil.Scale(5 * time.Second))
	for connections() > before {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections, want %d", connections(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Two players on one connection would export the same object: the second
// is refused and leaves the first as it was.
func TestOnePlayerPerBus(t *testing.T) {
	startBus(t)
	ctx := context.Background()
	bus, c := controller(t), controller(t)
	p, err := New(ctx, "first", &Options{Bus: bus, Identity: "First"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	identity := func(q *Player) any {
		t.Helper()
		v, err := c.GetProperty(ctx, q.BusName(), ObjectPath, rootIface, "Identity")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, name := range []string{"second", "first"} {
		if q, err := New(ctx, name, &Options{Bus: bus, Identity: "Second"}); err == nil {
			q.Close()
			t.Fatalf("New(%q) on a bus with a Player: no error", name)
		} else if errors.Is(err, ErrNameTaken) {
			t.Fatalf("New(%q): %v", name, err) // nowplaying would try another name
		}
	}
	if v := identity(p); v != "First" {
		t.Fatalf("Identity %v", v)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	// A New that fails leaves the connection free, and so does Close.
	other, err := New(ctx, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := New(ctx, "owner", &Options{Bus: bus}); !errors.Is(err, ErrNameTaken) {
		t.Fatal(err)
	}
	q, err := New(ctx, "second", &Options{Bus: bus, Identity: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if v := identity(q); v != "Second" {
		t.Fatalf("Identity %v", v)
	}
}

// TestPositionMoves checks the position between two reports.
func TestPositionMoves(t *testing.T) {
	startBus(t)
	p, err := New(context.Background(), "pos", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	now := time.Unix(1000, 0)
	p.now = func() time.Time { return now }
	want := func(what string, d time.Duration) {
		t.Helper()
		p.mu.Lock()
		got := p.positionLocked()
		p.mu.Unlock()
		if got != d {
			t.Errorf("%s: position %v, want %v", what, got, d)
		}
	}
	p.SetPosition(5 * time.Second)
	now = now.Add(time.Second)
	want("stopped", 5*time.Second)
	p.SetStatus(Playing)
	want("just started", 5*time.Second)
	now = now.Add(2 * time.Second)
	want("playing", 7*time.Second)
	p.SetStatus(Playing)
	now = now.Add(time.Second)
	want("playing, set again", 8*time.Second)
	p.SetStatus(Paused)
	now = now.Add(time.Hour)
	want("paused", 8*time.Second)
	p.SetStatus(Playing)
	p.Seeked(20 * time.Second)
	now = now.Add(time.Second)
	want("after a jump", 21*time.Second)
	p.SetMetadata(Metadata{TrackID: "1", Length: 30 * time.Second})
	now = now.Add(time.Minute)
	want("past the end", 30*time.Second)
	p.SetPosition(31 * time.Second)
	now = now.Add(time.Second)
	want("reported past the end", 31*time.Second)
	p.SetPosition(0)
	now = now.Add(time.Hour)
	p.SetMetadata(Metadata{TrackID: "2", Length: time.Minute})
	want("a new track", 0)
	now = now.Add(time.Second)
	want("in the new track", time.Second)
	p.SetMetadata(Metadata{TrackID: "2", Length: 2 * time.Minute})
	want("same track, other length", time.Second)
	p.SetMetadata(Metadata{TrackID: "3"})
	p.SetPosition(math.MaxInt64)
	now = now.Add(time.Second)
	want("overflow", math.MaxInt64)
}

// TestInvalidText checks that metadata that is not valid UTF-8 does not
// cost the player its bus connection.
func TestInvalidText(t *testing.T) {
	startBus(t)
	ctx := context.Background()
	p, err := New(ctx, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.SetMetadata(Metadata{TrackID: "\xff", Title: "Caf\xe9", Artists: []string{"\xc3"}}); err != nil {
		t.Fatal(err)
	}
	c := controller(t)
	v, err := c.GetProperty(ctx, p.BusName(), ObjectPath, playerIface, "Metadata")
	if err != nil {
		t.Fatal(err)
	}
	if m := v.(map[string]any); m["xesam:title"] != "Caf\uFFFD" || !reflect.DeepEqual(m["xesam:artist"], []string{"\uFFFD"}) {
		t.Errorf("metadata %q", m)
	}
}

// A tag's NUL byte, or an Extra value D-Bus has no type for, failed every
// reply and signal that carried the metadata, so that playerctl 2.4.1 said
// "No player could handle this command" until the next track.
func TestMetadataDBusCannotCarry(t *testing.T) {
	startBus(t)
	p, err := New(context.Background(), "test", &Options{Identity: "Ta\x00g", DesktopEntry: "org.example\x00.Test",
		SupportedMIMETypes: []string{"audio/mpeg\x00"}, OnPlayPause: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	c := controller(t)
	ctx := context.Background()
	artists := []string{"A\x00B"}
	err = p.SetMetadata(Metadata{TrackID: "1\x00", Title: "Tail\x00", Album: "latin1 \xe9\x00", Artists: artists,
		ArtURL: "file:///a\x00", Extra: map[string]any{
			"xesam:genre": []string{"Jazz\x00"}, "xesam:comment": nil, "bad\x00key": "v",
			"xesam:useCount": 4, "x:nested": dbus.Variant{Sig: "s", Value: "a\x00"}}})
	if !errors.Is(err, ErrInvalidValue) || !strings.Contains(err.Error(), `"bad\x00key" "x:nested" "xesam:comment"`) {
		t.Errorf("SetMetadata: %v", err)
	}
	if artists[0] != "A\x00B" {
		t.Error("SetMetadata changed the caller's slice")
	}
	got, err := c.GetAllProperties(ctx, p.BusName(), ObjectPath, playerIface)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"mpris:trackid": "/test/track/1_00", "xesam:title": "Tail", "xesam:album": "latin1 \uFFFD",
		"xesam:artist": []string{"AB"}, "mpris:artUrl": "file:///a", "xesam:genre": []string{"Jazz"},
		"xesam:useCount": int32(4),
	}
	md, _ := got["Metadata"].(map[string]any)
	for k, v := range want {
		g := md[k]
		if k == "xesam:useCount" {
			if g == nil {
				t.Errorf("%s missing", k)
			}
			continue
		}
		if !reflect.DeepEqual(g, v) {
			t.Errorf("%s = %#v, want %#v", k, g, v)
		}
	}
	if len(md) != len(want) {
		t.Errorf("metadata %v", md)
	}
	root, err := c.GetAllProperties(ctx, p.BusName(), ObjectPath, rootIface)
	if err != nil {
		t.Fatal(err)
	}
	if root["Identity"] != "Tag" || root["DesktopEntry"] != "org.example.Test" {
		t.Errorf("root %v", root)
	}
}
