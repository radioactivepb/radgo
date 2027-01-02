package dlna_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/player/remote"
	"git.radon.win/radon/radgo/radlib/net/dlna"
)

// TestRealDevices runs against what is on this network, when RADLIB_DLNA is
// set to the name of a media server there, and of a renderer:
// "Test Films/Test TV". The server needs a film with subtitles beside it. With
// MiniDLNA and gmediarender: apt install minidlna gmediarender.
func TestRealDevices(t *testing.T) {
	serverName, rendererName, ok := strings.Cut(os.Getenv("RADLIB_DLNA"), "/")
	if !ok {
		t.Skip("RADLIB_DLNA=server/renderer is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	found, err := dlna.Find(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var srv *dlna.Server
	var tv *dlna.Renderer
	for _, s := range found.Servers {
		if s.Name == serverName {
			srv = s
		}
	}
	for _, r := range found.Renderers {
		if r.Name == rendererName {
			tv = r
		}
	}
	if srv == nil || tv == nil {
		t.Fatalf("not found among %d servers and %d renderers", len(found.Servers), len(found.Renderers))
	}
	t.Logf("server %s, %s", srv.Name, srv.Model)

	top, err := srv.Browse(ctx, "", 0, 0)
	if err != nil || len(top.Entries) == 0 {
		t.Fatal(top, err)
	}
	var folders int
	for e, err := range srv.All(ctx, top.Entries[0].ID) {
		if err != nil {
			t.Fatal(err)
		}
		_ = e
		folders++
	}
	t.Logf("%d entries at the top, %d in %q", len(top.Entries), folders, top.Entries[0].Title)

	page, err := srv.Search(ctx, "", `upnp:class derivedfrom "object.item.videoItem"`, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var film dlna.Entry
	for _, e := range page.Entries {
		if len(e.Subtitles) > 0 && len(e.Media) > 0 {
			film = e
		}
	}
	if film.ID == "" {
		t.Fatalf("no film with subtitles among %+v", page.Entries)
	}
	t.Logf("film %q, %v", film.Title, film.Duration())
	named, err := srv.Search(ctx, "", dlna.TitleContains("Test Film"), 0, 0) // MiniDLNA can't find a "&"
	if err != nil || len(named.Entries) == 0 {
		t.Fatal("search by title:", named, err)
	}
	again, err := srv.Entry(ctx, film.ID)
	if err != nil || again.Title != film.Title || again.Duration() != film.Duration() {
		t.Fatal(again, err)
	}
	if film.Cover != "" {
		cover, err := srv.Fetch(ctx, film.Cover, 0)
		if err != nil || !bytes.HasPrefix(cover, []byte{0xff, 0xd8}) {
			t.Fatal("cover:", len(cover), err)
		}
	}

	p, err := remote.Open(ctx, film.Media[0].URL, &remote.Options{Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if d := p.Duration() - film.Duration(); d < -time.Second || d > time.Second || !p.CanSeek() {
		t.Errorf("player: %v, the server says %v", p.Duration(), film.Duration())
	}
	script, err := srv.Subtitles(ctx, film.Subtitles[0])
	if err != nil || len(script.Cues) == 0 {
		t.Fatal("subtitles:", err)
	}
	if err := p.SetTrack(media.KindSubtitle, p.AddSubtitles(script, "Subtitles", "")); err != nil {
		t.Fatal(err)
	}

	list, err := tv.Accepts(ctx)
	if err != nil || len(list) == 0 {
		t.Fatal("accepts:", list, err)
	}
	if err := tv.SetVolume(ctx, 0.4); err != nil {
		t.Fatal(err)
	}
	if v, err := tv.Volume(ctx); err != nil || v < 0.35 || v > 0.45 {
		t.Error("volume:", v, err)
	}
	if err := tv.SetMuted(ctx, true); err != nil {
		t.Fatal(err)
	}
	if m, err := tv.Muted(ctx); err != nil || !m {
		t.Error("muted:", m, err)
	}
	if err := tv.SetMuted(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := tv.Load(ctx, film); err != nil {
		t.Fatal(err)
	}
	if err := tv.Play(ctx); err != nil {
		t.Fatal(err)
	}
	wait := func(want dlna.State, ready func(dlna.Status) bool) dlna.Status {
		t.Helper()
		var s dlna.Status
		for range 100 {
			if s, err = tv.Status(ctx); err != nil {
				t.Fatal(err)
			}
			if s.State == want && ready(s) {
				return s
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("never %d: %+v", want, s)
		return s
	}
	s := wait(dlna.Playing, func(s dlna.Status) bool { return s.Duration > 0 })
	t.Logf("playing %+v", s)
	time.Sleep(700 * time.Millisecond) // gmediarender loses a seek that comes at once
	if err := tv.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	wait(dlna.Paused, func(dlna.Status) bool { return true })
	if err := tv.Seek(ctx, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	s = wait(dlna.Paused, func(s dlna.Status) bool { return s.Position >= 2*time.Second })
	t.Logf("sought %+v", s)
	if err := tv.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	wait(dlna.Stopped, func(dlna.Status) bool { return true })
}
