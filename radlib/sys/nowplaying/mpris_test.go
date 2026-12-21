//go:build !windows && !darwin

package nowplaying

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/mpris"
)

const (
	testBusName = mpris.BusNamePrefix + "radlibtest"
	playerIface = "org.mpris.MediaPlayer2.Player"
	rootIface   = "org.mpris.MediaPlayer2"
)

func controller(t *testing.T) *dbus.Client {
	t.Helper()
	c, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestMPRISUnavailable(t *testing.T) {
	testutil.IsolateSession(t) // the bus address names no socket
	if s, err := New(context.Background(), nil); !errors.Is(err, ErrUnavailable) {
		if s != nil {
			s.Close()
		}
		t.Fatal(err)
	}
	if _, err := New(context.Background(), &Options{Name: "1bad"}); !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrInvalidValue) {
		t.Fatal(err)
	}
}

func TestMPRISBadName(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	for _, n := range []string{"1bad", "a..b", "a b"} {
		if s, err := New(context.Background(), &Options{Name: n}); !errors.Is(err, ErrInvalidValue) {
			if s != nil {
				s.Close()
			}
			t.Fatalf("%q: %v", n, err)
		}
	}
	// The default name comes from the test binary.
	s, err := New(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestMPRISName(t *testing.T) {
	for in, want := range map[string]string{
		"player": "player", "my player.exe": "my_player", "9lives": "_9lives",
		"": "radlib", "a.b": "a_b", "nowplaying.test": "nowplaying_test",
	} {
		if got := mprisName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestMPRIS(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	got := make(chan string, 64)
	add := func(s string) func() { return func() { got <- s } }
	s, err := New(context.Background(), &Options{
		Name: "radlibtest", Identity: "Radlib Test", DesktopEntry: "org.example.Test",
		OnPlay: add("play"), OnPause: add("pause"), OnStop: add("stop"),
		OnNext: add("next"), OnPrevious: add("previous"), OnRaise: add("raise"),
		OnSeek:        func(d time.Duration) { got <- "seek " + d.String() },
		OnSetPosition: func(p time.Duration) { got <- "position " + p.String() },
		OnShuffle:     func(on bool) { got <- "shuffle " + map[bool]string{true: "on", false: "off"}[on] },
		OnLoop:        func(l Loop) { got <- "loop " + l.String() },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := controller(t)
	ctx := context.Background()
	want := func(w string) {
		t.Helper()
		select {
		case g := <-got:
			if g != w {
				t.Fatalf("callback %q, want %q", g, w)
			}
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Fatalf("no callback, want %q", w)
		}
	}
	none := func() {
		t.Helper()
		// A round trip to the player, then the Session's queue.
		if _, err := c.Call(ctx, testBusName, mpris.ObjectPath, "org.freedesktop.DBus.Peer", "Ping", ""); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		s.command(command{kind: cmdSync, sync: done})
		<-done
		select {
		case g := <-got:
			t.Fatalf("unexpected callback %q", g)
		default:
		}
	}
	prop := func(iface, name string) any {
		t.Helper()
		v, err := c.GetProperty(ctx, testBusName, mpris.ObjectPath, iface, name)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	call := func(iface, method, sig string, args ...any) {
		t.Helper()
		if _, err := c.Call(ctx, testBusName, mpris.ObjectPath, iface, method, sig, args...); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}

	if v := prop(rootIface, "Identity"); v != "Radlib Test" {
		t.Fatal(v)
	}
	if v := prop(rootIface, "DesktopEntry"); v != "org.example.Test" {
		t.Fatal(v)
	}

	for _, m := range []string{"Play", "Pause", "Stop", "Next", "Previous"} {
		call(playerIface, m, "")
		want(strings.ToLower(m))
	}
	call(playerIface, "PlayPause", "") // Stopped: plays
	want("play")
	call(rootIface, "Raise", "")
	want("raise")
	call(playerIface, "Seek", "x", int64(-5_000_000))
	want("seek -5s")

	if err := c.SetProperty(ctx, testBusName, mpris.ObjectPath, playerIface, "Shuffle", dbus.Variant{Sig: "b", Value: true}); err != nil {
		t.Fatal(err)
	}
	want("shuffle on")
	if err := c.SetProperty(ctx, testBusName, mpris.ObjectPath, playerIface, "LoopStatus", dbus.Variant{Sig: "s", Value: "Playlist"}); err != nil {
		t.Fatal(err)
	}
	want("loop playlist")

	// Metadata, status, position.
	if err := s.SetMetadata(Metadata{
		Title: "Song", Artists: []string{"Band"}, Album: "Album", AlbumArtists: []string{"Band"},
		Length: 200 * time.Second, TrackNumber: 3, ArtURL: "https://example.com/a.png",
	}); err != nil {
		t.Fatal(err)
	}
	md := prop(playerIface, "Metadata").(map[string]any)
	track, _ := md["mpris:trackid"].(string)
	delete(md, "mpris:trackid")
	wantMD := map[string]any{
		"xesam:title": "Song", "xesam:artist": []string{"Band"}, "xesam:album": "Album",
		"xesam:albumArtist": []string{"Band"}, "mpris:length": int64(200_000_000),
		"xesam:trackNumber": int32(3), "mpris:artUrl": "https://example.com/a.png",
	}
	if !reflect.DeepEqual(md, wantMD) || track == "" || track == mpris.NoTrack {
		t.Fatalf("metadata %v %q", md, track)
	}
	s.SetStatus(Playing)
	s.SetPosition(42 * time.Second)
	if v := prop(playerIface, "PlaybackStatus"); v != "Playing" {
		t.Fatal(v)
	}
	// Sent as the position at the time of sending, so a little more
	// while playing.
	if v, _ := prop(playerIface, "Position").(int64); v < 42_000_000 || v > 43_000_000 {
		t.Fatal(v)
	}
	call(playerIface, "PlayPause", "") // Playing: pauses
	want("pause")

	call(playerIface, "SetPosition", "ox", track, int64(100_000_000))
	want("position 1m40s")
	call(playerIface, "SetPosition", "ox", track, int64(300_000_000)) // past the end
	call(playerIface, "SetPosition", "ox", mpris.NoTrack, int64(1_000_000))
	none()

	// A new track: the old ID is stale.
	s.SetMetadata(Metadata{Title: "Two", Length: 200 * time.Second})
	call(playerIface, "SetPosition", "ox", track, int64(1_000_000))
	none()

	// Turning commands off.
	s.SetCanGoNext(false)
	s.SetCanSeek(false)
	if v := prop(playerIface, "CanGoNext"); v != false {
		t.Fatal(v)
	}
	call(playerIface, "Next", "")
	call(playerIface, "Seek", "x", int64(1_000_000))
	none()

	s.SetShuffle(false)
	s.SetLoop(LoopTrack)
	if v := prop(playerIface, "Shuffle"); v != false {
		t.Fatal(v)
	}
	if v := prop(playerIface, "LoopStatus"); v != "Track" {
		t.Fatal(v)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetProperty(ctx, testBusName, mpris.ObjectPath, playerIface, "Metadata"); err == nil {
		t.Fatal("player still on the bus after Close")
	}
}

// TestMPRISCaps checks that the desktop is offered only the commands
// the Session would carry out.
func TestMPRISCaps(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	s, err := New(context.Background(), &Options{Name: "radlibtest", OnSetPosition: func(time.Duration) {}, OnPlay: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := controller(t)
	prop := func(name string) any {
		t.Helper()
		v, err := c.GetProperty(context.Background(), testBusName, mpris.ObjectPath, playerIface, name)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if prop("CanSeek") != false || prop("CanPlay") != true || prop("CanPause") != false || prop("CanGoNext") != false {
		t.Fatal("caps with no track")
	}
	s.SetMetadata(Metadata{Title: "Live"}) // no length: no seeking
	if prop("CanSeek") != false {
		t.Fatal("CanSeek without a length")
	}
	s.SetMetadata(Metadata{Title: "Song", Length: time.Minute})
	if prop("CanSeek") != true {
		t.Fatal("CanSeek off with a length")
	}
	s.SetCanPlay(false)
	if prop("CanPlay") != false {
		t.Fatal("CanPlay after SetCanPlay(false)")
	}
}

func TestMPRISSecondCopy(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	other := controller(t)
	if _, err := other.RequestName(context.Background(), testBusName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	s, err := New(context.Background(), &Options{Name: "radlibtest"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := controller(t)
	name := testBusName + ".instance" + strconv.Itoa(os.Getpid())
	if _, err := c.GetProperty(context.Background(), name, mpris.ObjectPath, rootIface, "Identity"); err != nil {
		t.Fatal(err)
	}
}

func TestMPRISArt(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	rt := os.Getenv("XDG_RUNTIME_DIR")
	s, err := New(context.Background(), &Options{Name: "radlibtest"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := controller(t)
	artURL := func() string {
		t.Helper()
		v, err := c.GetProperty(context.Background(), testBusName, mpris.ObjectPath, playerIface, "Metadata")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := v.(map[string]any)["mpris:artUrl"].(string)
		return u
	}
	files := func() []string {
		m, _ := filepath.Glob(filepath.Join(rt, "radlib-nowplaying-*"))
		return m
	}
	png := []byte("\x89PNG\r\n\x1a\n first")
	s.SetMetadata(Metadata{Title: "A", Art: png, ArtURL: "https://example.com/x.png"})
	u := artURL()
	pu, err := url.Parse(u)
	if err != nil || pu.Scheme != "file" || filepath.Dir(pu.Path) != rt || !strings.HasSuffix(pu.Path, ".png") {
		t.Fatalf("art URL %q", u)
	}
	b, err := os.ReadFile(pu.Path)
	if err != nil || string(b) != string(png) {
		t.Fatal(string(b), err)
	}
	if fi, _ := os.Stat(pu.Path); fi.Mode().Perm() != 0o600 {
		t.Fatal(fi.Mode())
	}
	// The same cover for the next track keeps its file.
	s.SetMetadata(Metadata{Title: "B", Art: png})
	if artURL() != u || len(files()) != 1 {
		t.Fatal("same cover written again")
	}
	jpg := []byte("\xff\xd8\xff\xe0 second")
	s.SetMetadata(Metadata{Title: "C", Art: jpg})
	if u2 := artURL(); u2 == u || !strings.HasSuffix(u2, ".jpg") {
		t.Fatal(u2)
	}
	if f := files(); len(f) != 1 {
		t.Fatalf("files %v", f)
	}
	s.SetMetadata(Metadata{Title: "D", ArtURL: "file:///x.png"})
	if artURL() != "file:///x.png" || len(files()) != 0 {
		t.Fatalf("%q %v", artURL(), files())
	}
	s.SetMetadata(Metadata{Title: "E", Art: png})
	if len(files()) != 1 {
		t.Fatal(files())
	}
	s.Close()
	if f := files(); len(f) != 0 {
		t.Fatalf("left after Close: %v", f)
	}
}

func TestArtDir(t *testing.T) {
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt)
	t.Setenv("FLATPAK_ID", "")
	if d, err := artDir(); err != nil || d != rt {
		t.Fatal(d, err)
	}
	t.Setenv("FLATPAK_ID", "org.example.App")
	if d, _ := artDir(); d != rt {
		t.Fatal("flatpak folder that does not exist:", d)
	}
	app := filepath.Join(rt, "app", "org.example.App")
	if err := os.MkdirAll(app, 0o700); err != nil {
		t.Fatal(err)
	}
	if d, _ := artDir(); d != app {
		t.Fatal(d)
	}
	t.Setenv("FLATPAK_ID", "..")
	if d, _ := artDir(); d != rt {
		t.Fatal(d)
	}
	cache := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "relative")
	t.Setenv("XDG_CACHE_HOME", cache)
	if d, err := artDir(); err != nil || d != filepath.Join(cache, "radlib-nowplaying") {
		t.Fatal(d, err)
	}
}

// TestMPRISDroppedShuffle checks that a shuffle request dropped because
// the queue is full leaves the desktop showing the Session's value, even
// though sys/mpris stores the desktop's value after the callback.
func TestMPRISDroppedShuffle(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	release := make(chan struct{})
	var once bool
	s, err := New(context.Background(), &Options{
		Name: "radlibtest",
		OnPlay: func() {
			if !once {
				once = true
				<-release
			}
		},
		OnShuffle: func(bool) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer close(release)
	c := controller(t)
	ctx := context.Background()
	// One Play blocks the dispatcher; the rest fill the queue.
	for i := 0; i < queueLen+2; i++ {
		if _, err := c.Call(ctx, testBusName, mpris.ObjectPath, playerIface, "Play", ""); err != nil {
			t.Fatal(err)
		}
	}
	// Several dropped requests start one revert at a time.
	for i := 0; i < 20; i++ {
		if err := c.SetProperty(ctx, testBusName, mpris.ObjectPath, playerIface, "Shuffle", dbus.Variant{Sig: "b", Value: true}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		v, err := c.GetProperty(ctx, testBusName, mpris.ObjectPath, playerIface, "Shuffle")
		if err != nil {
			t.Fatal(err)
		}
		if v == false {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Shuffle still on after a dropped request")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestMPRISResend checks that a part whose last send failed is sent
// again when the same value is set, though sys/mpris finds it unchanged.
func TestMPRISResend(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	s, err := New(context.Background(), &Options{Name: "radlibtest", OnPlay: func() {}, OnPause: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetStatus(Playing); err != nil {
		t.Fatal(err)
	}
	c := controller(t)
	got := make(chan struct{}, 8)
	cancel, err := c.Subscribe(context.Background(), dbus.Match{
		Path: mpris.ObjectPath, Iface: "org.freedesktop.DBus.Properties", Member: "PropertiesChanged",
	}, func(*dbus.Message) { got <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	// As after a failed send of the status.
	s.opMu.Lock()
	s.mu.Lock()
	s.dirty |= chStatus
	s.mu.Unlock()
	s.b.(*mprisBackend).failed |= chStatus
	s.opMu.Unlock()
	if err := s.SetStatus(Playing); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("no PropertiesChanged for the retried status")
	}
	if f := s.b.(*mprisBackend).failed; f != 0 {
		t.Fatalf("failed = %b after a good send", f)
	}
}

func TestFromHandler(t *testing.T) {
	for name, want := range map[string]bool{
		dbus.ErrNameUnknownProperty:               true,
		dbus.ErrNameUnknownObject:                 true,
		dbus.ErrNameLimitsExceeded:                false,
		"org.freedesktop.DBus.Error.AccessDenied": false,
		"org.freedesktop.DBus.Error.NoReply":      false,
		dbus.ErrNameFailed:                        false,
	} {
		if got := fromHandler(fmt.Errorf("x: %w", &dbus.CallError{Name: name})); got != want {
			t.Errorf("fromHandler(%s) = %v", name, got)
		}
	}
	if fromHandler(context.DeadlineExceeded) {
		t.Error("fromHandler(timeout)")
	}
}

// TestMPRISIdentityText checks that an Identity that is not valid UTF-8
// does not cost the player its bus connection.
func TestMPRISIdentityText(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	s, err := New(context.Background(), &Options{Name: "radlibtest", Identity: "Lecteur\xe9\x00", DesktopEntry: "app\xff"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := controller(t)
	all, err := c.GetAllProperties(context.Background(), testBusName, mpris.ObjectPath, "org.mpris.MediaPlayer2")
	if err != nil {
		t.Fatal(err)
	}
	if all["Identity"] != "Lecteur\uFFFD" || all["DesktopEntry"] != "app\uFFFD" {
		t.Fatalf("Identity %q, DesktopEntry %q", all["Identity"], all["DesktopEntry"])
	}
}

func TestReverter(t *testing.T) {
	var r reverter
	if !r.request(chShuffle) || r.request(chShuffle) || !r.request(chLoop) {
		t.Fatal("request")
	}
	// The second shuffle request came while the first ran: once more.
	if !r.finish(chShuffle, false) || r.finish(chShuffle, false) {
		t.Fatal("finish")
	}
	if !r.request(chShuffle) {
		t.Fatal("a finished part did not start again")
	}
	r.request(chShuffle)
	if r.finish(chShuffle, true) || !r.request(chShuffle) {
		t.Fatal("stop")
	}
}
