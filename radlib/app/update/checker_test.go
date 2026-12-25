package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
)

// checkerClock is a settable clock for Checker tests.
type checkerClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *checkerClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *checkerClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// checkerFixture is a fixture with v1 installed, v2 published as 1.1.0,
// and a Checker that records every saved State.
type checkerFixture struct {
	*fixture
	v1, v2 []byte
	clock  *checkerClock
	saved  []State
}

func newCheckerFixture(t *testing.T) *checkerFixture {
	v1, v2 := binaries()
	f := &checkerFixture{fixture: setup(t, v1), v1: v1, v2: v2,
		clock: &checkerClock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}}
	f.srv.put("/rel/full", v2)
	f.publish(t, &Manifest{Version: "1.1.0", Notes: "What's new", Assets: []Asset{{OS: "linux", URL: "full", Size: int64(len(v2)), SHA256: sum(v2)}}})
	return f
}

// checker returns a Checker for a program running version, starting from st.
func (f *checkerFixture) checker(version string, st State) *Checker {
	u := *f.u
	u.Version = version
	c := NewChecker(&u, st, func(s State) error { f.saved = append(f.saved, s); return nil })
	c.now = f.clock.now
	return c
}

func checkerInstall(t *testing.T, f *checkerFixture, c *Checker) {
	t.Helper()
	rel, err := c.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatal(rel, err)
	}
	if err := c.Install(context.Background(), rel, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v2) {
		t.Fatal("target not updated")
	}
	if got, _ := os.ReadFile(PreviousPath(f.target)); !bytes.Equal(got, f.v1) {
		t.Fatal("previous version not kept")
	}
}

func TestCheckerSchedule(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	c.Interval, c.Jitter, c.RetryInterval = 10*time.Hour, time.Hour, 30*time.Minute
	if !c.Next().IsZero() {
		t.Fatal("first check not due at once")
	}
	t0 := f.clock.now()
	rel, err := c.Check(context.Background())
	if err != nil || rel == nil || rel.Version != "1.1.0" {
		t.Fatal(rel, err)
	}
	st := c.State()
	if !st.LastCheck.Equal(t0) || st.NextCheck.Before(t0.Add(10*time.Hour)) || !st.NextCheck.Before(t0.Add(11*time.Hour)) {
		t.Errorf("after a check: %+v", st)
	}
	if len(f.saved) != 1 || f.saved[0] != st {
		t.Errorf("saved %v", f.saved)
	}

	// A failed check keeps LastCheck and retries sooner.
	f.srv.put("/rel/latest.json.minisig", []byte("garbage"))
	f.clock.add(time.Hour)
	if _, err := c.Check(context.Background()); !errors.Is(err, ErrSignature) {
		t.Fatal(err)
	}
	st2 := c.State()
	t1 := f.clock.now()
	if !st2.LastCheck.Equal(t0) || st2.NextCheck.Before(t1.Add(30*time.Minute)) || !st2.NextCheck.Before(t1.Add(90*time.Minute)) {
		t.Errorf("after a failed check: %+v", st2)
	}

	// A cancelled check does not reschedule.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Check(ctx); err == nil || c.State() != st2 {
		t.Errorf("cancelled check: %v, %+v", err, c.State())
	}
}

func TestCheckerJitterDefaults(t *testing.T) {
	c := NewChecker(&Updater{}, State{}, nil)
	for range 100 {
		if j := c.jitter(); j < 0 || j >= DefaultInterval/10 {
			t.Fatalf("jitter %v", j)
		}
	}
	c.Jitter = -1
	if j := c.jitter(); j != 0 {
		t.Fatalf("negative Jitter gave %v", j)
	}
}

