package update

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Defaults for Checker.
const (
	// DefaultInterval is the time between two scheduled checks.
	DefaultInterval = 24 * time.Hour
	// DefaultRetryInterval is the time before a failed check is retried.
	DefaultRetryInterval = time.Hour
	// DefaultRemindAfter is how long Later holds back a release.
	DefaultRemindAfter = 24 * time.Hour
)

// ErrRolledBack is returned by Checker.Start after it has put the
// previous version back because the new one did not reach Healthy.
// The program should restart (Restart) to run the previous version.
var ErrRolledBack = errors.New("update: the new version did not start correctly and was rolled back")

// ErrNoPrevious is returned by Checker.Rollback when there is no
// previous version to go back to.
var ErrNoPrevious = errors.New("update: no previous version to roll back to")

// State is what a Checker remembers between runs. Keep it with the
// program's settings (it has json and toml tags, so it can be a field of
// an app/settings value) and pass it to NewChecker at start.
type State struct {
	// LastCheck is when the manifest was last fetched and verified.
	LastCheck time.Time `json:"last_check,omitzero" toml:"last-check,omitzero"`
	// NextCheck is when Run checks next; zero means at once.
	NextCheck time.Time `json:"next_check,omitzero" toml:"next-check,omitzero"`
	// Skipped is the version the user chose to skip. Newer versions are
	// offered again.
	Skipped string `json:"skipped,omitempty" toml:"skipped,omitempty"`
	// RemindAt holds back offers until then (Later).
	RemindAt time.Time `json:"remind_at,omitzero" toml:"remind-at,omitzero"`
	// Trial is the update installed by Checker.Install or Apply until it
	// is marked healthy or rolled back.
	Trial Trial `json:"trial,omitzero" toml:"trial,omitzero"`
}

// Trial is an installed update that has not yet been marked healthy.
type Trial struct {
	// Version is the installed version.
	Version string `json:"version,omitempty" toml:"version,omitempty"`
	// From is the version it replaced, the one Rollback goes back to.
	From string `json:"from,omitempty" toml:"from,omitempty"`
	// Notes are the installed release's notes, for a "What's new" view
	// after the restart.
	Notes string `json:"notes,omitempty" toml:"notes,omitempty"`
	// PreviousSHA256 is the hash of the kept previous version (its
	// tree hash for a directory), checked before Rollback swaps it back.
	PreviousSHA256 string `json:"previous_sha256,omitempty" toml:"previous-sha256,omitempty"`
	// Starts counts the starts of Version (Checker.Start) without a call
	// to Healthy.
	Starts int `json:"starts,omitempty" toml:"starts,omitempty"`
}

// Checker is the policy around an Updater: it checks on a schedule
// with jitter, remembers a skipped version and "remind me later", and
// keeps the previous version after an install until the new one is
// marked healthy, rolling back to it if the new one keeps failing to
// start.
//
// Make it with NewChecker and set the fields before calling any method.
// Its methods may be called from several goroutines.
//
// At start, call Start; once the program is known to work (its window
// is shown, its files opened), call Healthy. Then run the checks with
// Run, or call Check when the user asks. Offer only releases for which
// ShouldOffer is true, and install them with Install so that the
// previous version is kept and the trial recorded. Pass Skip and Later
// to the prompt that offers the release.
type Checker struct {
	// Interval is the time between scheduled checks; 0 or negative means
	// DefaultInterval.
	Interval time.Duration
	// Jitter is the most a random delay adds to each scheduled check,
	// so that many copies of a program do not check at the same
	// moment; 0 means Interval/10, negative means none.
	Jitter time.Duration
	// RetryInterval is the time before a failed check is retried, plus
	// jitter; 0 or negative means DefaultRetryInterval (at most Interval).
	RetryInterval time.Duration
	// RemindAfter is how long Later holds back offers; 0 or negative means
	// DefaultRemindAfter.
	RemindAfter time.Duration
	// MaxStarts is how many starts a newly installed version gets
	// without a call to Healthy: the next Start rolls back to the
	// previous version. 0 means no automatic rollback: Start then marks
	// the new version healthy at its first start (Rollback still works
	// until then).
	MaxStarts int

	// OnRelease is called by Run with each release that ShouldOffer
	// allows, on Run's goroutine.
	OnRelease func(*Release)
	// OnError is called with the errors of scheduled checks (on Run's
	// goroutine) and with errors saving the state in Skip and Later (on
	// theirs).
	OnError func(error)

	u    *Updater // nil from NewForgeChecker
	f    *Forge   // set when u is nil
	save func(State) error
	now  func() time.Time // for tests

	mu sync.Mutex
	st State
}

