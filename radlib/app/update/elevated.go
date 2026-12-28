package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/internal/vercmp"
	"git.radon.win/radon/radgo/radlib/sys/elevate"
)

// ElevateOptions configures updates with administrator rights
// (Updater.Elevate). The zero value is ready to use.
//
// Experimental: new in 1.3.
type ElevateOptions struct {
	// Window is the HWND that owns the prompt on Windows, so that it opens
	// in front. Zero means none.
	Window uintptr
	// Prerelease lets the helper install a pre-release ("2.0.0-beta.1")
	// over a release. Without it only a pre-release that runs already gets
	// a later one, whatever Updater.Prerelease says. Set it to a constant,
	// and only in a program whose users can choose pre-releases: any
	// program can then have the helper install one.
	Prerelease bool
}

// The helper's commands. A session is one begin, the program's bytes in
// order, and one finish.
const (
	cmdBegin  = "radgo.update.begin"
	cmdData   = "radgo.update.data"
	cmdFinish = "radgo.update.finish"
)

// Limits of the channel. []byte crosses it as base64, 4 bytes for 3.
const (
	maxHelperManifest  = 1 << 20
	maxHelperSignature = 64 << 10
	helperPiece        = 1 << 20
	helperMessage      = 2 << 20
)

type beginArgs struct {
	Manifest  []byte `json:"manifest"`
	Signature []byte `json:"signature"`
}

type dataArgs struct {
	Data []byte `json:"data"`
}

// helperConn is what applyElevated needs of an *elevate.Helper.
type helperConn interface {
	Call(ctx context.Context, cmd string, args, reply any, progress func(done, total int64)) error
	Close() error
}

// elevateSys is what tests replace: none may show a prompt.
var elevateSys = struct {
	start     func(ctx context.Context, opt *elevate.Options) (helperConn, error)
	checkPath func(p string) error
	// self opens the file this process runs from.
	self func() (*os.File, string, error)
	// publish opens the new program to others, with the old one's access
	// list, right before it goes into place.
	publish func(staged string, list []byte) error
	// probe tries to create a file.
	probe func(name string) error
}{
	start: func(ctx context.Context, opt *elevate.Options) (helperConn, error) {
		h, err := elevate.Start(ctx, opt)
		if err != nil {
			return nil, err // not a nil *Helper in the interface
		}
		return h, nil
	},
	checkPath: elevate.CheckPath,
	self:      openSelf,
	publish:   publish,
	probe: func(name string) error {
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		f.Close()
		return os.Remove(name)
	},
}

// signedUpdate is what the helper takes from a manifest.
type signedUpdate struct {
	version string
	asset   Asset
	size    int64 // of the program as it is installed
	sum     string
}

// readSigned checks a manifest by the helper's rules. The program runs it
// too, before the download, so that nobody is asked for a password for an
// update that the helper then refuses. Of u it uses only what ServeHelper
// says.
func readSigned(u *Updater, body, sig []byte) (*signedUpdate, error) {
	if len(body) > maxHelperManifest || len(sig) > maxHelperSignature {
		return nil, errors.New("update: the manifest is too large to update with administrator rights")
	}
	// Prerelease: helperTakes decides. The rest keeps its strict default.
	strict := &Updater{PublicKey: u.PublicKey, Version: u.Version, Name: u.Name, Elevate: u.Elevate, Prerelease: true}
	keys, err := strict.keys()
	if err != nil {
		return nil, err
	}
	if _, err := verify(keys, body, sig, false); err != nil {
		return nil, err
	}
	rel, err := strict.release(body)
	if err != nil {
		return nil, err
	}
	if rel == nil {
		return nil, fmt.Errorf("update: not newer than the installed version %s", u.Version)
	}
	if err := helperTakes(strict, rel.Version); err != nil {
		return nil, err
	}
	a := &rel.Asset
	if a.Archive {
		return nil, fmt.Errorf("update: an archive cannot be installed with administrator rights: %w", errors.ErrUnsupported)
	}
	// Never the download's own in their place: that may be compressed, and
	// a caller could then have the compressed bytes installed.
	if a.FileSize <= 0 || len(a.FileSHA256) != 2*sha256.Size {
		return nil, errors.New("update: the manifest lacks file_size or file_sha256, which updates with administrator rights need")
	}
	return &signedUpdate{rel.Version, *a, a.FileSize, a.FileSHA256}, nil
}