func TestCheckerShouldOffer(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	var errs []error
	c.OnError = func(err error) { errs = append(errs, err) }
	rel, err := c.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.ShouldOffer(nil) || !c.ShouldOffer(rel) {
		t.Fatal("ShouldOffer before Skip or Later")
	}
	c.Skip("v1.1.0")
	if c.ShouldOffer(rel) || c.State().Skipped != "v1.1.0" {
		t.Error("skipped version offered")
	}
	newer := &Release{Manifest: Manifest{Version: "1.2.0"}}
	if !c.ShouldOffer(newer) {
		t.Error("version newer than the skipped one not offered")
	}
	c.RemindAfter = 3 * time.Hour
	c.Later()
	if c.ShouldOffer(newer) {
		t.Error("offered during Later")
	}
	f.clock.add(3 * time.Hour)
	if !c.ShouldOffer(newer) {
		t.Error("not offered after Later's time")
	}
	c2 := f.checker("1.0.0", State{Trial: Trial{Version: "1.2.0"}})
	if c2.ShouldOffer(newer) || !c2.ShouldOffer(&Release{Manifest: Manifest{Version: "1.3.0"}}) {
		t.Error("installed trial version offered, or newer not")
	}
	if len(errs) != 0 {
		t.Error(errs)
	}

	failing := NewChecker(f.u, State{}, func(State) error { return errors.New("disk full") })
	failing.OnError = func(err error) { errs = append(errs, err) }
	failing.Skip("1.1.0")
	failing.Later()
	if len(errs) != 2 {
		t.Errorf("save errors reported: %v", errs)
	}
}

func TestCheckerHealthy(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	checkerInstall(t, f, c)
	tr := c.State().Trial
	if tr.Version != "1.1.0" || tr.From != "1.0.0" || tr.Notes != "What's new" || tr.PreviousSHA256 != sum(f.v1) || tr.Starts != 0 {
		t.Fatalf("trial %+v", tr)
	}
	if c.ShouldOffer(&Release{Manifest: Manifest{Version: "1.1.0"}}) {
		t.Error("installed version offered again before restart")
	}

	// The restarted program.
	c2 := f.checker("1.1.0", c.State())
	c2.MaxStarts = 2
	if err := c2.Start(); err != nil {
		t.Fatal(err)
	}
	if c2.State().Trial.Starts != 1 {
		t.Fatalf("Starts %d", c2.State().Trial.Starts)
	}
	if err := c2.Healthy(); err != nil {
		t.Fatal(err)
	}
	if c2.State().Trial != (Trial{}) {
		t.Errorf("trial not cleared: %+v", c2.State().Trial)
	}
	if _, err := os.Lstat(PreviousPath(f.target)); !os.IsNotExist(err) {
		t.Errorf("previous version not removed: %v", err)
	}
	if err := c2.Rollback(); !errors.Is(err, ErrNoPrevious) {
		t.Errorf("Rollback after Healthy: %v", err)
	}
}

func TestCheckerStartWithoutMaxStarts(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	checkerInstall(t, f, c)
	c2 := f.checker("1.1.0", c.State())
	if err := c2.Start(); err != nil {
		t.Fatal(err)
	}
	if c2.State().Trial.Version != "" {
		t.Error("MaxStarts 0: first start not healthy")
	}
}

func TestCheckerStartOtherVersion(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	checkerInstall(t, f, c)
	c2 := f.checker("1.5.0", c.State()) // replaced by other means
	c2.MaxStarts = 1
	if err := c2.Start(); err != nil {
		t.Fatal(err)
	}
	if c2.State().Trial.Version != "" {
		t.Error("trial kept")
	}
	if _, err := os.Lstat(PreviousPath(f.target)); !os.IsNotExist(err) {
		t.Errorf("previous version not removed: %v", err)
	}
}

func TestCheckerRollbackAfterStarts(t *testing.T) {
	for _, aside := range []bool{false, true} {
		t.Run(map[bool]string{false: "rename", true: "aside"}[aside], func(t *testing.T) {
			defer func(v bool) { replaceAside = v }(replaceAside)
			replaceAside = aside
			f := newCheckerFixture(t)
			c := f.checker("1.0.0", State{})
			checkerInstall(t, f, c)
			st := c.State()
			for i := 1; i <= 3; i++ {
				c2 := f.checker("1.1.0", st)
				c2.MaxStarts = 2
				err := c2.Start()
				st = c2.State()
				if i < 3 {
					if err != nil || st.Trial.Starts != i {
						t.Fatalf("start %d: %v, %+v", i, err, st.Trial)
					}
					continue
				}
				if !errors.Is(err, ErrRolledBack) {
					t.Fatalf("start 3: %v", err)
				}
			}
			if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v1) {
				t.Error("target not rolled back")
			}
			if st.Trial != (Trial{}) || st.Skipped != "1.1.0" {
				t.Errorf("state after rollback: %+v", st)
			}
			ents, _ := os.ReadDir(filepath.Dir(f.target))
			if len(ents) != 1 {
				t.Errorf("leftover files: %v", ents)
			}
		})
	}
}