// NewChecker returns a Checker for u that starts from st (the zero State
// the first time) and calls save, if not nil, with the new State after
// every change. save must not call the Checker. For the rollback after
// failed starts to work, save must have written the state when it
// returns: with app/settings, call Store.Save after Store.Update (or
// open the store with a negative SaveDelay), since Update alone saves
// only after SaveDelay and a new version that crashes sooner would
// never be counted. See the Checker example.
func NewChecker(u *Updater, st State, save func(State) error) *Checker {
	return &Checker{u: u, st: st, save: save, now: time.Now}
}

// NewForgeChecker returns a Checker that finds releases with f, to only
// say that a newer version is out. It takes st and save as NewChecker
// does, and Check, Run, ShouldOffer, Skip and Later work as there, with
// the same schedule. Nothing can be installed: Install and Apply return
// ErrNoAsset, Start and Healthy do nothing, Rollback returns
// ErrNoPrevious, a Trial in st is ignored, and Updater returns nil.
// What f finds is not signed (see Forge).
//
// Experimental: new in 1.0, with Forge.
func NewForgeChecker(f *Forge, st State, save func(State) error) *Checker {
	return &Checker{f: f, st: st, save: save, now: time.Now}
}

// Updater returns the Updater the Checker was made with, nil for a
// Checker from NewForgeChecker.
func (c *Checker) Updater() *Updater { return c.u }

// State returns the current state.
func (c *Checker) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

// change applies fn to the state and saves it. c.mu must not be held.
func (c *Checker) change(fn func(*State)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(&c.st)
	if c.save == nil {
		return nil
	}
	return c.save(c.st)
}

func (c *Checker) interval() time.Duration {
	if c.Interval > 0 {
		return c.Interval
	}
	return DefaultInterval
}

// maxJitter is the bound of jitter's random delay.
func (c *Checker) maxJitter() time.Duration {
	j := c.Jitter
	if j == 0 {
		j = c.interval() / 10
	}
	return max(j, 0)
}

func (c *Checker) jitter() time.Duration {
	j := c.maxJitter()
	if j <= 0 {
		return 0
	}
	return rand.N(j)
}

// Next returns when Run checks next. A zero time means at once.
func (c *Checker) Next() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st.NextCheck
}

// Check fetches the manifest now, as Updater.Check does, and schedules
// the next check: Interval plus jitter from now, or RetryInterval plus
// jitter if the check failed. It returns the release even if it is
// skipped or held back by Later (a check the user asked for should show
// it); use ShouldOffer for scheduled checks. A release older than an
// update that is installed and awaiting restart is no update: Check then
// returns nil and no error. An error saving the state is returned only
// when the check itself succeeded.
func (c *Checker) Check(ctx context.Context) (*Release, error) {
	var rel *Release
	var err error
	if c.u != nil {
		rel, err = c.u.Check(ctx)
	} else {
		rel, err = c.f.Check(ctx)
	}
	if err != nil && ctx.Err() != nil {
		return rel, err // cancelled: no new schedule
	}
	if c.u != nil && rel != nil && olderThanTrial(rel, c.State().Trial) != nil {
		rel, err = nil, nil
	}
	now := c.now().Round(0)
	failed := err != nil && !errors.Is(err, ErrNoAsset)
	serr := c.change(func(st *State) {
		if failed {
			r := c.RetryInterval
			if r <= 0 {
				r = DefaultRetryInterval
			}
			st.NextCheck = now.Add(min(r, c.interval()) + c.jitter())
			return
		}
		st.LastCheck = now
		st.NextCheck = now.Add(c.interval() + c.jitter())
	})
	if err == nil {
		err = serr
	}
	return rel, err
}

// olderThanTrial returns an error if rel is older than the installed update
// t. The Updater compares with the running version only, so without this a
// server could put an older signed release in place of a newer one that
// waits for the restart.
func olderThanTrial(rel *Release, t Trial) error {
	if t.Version != "" && Compare(rel.Version, t.Version) < 0 {
		return fmt.Errorf("update: version %s is older than %s, which is already installed", rel.Version, t.Version)
	}
	return nil
}

// ShouldOffer reports whether rel should be offered without the user
// asking: it is not nil, not the skipped version, not newer than or
// equal to an update already installed and awaiting restart or Healthy,
// and Later's time has passed.
func (c *Checker) ShouldOffer(rel *Release) bool {
	if rel == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.st.Skipped != "" && Compare(rel.Version, c.st.Skipped) == 0 {
		return false
	}
	if c.u != nil && c.st.Trial.Version != "" && Compare(rel.Version, c.st.Trial.Version) <= 0 {
		return false
	}
	return !c.now().Before(c.st.RemindAt)
}

// Skip remembers version as skipped: ShouldOffer is false for it, but
// true again for a newer one. It fits radui's
// updateprompt.Options.OnSkip. An error saving the state goes to
// OnError.
func (c *Checker) Skip(version string) {
	c.reportSave(c.change(func(st *State) { st.Skipped = version }))
}

