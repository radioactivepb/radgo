package nowplaying

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeBackend records what the Session asks it to show.
type fakeBackend struct {
	mu      sync.Mutex
	applied []change
	last    snapshot
	closed  bool
	err     error
}

func (f *fakeBackend) apply(st *snapshot, ch change) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied = append(f.applied, ch)
	f.last = *st
	return f.err
}

func (f *fakeBackend) close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeBackend) state() snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

// openFake opens a Session on a fake backend, closed when the test ends.
func openFake(t *testing.T, o *Options) (*Session, *fakeBackend) {
	t.Helper()
	fb := &fakeBackend{}
	s, err := newSession(context.Background(), o, func(context.Context, *Session) (backend, error) { return fb, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, fb
}

// calls collects callback calls.
type calls struct {
	ch chan string
}

func newCalls() *calls { return &calls{ch: make(chan string, 100)} }

func (c *calls) fn(name string) func() { return func() { c.ch <- name } }

func (c *calls) want(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		select {
		case got := <-c.ch:
			if got != n {
				t.Fatalf("callback %q, want %q", got, n)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no callback, want %q", n)
		}
	}
}

// none checks that nothing more is called once the commands queued so
// far are done.
func (c *calls) none(t *testing.T, s *Session) {
	t.Helper()
	done := make(chan struct{})
	s.queue <- command{kind: cmdSync, sync: done}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("queue does not drain")
	}
	select {
	case got := <-c.ch:
		t.Fatalf("unexpected callback %q", got)
	default:
	}
}

// capsOf returns the commands s offers now.
func capsOf(s *Session) caps {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.caps
}

func TestInUse(t *testing.T) {
	s, fb := openFake(t, nil)
	if _, err := newSession(context.Background(), nil, func(context.Context, *Session) (backend, error) {
		t.Fatal("backend made for a second session")
		return nil, nil
	}); !errors.Is(err, ErrInUse) {
		t.Fatalf("second session: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !fb.closed {
		t.Fatal("backend not closed")
	}
	if err := s.Close(); err != nil {
		t.Fatal("second Close:", err)
	}
	if err := s.SetStatus(Playing); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	s2, _ := openFake(t, nil)
	s2.Close()
}

func TestBackendError(t *testing.T) {
	want := errors.New("no")
	if _, err := newSession(context.Background(), nil, func(context.Context, *Session) (backend, error) {
		return nil, want
	}); err != want {
		t.Fatal(err)
	}
	s, _ := openFake(t, nil) // the failed one is not in use
	s.Close()
	if _, err := newSession(context.Background(), &Options{SkipInterval: -1}, nil); !errors.Is(err, ErrInvalidValue) {
		t.Fatal(err)
	}
}

func TestOrderAndReentry(t *testing.T) {
	c := newCalls()
	var s *Session
	var mu sync.Mutex
	running := 0
	enter := func(name string) func() {
		return func() {
			mu.Lock()
			running++
			if running > 1 {
				t.Error("callbacks overlap")
			}
			mu.Unlock()
			// Callbacks may call the Session.
			if err := s.SetStatus(Paused); err != nil {
				t.Error(err)
			}
			time.Sleep(time.Millisecond)
			mu.Lock()
			running--
			mu.Unlock()
			c.ch <- name
		}
	}
	s, _ = openFake(t, &Options{OnNext: enter("next"), OnPrevious: enter("previous"), OnStop: enter("stop")})
	var want []string
	for i := 0; i < 10; i++ {
		for _, k := range []cmdKind{cmdNext, cmdPrevious, cmdStop} {
			s.command(command{kind: k})
		}
		want = append(want, "next", "previous", "stop")
	}
	c.want(t, want...)
}

func TestCloseFromCallback(t *testing.T) {
	done := make(chan error, 1)
	var s *Session
	s, _ = openFake(t, &Options{OnStop: func() { done <- s.Close() }})
	s.command(command{kind: cmdStop})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close from a callback hangs")
	}
	s2, _ := openFake(t, nil)
	s2.Close()
}

func TestQueueBound(t *testing.T) {
	block := make(chan struct{})
	n := 0
	var mu sync.Mutex
	s, _ := openFake(t, &Options{OnNext: func() {
		<-block
		mu.Lock()
		n++
		mu.Unlock()
	}})
	for i := 0; i < 1000; i++ {
		s.command(command{kind: cmdNext}) // never blocks
	}
	close(block)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := n
		mu.Unlock()
		if got >= queueLen && len(s.queue) == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if n < queueLen || n > queueLen+1 {
		t.Fatalf("%d calls, want %d or %d", n, queueLen, queueLen+1)
	}
}

func TestPlayPauseDerived(t *testing.T) {
	c := newCalls()
	// OnPlay and OnPause only: the toggle picks one from the status.
	s, _ := openFake(t, &Options{OnPlay: c.fn("play"), OnPause: c.fn("pause")})
	s.SetStatus(Paused)
	if cp := capsOf(s); !cp.play || !cp.pause || !cp.toggle || cp.next || cp.seek {
		t.Fatalf("caps %+v", cp)
	}
	s.command(command{kind: cmdPlayPause})
	c.want(t, "play")
	s.SetStatus(Playing)
	s.command(command{kind: cmdPlayPause})
	c.want(t, "pause")
	s.SetCanPause(false)
	s.command(command{kind: cmdPlayPause})
	s.command(command{kind: cmdPause})
	c.none(t, s)
	s.Close()

	// OnPlayPause only: Play and Pause toggle unless already there.
	s, _ = openFake(t, &Options{OnPlayPause: c.fn("toggle")})
	if cp := capsOf(s); !cp.toggle || !cp.play || !cp.pause {
		t.Fatalf("caps %+v", cp)
	}
	s.command(command{kind: cmdPause}) // stopped: nothing to pause
	s.command(command{kind: cmdPlay})
	c.want(t, "toggle")
	s.SetStatus(Playing)
	s.command(command{kind: cmdPlay})
	s.command(command{kind: cmdPause})
	c.want(t, "toggle")
	s.command(command{kind: cmdPlayPause})
	c.want(t, "toggle")
	c.none(t, s)
	s.Close()

	// OnPlay only: no toggle offered.
	s, _ = openFake(t, &Options{OnPlay: c.fn("play")})
	s.SetCanPlay(true)
	s.SetStatus(Stopped)
	s.command(command{kind: cmdPlayPause})
	s.command(command{kind: cmdPause})
	c.none(t, s)
	s.command(command{kind: cmdPlay})
	c.want(t, "play")
}

func TestCanAndTransport(t *testing.T) {
	c := newCalls()
	s, _ := openFake(t, &Options{
		OnNext: c.fn("next"), OnPrevious: c.fn("previous"), OnStop: c.fn("stop"), OnRaise: c.fn("raise"),
	})
	s.SetCanGoNext(false)
	if cp := capsOf(s); cp.next || !cp.previous {
		t.Fatalf("caps %+v", cp)
	}
	s.command(command{kind: cmdNext})
	s.command(command{kind: cmdPlay}) // not offered
	c.none(t, s)
	s.SetCanGoNext(true)
	s.command(command{kind: cmdNext})
	s.command(command{kind: cmdPrevious})
	s.command(command{kind: cmdStop})
	s.command(command{kind: cmdRaise})
	c.want(t, "next", "previous", "stop", "raise")
	s.SetCanGoPrevious(false)
	s.command(command{kind: cmdPrevious})
	c.none(t, s)
}

// fakeClock is a settable time.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (f *fakeClock) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t
}