// helperTakes applies the helper's rules for versions, which are stricter
// than Check's: neither may be something Compare can only guess about, and
// a pre-release needs ElevateOptions.Prerelease.
func helperTakes(u *Updater, version string) error {
	for _, v := range []string{u.Version, version} {
		core, pre, _ := strings.Cut(vercmp.Trim(v), "-")
		ok := true
		for _, n := range strings.Split(core, ".") {
			_, err := strconv.ParseUint(n, 10, 64)
			ok = ok && err == nil
		}
		for _, n := range strings.Split(pre, ".") {
			// A number that Compare would compare as text.
			_, err := strconv.ParseUint(n, 10, 64)
			ok = ok && !errors.Is(err, strconv.ErrRange)
		}
		if !ok {
			return fmt.Errorf("update: %q is no version that can be updated with administrator rights", v)
		}
	}
	switch {
	case Compare(version, u.Version) <= 0:
		return fmt.Errorf("update: not newer than the installed version %s", u.Version)
	case heldBack(u.Version, version) && (u.Elevate == nil || !u.Elevate.Prerelease):
		return errors.New("update: the program does not take pre-releases with administrator rights (ElevateOptions.Prerelease)")
	}
	return nil
}

// packaged reports a path that a package manager owns.
func packaged(p string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return false
	}
	if strings.HasPrefix(p, "/usr/local/") {
		return false
	}
	for _, d := range []string{"/usr/", "/bin/", "/sbin/", "/lib/", "/lib64/", "/nix/", "/gnu/"} {
		if strings.HasPrefix(p, d) {
			return true
		}
	}
	return false
}

// prepareElevated sets r.private when the target's folder refuses the user
// and the helper can update the target. Everything that would make the
// helper refuse is found here, before a download and a prompt.
func (r *Release) prepareElevated() error {
	denied := elevateSys.probe(tempName(r.target, "new"))
	if !errors.Is(denied, fs.ErrPermission) {
		return denied
	}
	self, name, err := elevateSys.self()
	if err != nil {
		return errors.Join(denied, err)
	}
	self.Close()
	switch {
	case name != r.target:
		return fmt.Errorf("%w (only the running program itself can be updated with administrator rights)", denied)
	case packaged(r.target):
		return fmt.Errorf("%w (%s belongs to the system's packages)", ErrManaged, r.target)
	case r.u.Name == "":
		return errors.New("update: Updater.Name must be set to update with administrator rights")
	}
	s, err := readSigned(r.u, r.body, r.sig)
	if err != nil {
		return err
	}
	if s.asset.OS != r.Asset.OS || s.asset.Arch != r.Asset.Arch || !strings.EqualFold(s.sum, r.Asset.FileSHA256) {
		return errors.New("update: Updater.OS and Arch must be the program's own to update with administrator rights")
	}
	if err := elevateSys.checkPath(r.target); err != nil {
		return errors.Join(denied, err)
	}
	r.private, err = os.MkdirTemp("", "update-*")
	return err
}

// checkElevated checks the staged file against what the helper will ask of
// it.
func (r *Release) checkElevated() error {
	st, err := os.Lstat(r.staged)
	if err != nil {
		return err
	}
	if st.Size() != r.Asset.FileSize || checkHash(r.stagedSum, r.Asset.FileSHA256) != nil {
		return fmt.Errorf("%w: the program is not what the manifest signs as file_size and file_sha256", ErrChecksum)
	}
	return nil
}

