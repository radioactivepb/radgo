package mpris

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/internal/testutil"
	"git.radon.win/radon/radlib-go/sys/dbus"
)

// startBus runs a private dbus-daemon and points the session bus at it.
func startBus(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	// The stock session configuration creates $XDG_RUNTIME_DIR/dbus-1, and
	// GLib tools on the bus may create $XDG_RUNTIME_DIR/dconf: keep both in
	// the test's own directory (#172).
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt)
	sock := filepath.Join(rt, "bus")
	daemon := exec.Command("dbus-daemon", "--session", "--nofork", "--address=unix:path="+sock)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+sock)
	for i := 0; ; i++ {
		if c, err := dbus.Dial(); err == nil {
			c.Close()
			return
		}
		if i == 100 {
			t.Fatal("dbus-daemon didn't come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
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
			r.add("open " + uri)
			return nil
		},
		OnVolume:  func(v float64) { r.add("volume") },
		OnShuffle: func(b bool) { r.add("shuffle") },
		OnLoop:    func(l Loop) { r.add("loop " + string(l)) },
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