func (f *fakeClock) add(d time.Duration) {
	f.mu.Lock()
	f.t = f.t.Add(d)
	f.mu.Unlock()
}

func TestSetPosition(t *testing.T) {
	pos := make(chan time.Duration, 10)
	c := newCalls()
	s, fb := openFake(t, &Options{OnSetPosition: func(p time.Duration) { pos <- p }, OnNext: c.fn("next")})
	clock := &fakeClock{t: time.Unix(1000, 0)}
	s.now = clock.now
	if capsOf(s).setPosition || capsOf(s).seek {
		t.Fatal("set position offered with no track")
	}
	s.SetMetadata(Metadata{Title: "A", Length: 100 * time.Second})
	st := fb.state()
	if !st.caps.setPosition || !st.caps.seek || st.track == 0 {
		t.Fatalf("%+v", st)
	}
	old := st.track
	s.command(command{kind: cmdSetPosition, track: old, d: 40 * time.Second})
	if got := <-pos; got != 40*time.Second {
		t.Fatal(got)
	}
	s.command(command{kind: cmdSetPosition, track: old, d: 101 * time.Second}) // past the end
	s.command(command{kind: cmdSetPosition, track: old, d: -1})
	s.command(command{kind: cmdSetPosition, track: old + 100, d: time.Second}) // another track
	s.SetMetadata(Metadata{Title: "B", Length: 100 * time.Second})
	s.command(command{kind: cmdSetPosition, track: old, d: time.Second}) // stale
	s.command(command{kind: cmdSetPosition, track: fb.state().track, d: 2 * time.Second})
	if got := <-pos; got != 2*time.Second {
		t.Fatal(got)
	}

	// Seek without OnSeek: from the extrapolated position.
	s.SetPosition(10 * time.Second)
	s.SetStatus(Playing)
	clock.add(5 * time.Second)
	s.command(command{kind: cmdSkipForward})
	if got := <-pos; got != 30*time.Second {
		t.Fatal(got)
	}
	s.SetStatus(Paused) // position now 15 s
	clock.add(time.Hour)
	s.command(command{kind: cmdSeek, d: -20 * time.Second})
	if got := <-pos; got != 0 {
		t.Fatal(got)
	}
	s.command(command{kind: cmdSeek, d: 90 * time.Second}) // past the end
	c.want(t, "next")
	select {
	case p := <-pos:
		t.Fatal("unexpected position", p)
	default:
	}
	s.SetCanSeek(false)
	s.command(command{kind: cmdSeek, d: time.Second})
	c.none(t, s)
	s.SetCanSeek(true)
	s.SetMetadata(Metadata{Title: "Live"}) // no length: no jumps
	s.command(command{kind: cmdSetPosition, track: fb.state().track, d: 0})
	s.command(command{kind: cmdSeek, d: time.Second})
	c.none(t, s)
}