func TestCheckerRollbackRefusesChangedPrevious(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	checkerInstall(t, f, c)
	prev := PreviousPath(f.target)
	os.Remove(prev) // a hard link: write a new file rather than through it
	os.WriteFile(prev, []byte("not v1"), 0o755)
	if err := c.Rollback(); !errors.Is(err, ErrChecksum) {
		t.Fatalf("Rollback: %v", err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v2) {
		t.Error("target changed")
	}
	if _, err := os.Lstat(prev); err != nil {
		t.Error("previous copy removed")
	}
	os.Remove(prev)
	if err := c.Rollback(); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("Rollback without the copy: %v", err)
	}
}

// TestCheckerSecondInstallKeepsHealthy installs twice without Healthy:
// the kept copy stays the last version known to work.
func TestCheckerSecondInstallKeepsHealthy(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	checkerInstall(t, f, c)
	v3 := append(append([]byte(nil), f.v2...), " and more"...)
	f.srv.put("/rel/v3", v3)
	f.publish(t, &Manifest{Version: "1.2.0", Assets: []Asset{{OS: "linux", URL: "v3", Size: int64(len(v3)), SHA256: sum(v3)}}})
	c2 := f.checker("1.1.0", c.State())
	rel, err := c2.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatal(rel, err)
	}
	if err := c2.Install(context.Background(), rel, nil); err != nil {
		t.Fatal(err)
	}
	tr := c2.State().Trial
	if tr.Version != "1.2.0" || tr.From != "1.0.0" || tr.Notes != "" {
		t.Errorf("trial %+v", tr)
	}
	if err := c2.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v1) {
		t.Error("not rolled back to 1.0.0")
	}
}

func TestCheckerRollbackBundle(t *testing.T) {
	f := bundleFixture(t)
	var st State
	c := NewChecker(f.u, st, func(s State) error { st = s; return nil })
	rel, err := c.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatal(rel, err)
	}
	if err := c.Install(context.Background(), rel, nil); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(f.target, "Contents", "MacOS", "my")
	if b, _ := os.ReadFile(exe); string(b) != "new" {
		t.Fatalf("installed %q", b)
	}
	if err := c.Rollback(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("after rollback %q", b)
	}
	if st.Skipped != "2.0" {
		t.Errorf("saved state %+v", st)
	}
	ents, _ := os.ReadDir(filepath.Dir(f.target))
	if len(ents) != 1 {
		t.Errorf("leftover files: %v", ents)
	}
}

func TestCheckerRun(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got []string
	c.OnRelease = func(r *Release) { got = append(got, r.Version); cancel() }
	c.OnError = func(err error) { t.Error(err) }
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || len(got) != 1 || got[0] != "1.1.0" {
			t.Errorf("Run: %v, offered %v", err, got)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not offer the release")
	}

	// A skipped release is not offered, and Run waits for the next check.
	c = f.checker("1.0.0", State{Skipped: "1.1.0"})
	c.OnRelease = func(r *Release) { t.Error("offered", r.Version) }
	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := c.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	if c.State().LastCheck.IsZero() {
		t.Error("no check")
	}
}

func TestCheckerStateEncoding(t *testing.T) {
	for _, enc := range []func(any) ([]byte, error){json.Marshal, toml.Marshal} {
		b, err := enc(struct {
			Update State `json:"update" toml:"update"`
		}{})
		if err != nil {
			t.Fatal(err)
		}
		if s := string(b); strings.Contains(s, "trial") || strings.Contains(s, "check") {
			t.Errorf("zero State encodes fields: %s", s)
		}
	}
	st := State{Skipped: "1.2", RemindAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Trial: Trial{Version: "1.3", From: "1.2", Starts: 2}}
	b, err := toml.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var back State
	if err := toml.Unmarshal(b, &back); err != nil || !back.RemindAt.Equal(st.RemindAt) || back.Trial != st.Trial || back.Skipped != st.Skipped {
		t.Errorf("toml round trip: %+v, %v\n%s", back, err, b)
	}
}