// applyElevated has the helper put the staged file in place. The staged
// file stays when the user refuses, so that Apply can be tried again.
func (r *Release) applyElevated(ctx context.Context) error {
	if err := r.reverify(); err != nil {
		r.Discard()
		return err
	}
	f, err := os.Open(r.staged)
	if err != nil {
		return err
	}
	defer f.Close()
	h, err := elevateSys.start(ctx, &elevate.Options{Window: r.u.Elevate.Window, MaxMessage: helperMessage})
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	defer h.Close()
	if err := h.Call(ctx, cmdBegin, beginArgs{r.body, r.sig}, nil, nil); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	b := make([]byte, helperPiece)
	for {
		n, err := io.ReadFull(f, b)
		if n > 0 {
			if err := h.Call(ctx, cmdData, dataArgs{b[:n]}, nil, nil); err != nil {
				return fmt.Errorf("update: %w", err)
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if err := h.Call(ctx, cmdFinish, nil, nil, nil); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	f.Close()
	r.Discard()
	return nil
}

// ServeHelper runs the helper that puts an update in place with
// administrator rights, for a program that sets Elevate. Call it first in
// main when elevate.IsHelper(os.Args), before flags, settings and logging,
// and exit when it returns: what runs before it runs with administrator
// rights in the caller's environment, package init functions included. Of
// u it uses PublicKey, Version, Name and Elevate.Prerelease, which must be
// constants of the program.
//
// The helper installs any release that is signed for this program and newer
// than itself, once for each start, and starts nothing.
//
// s may be nil. A program whose helper has commands of its own gives its
// Server here instead of calling elevate.Serve; ServeHelper adds its
// commands to a copy of it, whose MaxMessage is at least 2 MiB. Names that
// start with "radgo." are taken.
//
// Experimental: new in 1.3.
func (u *Updater) ServeHelper(ctx context.Context, s *elevate.Server) error {
	var srv elevate.Server
	if s != nil {
		srv = *s
	}
	h, err := newUpdateHelper(u)
	if err != nil {
		return err
	}
	defer h.close()
	cmds := h.commands()
	for name := range srv.Commands {
		if strings.HasPrefix(name, "radgo.") {
			return fmt.Errorf("update: the helper command name %q is taken", name)
		}
	}
	maps.Copy(cmds, srv.Commands)
	srv.Commands = cmds
	srv.MaxMessage = max(srv.MaxMessage, helperMessage)
	return elevate.Serve(ctx, &srv)
}

// updateHelper is the state of the helper: one update. All it is given is
// hostile until begin has checked the signature.
type updateHelper struct {
	u    Updater
	self *os.File // the file this process runs from
	name string

	mu     sync.Mutex
	begun  bool
	unlock func()
	want   *signedUpdate
	old    fs.FileInfo // of self, whose permissions the new program gets
	f      *os.File    // the new program, on the old one's drive
	path   string
	hash   hash.Hash
	n      int64
}

// newUpdateHelper runs before elevate.Serve has reset the environment, so
// it only opens the running program: from here on another file at its path
// is noticed.
func newUpdateHelper(u *Updater) (*updateHelper, error) {
	if u.Name == "" || u.Version == "" {
		return nil, errors.New("update: the helper needs Updater.Name and Updater.Version")
	}
	self, name, err := elevateSys.self()
	if err != nil {
		return nil, fmt.Errorf("update: finding the running program: %w", err)
	}
	return &updateHelper{u: *u, self: self, name: name}, nil
}

func (h *updateHelper) commands() map[string]elevate.Handler {
	return map[string]elevate.Handler{
		cmdBegin: func(_ context.Context, r *elevate.Request) (any, error) {
			var a beginArgs
			if err := r.Decode(&a); err != nil {
				return nil, err
			}
			return nil, h.begin(a.Manifest, a.Signature)
		},
		cmdData: func(_ context.Context, r *elevate.Request) (any, error) {
			var a dataArgs
			if err := r.Decode(&a); err != nil {
				return nil, err
			}
			return nil, h.data(a.Data)
		},
		cmdFinish: func(ctx context.Context, _ *elevate.Request) (any, error) { return nil, h.finish(ctx) },
	}
}

var errHelperOrder = errors.New("update: the helper's commands are out of order")

// begin checks what the caller wants to install and makes room for it.
func (h *updateHelper) begin(body, sig []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.begun {
		return errHelperOrder
	}
	h.begun = true
	want, err := readSigned(&h.u, body, sig)
	if err != nil {
		return err
	}
	if packaged(h.name) {
		return ErrManaged
	}
	// Any program can start this one, wherever a copy of it lies.
	if err := elevateSys.checkPath(h.name); err != nil {
		return err
	}
	if h.unlock, err = lockTarget(h.name); err != nil {
		return fmt.Errorf("update: another update is running: %w", err)
	}
	if err := h.unchanged(); err != nil {
		return err
	}
	if h.old, err = h.self.Stat(); err != nil {
		return err
	}
	// With the lock held, these are of an update that was cut off. Tags of
	// the helper's own: the program run by root stages without the lock.
	removeTemps(h.name, helperNewTag, removeStaged)
	removeTemps(h.name, helperOldTag, os.Remove)
	f, err := stage(h.name)
	if err != nil {
		return err
	}
	h.want, h.f, h.path, h.hash = want, f, f.Name(), sha256.New()
	return nil
}

// unchanged checks that the program at the target's path is still the one
// this process runs. Another update may have replaced it, and the version
// this one was compared with is then the wrong one.
func (h *updateHelper) unchanged() error {
	a, err := h.self.Stat()
	if err != nil {
		return err
	}
	f, err := os.Open(h.name)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(a, b) {
		return errors.New("update: the program was replaced meanwhile; restart it first")
	}
	return nil
}

func (h *updateHelper) data(b []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.f == nil:
		return errHelperOrder
	case len(b) == 0 || int64(len(b)) > h.want.size-h.n:
		h.drop()
		return fmt.Errorf("%w: not the size the manifest signs", ErrChecksum)
	}
	if _, err := h.f.Write(b); err != nil {
		h.drop()
		return err
	}
	h.hash.Write(b)
	h.n += int64(len(b))
	return nil
}

func (h *updateHelper) finish(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.f == nil {
		return errHelperOrder
	}
	defer h.drop()
	if h.n != h.want.size {
		return fmt.Errorf("%w: got %d bytes, want %d", ErrChecksum, h.n, h.want.size)
	}
	if err := checkHash(h.hash.Sum(nil), h.want.sum); err != nil {
		return err
	}
	// Only now may others use it: programs trust what lies in this folder.
	// On Windows that waits for swap.
	if err := openToOthers(h.f, h.old); err != nil {
		return err
	}
	if err := h.f.Sync(); err != nil {
		return err
	}
	if err := h.f.Close(); err != nil {
		return err
	}
	if err := h.unchanged(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err // the caller has gone
	}
	// Windows cannot move the running program aside while it is open here.
	h.self.Close()
	return h.swap()
}

// The tempName tags of the helper's files.
const (
	helperNewTag = "admin-new"
	helperOldTag = "admin-old"
)

// swap puts the new program in the old one's place. Where the old one has
// to be moved aside first, nobody else can open the new one until then, or
// they could keep it from being moved: the program would be missing.
// Whatever a user can make wait, the old program's file, comes before that.
func (h *updateHelper) swap() error {
	if !replaceAside {
		if err := os.Rename(h.path, h.name); err != nil {
			return err
		}
		syncDir(filepath.Dir(h.name))
		return nil
	}
	list, err := accessList(h.name)
	if err != nil {
		return err
	}
	old := tempName(h.name, helperOldTag)
	if err := os.Rename(h.name, old); err != nil {
		return err
	}
	err = elevateSys.publish(h.path, list)
	if err == nil {
		err = os.Rename(h.path, h.name)
	}
	if err != nil {
		return errors.Join(err, os.Rename(old, h.name))
	}
	removeOld(old)
	return nil
}

// drop removes the new program if it is not in its place yet.
func (h *updateHelper) drop() {
	if h.f != nil {
		h.f.Close()
		unstage(h.path)
		h.f = nil
	}
}

func (h *updateHelper) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop()
	if h.unlock != nil {
		h.unlock()
		h.unlock = nil
	}
	h.self.Close()
}

// resolvedSelf is the running program's path without links.
func resolvedSelf() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}