func TestSeekCallback(t *testing.T) {
	off := make(chan time.Duration, 10)
	s, _ := openFake(t, &Options{OnSeek: func(d time.Duration) { off <- d }, SkipInterval: 10 * time.Second})
	if cp := capsOf(s); !cp.seek || cp.setPosition {
		t.Fatalf("%+v", cp)
	}
	for _, c := range []command{{kind: cmdSkipForward}, {kind: cmdSkipBackward}, {kind: cmdSeek, d: 3 * time.Second}} {
		s.command(c)
	}
	for _, want := range []time.Duration{10 * time.Second, -10 * time.Second, 3 * time.Second} {
		if got := <-off; got != want {
			t.Fatalf("seek %v, want %v", got, want)
		}
	}
}

func TestShuffleLoop(t *testing.T) {
	got := make(chan any, 10)
	s, fb := openFake(t, &Options{
		OnShuffle: func(on bool) { got <- on },
		OnLoop:    func(l Loop) { got <- l },
	})
	s.command(command{kind: cmdShuffle, on: true})
	s.command(command{kind: cmdLoop, loop: LoopTrack})
	s.command(command{kind: cmdLoop, loop: 7})
	if v := <-got; v != true {
		t.Fatal(v)
	}
	if v := <-got; v != LoopTrack {
		t.Fatal(v)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		st := fb.state()
		if st.shuffle && st.loop == LoopTrack {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state %v %v", st.shuffle, st.loop)
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case v := <-got:
		t.Fatal("unexpected", v)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestSetters(t *testing.T) {
	s, fb := openFake(t, nil)
	clock := &fakeClock{t: time.Unix(1000, 0)}
	s.now = clock.now
	bad := []error{
		s.SetStatus(3), s.SetStatus(-1), s.SetLoop(3),
		s.SetMetadata(Metadata{Kind: 2}),
		s.SetMetadata(Metadata{Length: -1}),
		s.SetMetadata(Metadata{TrackNumber: -1}),
		s.SetMetadata(Metadata{ArtURL: "javascript:alert(1)"}),
		s.SetMetadata(Metadata{ArtURL: "/tmp/a.png"}),
		s.SetPosition(-1), s.Seeked(-1),
	}
	for i, err := range bad {
		if !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%d: %v", i, err)
		}
	}
	if len(fb.applied) != 0 {
		t.Fatalf("applied %v", fb.applied)
	}
	png := []byte("\x89PNG\r\n\x1a\n0000")
	if err := s.SetMetadata(Metadata{Title: "T", ArtURL: "HTTPS://example.com/a.png", Art: png, Length: time.Minute}); err != nil {
		t.Fatal(err)
	}
	st := fb.state()
	if st.track != 1 || string(st.art) != string(png) || st.meta.Title != "T" || fb.applied[0]&(chMeta|chPosition) != chMeta|chPosition {
		t.Fatalf("%+v %v", st, fb.applied)
	}
	s.SetMetadata(Metadata{Title: "T", Art: []byte("not an image")})
	if st := fb.state(); st.track != 2 || st.art != nil {
		t.Fatalf("%+v", st)
	}
	s.SetMetadata(Metadata{})
	if st := fb.state(); st.track != 0 {
		t.Fatalf("zero metadata has track %d", st.track)
	}
	n := len(fb.applied)
	s.SetStatus(Stopped) // unchanged: nothing to show
	s.SetCanPlay(true)
	if len(fb.applied) != n {
		t.Fatal("unchanged state shown again")
	}
	s.SetStatus(Playing)
	s.Seeked(time.Minute)
	if ch := fb.applied[len(fb.applied)-1]; ch != chPosition|chSeeked {
		t.Fatalf("Seeked: %b", ch)
	}
	s.SetShuffle(true)
	s.SetLoop(LoopPlaylist)
	clock.add(2 * time.Second)
	st = fb.state()
	if !st.shuffle || st.loop != LoopPlaylist || st.status != Playing || st.position(clock.now()) != time.Minute+2*time.Second {
		t.Fatalf("%+v", st)
	}
}

func TestStrings(t *testing.T) {
	for v, want := range map[interface{ String() string }]string{
		Stopped: "stopped", Playing: "playing", Paused: "paused", Status(9): "Status(9)",
		LoopNone: "none", LoopTrack: "track", LoopPlaylist: "playlist", Loop(-1): "Loop(-1)",
		Music: "music", Video: "video", Kind(5): "Kind(5)",
	} {
		if got := v.String(); got != want {
			t.Errorf("%v: %q, want %q", v, got, want)
		}
	}
}

func TestArtType(t *testing.T) {
	big := make([]byte, DefaultMaxArtBytes+1)
	copy(big, "\x89PNG\r\n\x1a\n")
	for _, c := range []struct {
		b    string
		want string
	}{
		{"\x89PNG\r\n\x1a\nxxxx", "image/png"},
		{"\xff\xd8\xff\xe0xxxx", "image/jpeg"},
		{"GIF89axxxx", "image/gif"},
		{"RIFF\x00\x00\x00\x00WEBPVP8 ", "image/webp"},
		{"BMxxxx", "image/bmp"},
		{"<svg xmlns='http://www.w3.org/2000/svg'/>", ""},
		{"", ""},
		{string(big), ""},
	} {
		if got := artType([]byte(c.b)); got != c.want {
			t.Errorf("%.12q: %q, want %q", c.b, got, c.want)
		}
		if got := artExt(c.want); (got == "") != (c.want == "") {
			t.Errorf("%q: ext %q", c.want, got)
		}
	}
}

func TestAddSat(t *testing.T) {
	const maxD = time.Duration(1<<63 - 1)
	if addSat(maxD-1, 5) != maxD || addSat(-maxD, -5) != -maxD-1 || addSat(3, -5) != -2 {
		t.Fatal("addSat")
	}
}

func TestRetryAfterBackendError(t *testing.T) {
	s, fb := openFake(t, nil)
	fb.mu.Lock()
	fb.err = errors.New("bus hiccup")
	fb.mu.Unlock()
	if err := s.SetStatus(Playing); err == nil {
		t.Fatal("error not returned")
	}
	fb.mu.Lock()
	fb.err = nil
	fb.mu.Unlock()
	// The same value again reaches the backend.
	if err := s.SetStatus(Playing); err != nil {
		t.Fatal(err)
	}
	fb.mu.Lock()
	last := fb.applied[len(fb.applied)-1]
	fb.mu.Unlock()
	if last&chStatus == 0 {
		t.Fatalf("retry not shown: %b", last)
	}
	s.SetLoop(LoopTrack)
	fb.mu.Lock()
	last = fb.applied[len(fb.applied)-1]
	fb.mu.Unlock()
	if last != chLoop {
		t.Fatalf("shown again after success: %b", last)
	}
}

func TestCleanText(t *testing.T) {
	s, fb := openFake(t, nil)
	artists := []string{"ok", "Caf\xe9"}
	if err := s.SetMetadata(Metadata{Title: "a\x00b\xff", Album: "fine", Artists: artists, AlbumArtists: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	m := fb.state().meta
	if m.Title != "ab\uFFFD" || m.Album != "fine" || m.Artists[1] != "Caf\uFFFD" || m.Artists[0] != "ok" || m.AlbumArtists[0] != "x" {
		t.Fatalf("%q", m)
	}
	if artists[1] != "Caf\xe9" {
		t.Fatal("caller's slice changed")
	}
	if err := s.SetMetadata(Metadata{ArtURL: "file:///a\xff.png"}); !errors.Is(err, ErrInvalidValue) {
		t.Fatal(err)
	}
	if err := s.SetMetadata(Metadata{ArtURL: "file:///a\x00.png"}); !errors.Is(err, ErrInvalidValue) {
		t.Fatal(err)
	}
}