// TestCheckerApplySavesTrialFirst: the trial is saved before the swap,
// a failed save changes nothing, and a failed swap puts the earlier
// trial back.
func TestCheckerApplySavesTrialFirst(t *testing.T) {
	f := newCheckerFixture(t)
	var saveErr error
	var atSave [][]byte
	u := *f.u
	u.Version = "1.0.0"
	c := NewChecker(&u, State{}, func(s State) error {
		b, _ := os.ReadFile(f.target)
		atSave = append(atSave, b)
		f.saved = append(f.saved, s)
		return saveErr
	})
	c.now = f.clock.now
	rel, err := c.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatal(rel, err)
	}
	if err := rel.Download(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	// The save fails: nothing is swapped and the trial is unchanged.
	saveErr = errors.New("disk full")
	f.saved, atSave = nil, nil
	if err := c.Apply(rel); !errors.Is(err, saveErr) {
		t.Fatalf("Apply with failing save: %v", err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v1) {
		t.Error("swapped although the trial was not saved")
	}
	if c.State().Trial != (Trial{}) {
		t.Errorf("trial kept in memory: %+v", c.State().Trial)
	}

	// The save works: it happens while v1 is still in place.
	saveErr = nil
	f.saved, atSave = nil, nil
	if err := c.Apply(rel); err != nil {
		t.Fatal(err)
	}
	if len(f.saved) != 1 || f.saved[0].Trial.Version != "1.1.0" || !bytes.Equal(atSave[0], f.v1) {
		t.Errorf("saved %+v", f.saved)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v2) {
		t.Error("target not updated")
	}
}

func TestCheckerApplySwapFails(t *testing.T) {
	f := newCheckerFixture(t)
	earlier := Trial{Version: "1.0.0", From: "0.9.0"} // installed, not yet restarted
	c := f.checker("0.9.0", State{Trial: earlier})
	rel, err := c.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatal(rel, err)
	}
	if err := rel.Download(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(rel.staged, []byte("changed"), 0o755) // reverify refuses it
	f.saved = nil
	if err := c.Apply(rel); !errors.Is(err, ErrChecksum) {
		t.Fatalf("Apply: %v", err)
	}
	if c.State().Trial != earlier || len(f.saved) != 2 || f.saved[1].Trial != earlier {
		t.Errorf("trial %+v, saved %+v", c.State().Trial, f.saved)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v1) {
		t.Error("target changed")
	}
}

// TestCheckerApplyFromEarlierTrial: an earlier trial without a previous
// copy is what the new one replaces, not the running version.
func TestCheckerApplyFromEarlierTrial(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("0.9.0", State{Trial: Trial{Version: "1.0.0", From: "0.9.0"}})
	checkerInstall(t, f, c)
	tr := c.State().Trial
	if tr.Version != "1.1.0" || tr.From != "1.0.0" || tr.PreviousSHA256 != sum(f.v1) {
		t.Errorf("trial %+v", tr)
	}
}

// TestCheckerStartPreviousGone: with the copy gone, Start forgets the
// trial once rather than failing at every start.
func TestCheckerStartPreviousGone(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	checkerInstall(t, f, c)
	os.Remove(PreviousPath(f.target))
	st := c.State()
	for i, want := range []error{nil, ErrNoPrevious, nil} {
		c2 := f.checker("1.1.0", st)
		c2.MaxStarts = 1
		err := c2.Start()
		st = c2.State()
		if want == nil && err != nil || want != nil && !errors.Is(err, want) {
			t.Fatalf("start %d: %v", i+1, err)
		}
	}
	if st.Trial != (Trial{}) {
		t.Errorf("trial kept: %+v", st.Trial)
	}
}

// TestCheckerStartPreviousChanged: a changed copy is not rolled back to;
// Start reports it at each start and Healthy clears the trial.
func TestCheckerStartPreviousChanged(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	checkerInstall(t, f, c)
	prev := PreviousPath(f.target)
	os.Remove(prev)
	os.WriteFile(prev, []byte("not v1"), 0o755)
	st := c.State()
	for i := 0; i < 3; i++ {
		c2 := f.checker("1.1.0", st)
		c2.MaxStarts = 1
		err := c2.Start()
		st = c2.State()
		if i > 0 && !errors.Is(err, ErrChecksum) {
			t.Fatalf("start %d: %v", i+1, err)
		}
		if i == 2 {
			if err := c2.Healthy(); err != nil || c2.State().Trial != (Trial{}) {
				t.Errorf("Healthy: %v, %+v", err, c2.State().Trial)
			}
		}
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v2) {
		t.Error("rolled back to a changed copy")
	}
}

// TestCheckerRunClockAhead: a next check further away than any schedule
// (the clock was ahead) runs at once.
func TestCheckerRunClockAhead(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{NextCheck: f.clock.now().Add(30 * 24 * time.Hour)})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c.OnRelease = func(*Release) { cancel() }
	c.OnError = func(err error) { t.Error(err) }
	c.Run(ctx)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || c.State().LastCheck.IsZero() {
		t.Fatal("no check")
	}
	if next := c.Next(); next.After(f.clock.now().Add(c.interval() + c.maxJitter())) {
		t.Errorf("next check %v", next)
	}
}

