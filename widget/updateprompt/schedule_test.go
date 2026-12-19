package updateprompt

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/app/update"
	"git.radon.win/radon/radlib-go/v2/crypto/minisign"
	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/widgettest"
	"git.radon.win/radon/radui-go/v2/window"
)

// scheduleFiles serves files from memory as an http.RoundTripper, so
// no test reaches the network, not even loopback.
type scheduleFiles struct {
	mu    sync.Mutex
	files map[string][]byte
	hits  map[string]int
}

func (s *scheduleFiles) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	b, ok := s.files[r.URL.Path]
	s.hits[r.URL.Path]++
	s.mu.Unlock()
	resp := &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{},
		Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b)), Request: r}
	if !ok {
		resp.StatusCode, resp.Status, resp.ContentLength = http.StatusNotFound, "404 Not Found", 0
	}
	return resp, nil
}

func (s *scheduleFiles) hit(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// scheduleFixture is version 1.3.0 installed at a temporary target,
// and 1.4.0 published with release notes.
type scheduleFixture struct {
	files  *scheduleFiles
	target string
	v1, v2 []byte
	u      *update.Updater

	mu    sync.Mutex
	saved update.State
}

func newScheduleFixture(t *testing.T) *scheduleFixture {
	t.Helper()
	t.Setenv("FLATPAK_ID", "")
	t.Setenv("SNAP", "")
	key, err := minisign.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &scheduleFixture{
		files:  &scheduleFiles{files: map[string][]byte{}, hits: map[string]int{}},
		target: filepath.Join(t.TempDir(), "app"),
		v1:     []byte("program 1.3.0"),
		v2:     []byte("program 1.4.0, faster"),
	}
	if err := os.WriteFile(f.target, f.v1, 0o755); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(f.v2)
	m, sig, err := update.SignManifest(&update.Manifest{
		Version: "1.4.0",
		Notes:   "Faster start.",
		Assets:  []update.Asset{{OS: "linux", URL: "app-1.4.0", Size: int64(len(f.v2)), SHA256: hex.EncodeToString(h[:])}},
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	f.files.files["/rel/latest.json"] = m
	f.files.files["/rel/latest.json.minisig"] = sig
	f.files.files["/rel/app-1.4.0"] = f.v2
	f.u = &update.Updater{
		ManifestURL: "https://updates.invalid/rel/latest.json",
		PublicKey:   string(key.Public().Marshal()),
		Version:     "1.3.0",
		Target:      f.target,
		OS:          "linux",
		Arch:        "amd64",
		Client:      &http.Client{Transport: f.files},
	}
	return f
}

// checker returns a Checker for the program running version, from st,
// saving into f.saved.
func (f *scheduleFixture) checker(version string, st update.State) *update.Checker {
	u := *f.u
	u.Version = version
	return update.NewChecker(&u, st, func(st update.State) error {
		f.mu.Lock()
		f.saved = st
		f.mu.Unlock()
		return nil
	})
}

func (f *scheduleFixture) state() update.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saved
}

// The user's Skip and Later reach the Checker and OnSkip/OnLater; the
// program's Flow.Skip and Flow.Later do not.
func TestScheduleCheckerUserOnly(t *testing.T) {
	f := newScheduleFixture(t)
	c := f.checker("1.3.0", update.State{})
	var skipped []string
	later := 0
	opt := &Options{Checker: c, OnSkip: func(v string) { skipped = append(skipped, v) }, OnLater: func() { later++ }}

	h, fl, _, _ := promptSetup(t, false, opt)
	fl.Skip()
	fl2 := New(h.Root(), promptRelease(), opt)
	fl2.Later()
	if st := c.State(); st.Skipped != "" || !st.RemindAt.IsZero() || len(skipped) != 0 || later != 0 {
		t.Fatalf("programmatic Skip/Later reported: %+v, OnSkip %v, OnLater %d", st, skipped, later)
	}

	fl3 := New(h.Root(), promptRelease(), opt)
	fl3.ShowDialog()
	h.Frame()
	h.Find(a11y.RoleButton, "Skip this version").Click()
	if st := c.State(); st.Skipped != "1.4.0" || f.state().Skipped != "1.4.0" || len(skipped) != 1 {
		t.Fatalf("user Skip: %+v, OnSkip %v", st, skipped)
	}

	before := time.Now()
	fl4 := New(h.Root(), promptRelease(), opt)
	fl4.ShowDialog()
	h.Frame()
	h.Press(window.KeyEscape, 0)
	if st := c.State(); !st.RemindAt.After(before) || later != 1 || fl4.State() != Dismissed {
		t.Fatalf("user Escape: %+v, OnLater %d, %v", st, later, fl4.State())
	}

	// The banner's close button is the user's Later too.
	c2 := f.checker("1.3.0", update.State{})
	content := widget.Column()
	h2 := widgettest.New(t, content, nil)
	fl5 := New(h2.Root(), promptRelease(), &Options{Checker: c2})
	content.Add(fl5.Banner())
	h2.Frame()
	fl5.Banner().Close()
	if c2.State().RemindAt.IsZero() || fl5.State() != Dismissed {
		t.Fatalf("banner close: %+v, %v", c2.State(), fl5.State())
	}
}

// scheduleWait runs frames until cond holds.
func scheduleWait(t *testing.T, h *widgettest.Harness, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 3000 && !cond(); i++ {
		h.Frame()
		if !cond() {
			time.Sleep(time.Millisecond)
		}
	}
	if !cond() {
		t.Fatalf("timed out waiting for %s", what)
	}
}

// Watch offers what the scheduled checks find, one flow at a time;
// Install through the Checker keeps the previous copy and records the
// trial, and after the "restart" WhatsNew shows its notes.
func TestScheduleWatchInstallWhatsNew(t *testing.T) {
	f := newScheduleFixture(t)
	c := f.checker("1.3.0", update.State{})
	c.Interval, c.Jitter = 5*time.Millisecond, -1
	var mu sync.Mutex
	var errs []error
	c.OnError = func(err error) { mu.Lock(); errs = append(errs, err); mu.Unlock() }

	h := widgettest.New(t, widget.NewLabel("content"), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var flows []*Flow
	Watch(ctx, h.Root(), c, &Options{Restart: func() error { t.Error("Restart called"); return nil }}, func(fl *Flow) {
		flows = append(flows, fl)
		fl.ShowDialog()
	})
	scheduleWait(t, h, "the offer", func() bool { return len(flows) > 0 })
	// More checks run while the offer shows; none is offered on top.
	scheduleWait(t, h, "more checks", func() bool { return f.files.hit("/rel/latest.json") >= 4 })
	h.Frame()
	if len(flows) != 1 {
		t.Fatalf("%d flows offered, want 1", len(flows))
	}
	fl := flows[0]
	if fl.Release().Version != "1.4.0" || !h.Find(a11y.RoleLabel, "Faster start.").Exists() {
		t.Fatalf("offer: %q", fl.Message())
	}
	h.Press(window.KeyEnter, 0) // Install
	scheduleWait(t, h, "Ready", func() bool { return fl.State() == Ready || fl.State() == Failed })
	if fl.State() != Ready {
		t.Fatalf("install: %v %v", fl.State(), fl.Err())
	}
	cancel()
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v2) {
		t.Errorf("target %q, want the new version", got)
	}
	if got, _ := os.ReadFile(update.PreviousPath(f.target)); !bytes.Equal(got, f.v1) {
		t.Errorf("previous copy %q, want the old version", got)
	}
	st := f.state()
	if st.Trial.Version != "1.4.0" || st.Trial.From != "1.3.0" || st.Trial.Notes != "Faster start." {
		t.Fatalf("trial %+v", st.Trial)
	}
	mu.Lock()
	if len(errs) != 0 {
		t.Errorf("check errors: %v", errs)
	}
	mu.Unlock()

	// The restart: 1.4.0 starts with the saved state.
	c2 := f.checker("1.4.0", st)
	c2.MaxStarts = 3
	trial := c2.State().Trial
	if err := c2.Start(); err != nil {
		t.Fatal(err)
	}
	h2 := widgettest.New(t, widget.NewLabel("content"), nil)
	if WhatsNew(h2.Root(), c2.State().Trial, "1.4.0", nil) {
		t.Error("WhatsNew showed for a trial read after Start")
	}
	if WhatsNew(h2.Root(), trial, "1.3.0", nil) {
		t.Error("WhatsNew showed for a version that is not running")
	}
	if !WhatsNew(h2.Root(), trial, "v1.4.0", nil) {
		t.Fatal("WhatsNew did not show")
	}
	h2.Frame()
	if !h2.Find(a11y.RoleHeading, "What's new in version 1.4.0").Exists() || !h2.Find(a11y.RoleLabel, "Faster start.").Exists() {
		t.Fatal("What's new dialog not shown")
	}
	h2.Press(window.KeyEnter, 0)
	if promptDialogShowing(h2) {
		t.Error("Enter did not close What's new")
	}
	if err := c2.Healthy(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(update.PreviousPath(f.target)); err == nil {
		t.Error("previous copy kept after Healthy")
	}
}

// Once the user skips the offer, Watch offers nothing more for that
// version.
func TestScheduleWatchSkip(t *testing.T) {
	f := newScheduleFixture(t)
	c := f.checker("1.3.0", update.State{})
	c.Interval, c.Jitter = 5*time.Millisecond, -1
	h := widgettest.New(t, widget.NewLabel("content"), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	Watch(ctx, h.Root(), c, &Options{Strings: Strings{Skip: "Skip it"}}, func(fl *Flow) {
		n++
		fl.ShowDialog()
	})
	scheduleWait(t, h, "the offer", func() bool { return n > 0 })
	h.Find(a11y.RoleButton, "Skip it").Click()
	if c.State().Skipped != "1.4.0" {
		t.Fatalf("skipped %q", c.State().Skipped)
	}
	hits := f.files.hit("/rel/latest.json")
	scheduleWait(t, h, "more checks", func() bool { return f.files.hit("/rel/latest.json") >= hits+3 })
	h.Frame()
	if n != 1 || promptDialogShowing(h) {
		t.Fatalf("%d offers after Skip, dialog %v", n, promptDialogShowing(h))
	}
	if !strings.Contains(english.WhatsNew, "%s") {
		t.Error("WhatsNew default has no version")
	}
}