// Later holds back offers for RemindAfter. It fits radui's
// updateprompt.Options.OnLater. An error saving the state goes to
// OnError.
func (c *Checker) Later() {
	d := c.RemindAfter
	if d <= 0 {
		d = DefaultRemindAfter
	}
	now := c.now().Round(0)
	c.reportSave(c.change(func(st *State) { st.RemindAt = now.Add(d) }))
}

func (c *Checker) reportSave(err error) {
	if err != nil && c.OnError != nil {
		c.OnError(err)
	}
}

// Run checks on the schedule until ctx is done, calling OnRelease with
// each release ShouldOffer allows and OnError with failures; it returns
// ctx's error. The schedule follows the wall clock, so a check missed
// while the computer slept runs soon after it wakes; a next check further
// away than Interval plus Jitter (the clock was set back) runs at once.
// Start it on its own
// goroutine.
func (c *Checker) Run(ctx context.Context) error {
	for {
		if err := c.sleepUntilDue(ctx); err != nil {
			return err
		}
		rel, err := c.Check(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && c.OnError != nil {
			c.OnError(err)
		}
		if err == nil && c.ShouldOffer(rel) && c.OnRelease != nil {
			c.OnRelease(rel)
		}
	}
}

// pollLimit is the longest Run sleeps before looking at the wall clock
// again: monotonic timers stop while the computer sleeps.
var pollLimit = 10 * time.Minute

func (c *Checker) sleepUntilDue(ctx context.Context) error {
	for {
		d := c.Next().Sub(c.now())
		// Further away than any schedule sets: the clock was ahead
		// when the check was scheduled. Check now and reschedule.
		if d <= 0 || d > c.interval()+c.maxJitter() {
			return ctx.Err()
		}
		t := time.NewTimer(min(d, pollLimit))
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// target returns what the Updater replaces.
func (c *Checker) target() (string, error) {
	if c.u.Target != "" {
		return c.u.Target, nil
	}
	return Target()
}

// PreviousPath returns where the previous version is kept next to
// target: a hidden ".<name>.previous" in the same directory.
func PreviousPath(target string) string {
	return filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".previous")
}

// Install downloads rel and applies it with Apply. progress is as for
// Release.Install.
func (c *Checker) Install(ctx context.Context, rel *Release, progress func(done, total int64)) error {
	if c.u == nil {
		return ErrNoAsset
	}
	if err := olderThanTrial(rel, c.State().Trial); err != nil {
		return err
	}
	if err := rel.Download(ctx, progress); err != nil {
		return err
	}
	return c.apply(ctx, rel)
}

// Apply swaps a downloaded release into place like Release.Apply, but
// keeps the version it replaces at PreviousPath and records the trial
// in the State, for Start, Healthy and Rollback. If an earlier trial is
// still waiting for Healthy, its previous version, the last one known
// to work, is kept instead of the trial. A release older than that trial
// is refused.
//
// The new trial is saved before the swap, so that a swap is never left
// without its trial. If the save fails, Apply changes nothing. If the
// swap fails, the earlier trial is put back (and saved). If the program
// stops between the save and the swap, or putting the earlier trial back
// cannot be saved, the saved trial names a version that is not running:
// the next Start forgets it and removes the previous copy, as when the
// program is replaced by other means, so the running version is then
// not watched for failed starts.
//
// An update that needs administrator rights (Updater.Elevate) keeps no
// previous version, so Start cannot roll it back.
func (c *Checker) Apply(rel *Release) error { return c.apply(context.Background(), rel) }

func (c *Checker) apply(ctx context.Context, rel *Release) error {
	if c.u == nil {
		return ErrNoAsset
	}
	if rel.staged == "" {
		return errors.New("update: nothing downloaded")
	}
	prev := PreviousPath(rel.target)
	c.mu.Lock()
	old := c.st.Trial
	c.mu.Unlock()
	if err := olderThanTrial(rel, old); err != nil {
		return err
	}
	// What the swap replaces: the earlier trial's version if there is
	// one (installed, maybe not yet running), else the running one.
	t := Trial{From: c.u.Version}
	if old.Version != "" {
		t.From = old.Version
	}
	swap := rel.Apply
	keepOld := false
	if old.Version != "" && old.PreviousSHA256 != "" {
		if _, err := os.Lstat(prev); err == nil {
			keepOld = true
		}
	}
	if rel.private != "" {
		swap = func() error { return rel.applyElevated(ctx) }
	}
	if keepOld {
		t = old
	} else if rel.private != "" {
		// Only an administrator could keep it, or put it back.
	} else if sum, err := pathSum(rel.target); errors.Is(err, fs.ErrNotExist) {
		// Nothing installed to keep: no rollback for this one.
	} else if err != nil {
		return err
	} else {
		t.PreviousSHA256 = hex.EncodeToString(sum)
		swap = func() error { return rel.apply(prev) }
	}
	t.Version, t.Notes, t.Starts = rel.Version, rel.Notes, 0
	if err := c.change(func(st *State) { st.Trial = t }); err != nil {
		c.mu.Lock()
		c.st.Trial = old
		c.mu.Unlock()
		return err
	}
	if err := swap(); err != nil {
		return errors.Join(err, c.change(func(st *State) { st.Trial = old }))
	}
	return nil
}

// pathSum hashes a file, or a directory with treeSum.
func pathSum(name string) ([]byte, error) {
	st, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return treeSum(name)
	}
	return stagedFileSum(name)
}

// Start records a start of the running version (Updater.Version). Call
// it once, early in each start, before Healthy.
//
// When the running version is the trial and has already been started
// MaxStarts times without Healthy, Start rolls back to the previous
// version and returns ErrRolledBack (or the rollback's error): the
// program should then Restart. With MaxStarts 0 the trial is marked
// healthy instead. When the running version is not the trial (it was
// replaced by other means), the trial is forgotten and the previous
// copy removed. Start does nothing for a program a package manager
// updates.
//
// Only ErrRolledBack asks the program to restart; log any other error
// and go on. When the rollback finds no previous copy (ErrNoPrevious),
// Start forgets the trial and returns ErrNoPrevious that one time. When
// the previous copy no longer matches its hash (ErrChecksum), Start
// leaves the trial and the copy as they are and returns that error at
// each start, without rolling back, until Healthy clears the trial.
func (c *Checker) Start() error {
	if c.u == nil || Managed() != "" {
		return nil
	}
	c.mu.Lock()
	t := c.st.Trial
	c.mu.Unlock()
	if t.Version == "" {
		return nil
	}
	if Compare(t.Version, c.u.Version) != 0 {
		return c.forget()
	}
	if c.MaxStarts <= 0 {
		return c.Healthy()
	}
	if t.Starts >= c.MaxStarts {
		err := c.Rollback()
		if errors.Is(err, ErrNoPrevious) {
			// Nothing to go back to: stop counting, or every
			// later start would fail the same way.
			return errors.Join(err, c.forget())
		}
		if err != nil {
			return err
		}
		return ErrRolledBack
	}
	return c.change(func(st *State) { st.Trial.Starts++ })
}

// Healthy marks the running version as working: if it is the trial,
// the previous version is removed and the trial forgotten. Call it once
// the program has started correctly.
func (c *Checker) Healthy() error {
	if c.u == nil {
		return nil
	}
	c.mu.Lock()
	v := c.st.Trial.Version
	c.mu.Unlock()
	if v == "" || Compare(v, c.u.Version) != 0 {
		return nil
	}
	return c.forget()
}

// forget removes the previous copy and clears the trial. A copy that
// cannot be removed (on Windows, the old executable may still be
// exiting) is left for the next Apply, which replaces it.
func (c *Checker) forget() error {
	if target, err := c.target(); err == nil {
		os.RemoveAll(PreviousPath(target))
	}
	return c.change(func(st *State) { st.Trial = Trial{} })
}

// Rollback puts the previous version kept by Apply back in place of the
// trial, marks the trial's version as skipped so that it is not offered
// again, and forgets the trial. The running program is not affected
// until it restarts (Restart). It returns ErrNoPrevious when there is
// no trial or its previous copy is gone, and an error wrapping
// ErrChecksum, leaving everything as it is, when the previous copy no
// longer matches its hash.
func (c *Checker) Rollback() error {
	if c.u == nil {
		return ErrNoPrevious
	}
	c.mu.Lock()
	t := c.st.Trial
	c.mu.Unlock()
	if t.Version == "" || t.PreviousSHA256 == "" {
		return ErrNoPrevious
	}
	target, err := c.target()
	if err != nil {
		return err
	}
	prev := PreviousPath(target)
	if _, err := os.Lstat(prev); errors.Is(err, fs.ErrNotExist) {
		return ErrNoPrevious
	}
	sum, err := hex.DecodeString(t.PreviousSHA256)
	if err != nil {
		return fmt.Errorf("%w: bad previous_sha256", ErrChecksum)
	}
	r := &Release{target: target, staged: prev, stagedSum: sum}
	if err := r.reverify(); err != nil {
		if errors.Is(err, ErrChecksum) {
			return fmt.Errorf("%w: the previous version changed", ErrChecksum)
		}
		return err
	}
	if err := r.apply(""); err != nil {
		return err
	}
	return c.change(func(st *State) {
		st.Skipped = t.Version
		st.Trial = Trial{}
	})
}