// TestCheckerInstallCopiesPrevious takes linkOrCopy's copy path, for
// file systems without hard links.
func TestCheckerInstallCopiesPrevious(t *testing.T) {
	defer func(f func(string, string) error) { linkFile = f }(linkFile)
	linkFile = func(string, string) error { return errors.ErrUnsupported }
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	checkerInstall(t, f, c) // checks the copy's content
	st, err := os.Stat(PreviousPath(f.target))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o100 == 0 {
		t.Errorf("copy lost its permissions: %v", st.Mode())
	}
	if err := c.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, f.v1) {
		t.Error("not rolled back")
	}
}

// TestCheckerOlderThanTrial: while 1.3.0 waits for the restart, a server
// that goes back to 1.2.0 cannot replace it, though 1.2.0 is newer than
// the running version.
func TestCheckerOlderThanTrial(t *testing.T) {
	f := newCheckerFixture(t)
	c := f.checker("1.0.0", State{})
	publish := func(version string) {
		b := []byte("program " + version)
		f.srv.put("/rel/"+version, b)
		f.publish(t, &Manifest{Version: version, Assets: []Asset{{OS: "linux", URL: version, Size: int64(len(b)), SHA256: sum(b)}}})
	}
	ctx := context.Background()
	publish("1.2.0")
	older, err := c.Check(ctx)
	if err != nil || older == nil {
		t.Fatal(older, err)
	}
	if err := older.Download(ctx, nil); err != nil {
		t.Fatal(err)
	}
	publish("1.3.0")
	rel, err := c.Check(ctx)
	if err != nil || rel == nil {
		t.Fatal(rel, err)
	}
	if err := c.Install(ctx, rel, nil); err != nil {
		t.Fatal(err)
	}
	trial := c.State().Trial

	publish("1.2.0")
	f.clock.add(time.Hour)
	if rel, err := c.Check(ctx); rel != nil || err != nil {
		t.Errorf("Check offers %v, %v", rel, err)
	}
	if st := c.State(); !st.LastCheck.Equal(f.clock.now()) {
		t.Error("the check was not recorded")
	}
	if err := c.Apply(older); err == nil {
		t.Error("Apply took the older release")
	}
	if err := c.Install(ctx, older, nil); err == nil {
		t.Error("Install took the older release")
	}
	if got, _ := os.ReadFile(f.target); string(got) != "program 1.3.0" {
		t.Errorf("target holds %q", got)
	}
	if got := c.State().Trial; got != trial {
		t.Errorf("trial %+v, want %+v", got, trial)
	}

	// The same version may be installed again, and a newer one.
	for _, v := range []string{"1.3.0", "1.4.0"} {
		publish(v)
		rel, err := c.Check(ctx)
		if err != nil || rel == nil {
			t.Fatal(v, rel, err)
		}
		if err := c.Install(ctx, rel, nil); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
}
