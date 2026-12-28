// Package update keeps a desktop program up to date from a signed
// release manifest: it checks for a newer version, downloads it (or a
// small binary patch against the installed version), verifies it, and
// swaps it in atomically.
//
// A release is described by a JSON Manifest published at a fixed URL,
// signed with minisign (crypto/minisign) in a file next to it
// (URL + ".minisig"). The program carries the public key, so a
// compromised server or mirror cannot push anything the release key did
// not sign; every download is also checked against the SHA-256 the
// manifest lists. TLS still matters for privacy, but not for integrity.
// Only prehashed minisign signatures (what current minisign writes by
// default, and what SignManifest writes) are accepted unless
// Updater.AllowLegacySignature is set. Apply hashes the staged update
// again before swapping it in, so one staged early and applied later
// (for example when the program quits) is refused if it was changed in
// between.
//
//	u := &update.Updater{
//		ManifestURL: "https://example.com/myapp/latest.json",
//		PublicKey:   "RWQ...", // minisign -P value, or a public key file
//		Version:     version,  // the running version
//	}
//	rel, err := u.Check(ctx)
//	if err != nil || rel == nil {
//		return err // nil, nil: already up to date
//	}
//	if ask("Update to " + rel.Version + "?\n\n" + rel.Notes) {
//		if err := rel.Install(ctx, nil); err != nil {
//			return err
//		}
//		update.Restart()
//	}
//
// What gets replaced is the running executable, the AppImage file, or
// the enclosing .app bundle (see Target). Executables may be published
// compressed (gzip, xz or Zstandard, detected from the content); a .app
// bundle is published as an archive (tar, compressed tar, or ZIP) and
// replaces the whole directory. Programs installed by Flatpak or Snap
// update through those, and Install returns ErrManaged.
//
// Patches. An Asset may list patches from earlier versions in bsdiff
// (compress/bsdiff) or Zstandard (`zstd --patch-from`) format. When the
// running version has one and the installed file is exactly the one the
// patch was made from, the patch is downloaded instead of the full file;
// if anything about it fails, the full file is used. MakePatch makes
// them; SignManifest signs the manifest at release time.
//
// One key for several programs. The signature covers the manifest only,
// not its URL, so set Manifest.Name and Updater.Name when a key signs
// more than one program; otherwise a server could answer one program's
// check with another's (correctly signed) manifest.
//
// Policy. A Checker wraps an Updater with what every self-updating
// program needs around Check and Install: checks on a schedule with
// jitter (Run), "skip this version" and "remind me later" (Skip, Later,
// ShouldOffer), and a trial for each installed update: the replaced
// version is kept next to the target until the new one calls Healthy,
// and Start rolls back to it if the new one keeps failing to start.
// Its State is a plain struct for the program's settings. The release
// notes are Manifest.Notes, and Trial.Notes after the restart.
//
// Notice only. A program that only says that a newer version is out, and
// installs nothing, needs no manifest or key: a Forge reads the newest
// release of a repository on GitHub, Forgejo or Gitea, and
// NewForgeChecker runs it on the same schedule. None of that is signed,
// so never run or install what such a release points to. A Forge's errors
// match ErrUnavailable when the server is the trouble, which an app need
// not show.
//
// Administrator rights. A program in Program Files, /opt or /usr/local
// cannot replace itself. With Updater.Elevate set, Download then keeps the
// update in a private temporary folder, and Apply asks for administrator
// rights through sys/elevate and lets a helper, this same program, put it
// in place. main hands over to the helper before anything else:
//
//	func main() {
//		u := &update.Updater{Name: "myapp", Version: version, PublicKey: "RWQ...",
//			ManifestURL: "https://example.com/myapp/latest.json",
//			Elevate: &update.ElevateOptions{}}
//		if elevate.IsHelper(os.Args) {
//			if err := u.ServeHelper(context.Background(), nil); err != nil {
//				fmt.Fprintln(os.Stderr, err)
//				os.Exit(1)
//			}
//			return
//		}
//		// ... the app
//	}
//
// Any program the user runs can call that helper once the user approves
// the prompt, so the helper checks everything again: the signature with
// the program's own key, the name (Updater.Name must be set), that the
// version is newer than its own, and the content's SHA-256. It takes no
// path from its caller, replaces only the file it was started from, and
// starts nothing. It installs any release that is signed for this program
// and newer than the installed one, so a caller can choose one the user did
// not ask for; a pre-release only with ElevateOptions.Prerelease. Name,
// Version, PublicKey and Elevate must be constants of the program there,
// not settings.
//
// Call Apply, or Install, when the user asks for the update and not on a
// schedule: it shows a password prompt. A user who refuses it gets
// elevate.ErrCancelled or elevate.ErrDenied; Apply can then be called
// again, and Discard removes the download. The Asset needs FileSize and
// FileSHA256, also when the download is not compressed: they are what the
// helper installs, and it does not guess them from the download's own.
// A Checker keeps no previous version of such an update, so it cannot roll
// it back. Not covered: archives (so .app bundles), an AppImage, a program
// that another one updates (Updater.Target), and on Linux what a package
// manager owns (/usr but not /usr/local; a .deb or .rpm that installs
// under /opt is not noticed, so leave Elevate nil in that build).
//
// The new program has the old one's group and mode, and on Windows the
// access list of its folder; entries given to the old file alone are not
// carried over. While a caller's session lasts, at most an hour, no other
// update gets in. On Windows an update fails, and changes nothing, while
// somebody holds the program's file open in a way that keeps it from being
// renamed, and two files stay beside the program: the lock file, and the
// old program until the next restart. If the channel breaks at the very
// end, Apply can report an error although the update is in place; the next
// start then runs the new version.
//
// Limits: a version is offered only when it is newer than the running
// one (Compare), and by a Checker only when it is not older than one
// installed and awaiting restart, which stops rollbacks to old signed
// releases, but a server can still withhold new releases; use the trusted comment or
// Manifest.Date if that matters. The directory swap for .app bundles is
// two renames, not one atomic exchange.
//
// Testing: the tests run on Linux. The Windows swap and rollback (the
// running executable moved aside first) and the macOS .app bundle swap
// are exercised there through the move-aside path and a bundle
// fixture, not on a real Windows machine. The tests, the bundle fixture
// among them, have also passed on a real Mac (Apple silicon, macOS 27);
// updating an installed app has not been tried there.
//
// An update with administrator rights has run in a Linux container as an
// ordinary user, through polkit's pkexec with a rule that says yes in
// place of a person, and was refused there for a copy of the program in
// the user's folder and for content that the manifest does not sign. It
// has not run behind a prompt that a person answered, or on Windows or
// macOS.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/crypto/minisign"
	"git.radon.win/radon/radgo/radlib/internal/redact"
	"git.radon.win/radon/radgo/radlib/internal/vercmp"
)

// Manifest describes the latest release.
type Manifest struct {
	// Name says which program the manifest is for. Set it, and
	// Updater.Name, when one key signs releases of several programs, so
	// a manifest for one cannot be served to another.
	Name    string    `json:"name,omitempty"`
	Version string    `json:"version"`
	Date    time.Time `json:"date,omitzero"`
	Notes   string    `json:"notes,omitempty"` // release notes (plain text or Markdown)
	Page    string    `json:"page,omitempty"`  // web page about the release
	Assets  []Asset   `json:"assets"`
}

// Asset is the download for one platform.
type Asset struct {
	OS   string `json:"os"`             // a GOOS value
	Arch string `json:"arch,omitempty"` // a GOARCH value; empty matches any (a universal macOS build)
	// URL of the download, absolute or relative to the manifest's URL.
	URL    string `json:"url"`
	Size   int64  `json:"size"`   // bytes, as downloaded
	SHA256 string `json:"sha256"` // hex, of the download
	// Archive marks a tar, compressed tar or ZIP holding a directory,
	// such as a .app bundle, that replaces the installed directory.
	Archive bool `json:"archive,omitempty"`
	// FileSize and FileSHA256 describe the installed file when the
	// download is compressed. Patches need FileSHA256, and updates with
	// administrator rights need both, compressed or not.
	FileSize   int64  `json:"file_size,omitempty"`
	FileSHA256 string `json:"file_sha256,omitempty"`
	// Patches from earlier versions to this one.
	Patches []Patch `json:"patches,omitempty"`
}

// Patch formats.
const (
	Bsdiff = "bsdiff" // BSDIFF40 (compress/bsdiff, bsdiff(1))
	Zstd   = "zstd"   // a Zstandard frame with the old file as a raw dictionary (zstd --patch-from)
)

// Patch is a binary patch from an earlier version.
type Patch struct {
	From       string `json:"from"`        // version the patch applies to
	FromSHA256 string `json:"from_sha256"` // hex SHA-256 of the installed file it applies to
	Format     string `json:"format"`      // Bsdiff or Zstd
	URL        string `json:"url"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
}

// Errors.
var (
	ErrNoAsset   = errors.New("update: the release has no download for this platform")
	ErrManaged   = errors.New("update: installed by a package manager that updates it")
	ErrSignature = errors.New("update: manifest signature is not valid")
	ErrChecksum  = errors.New("update: download does not match its checksum")
	ErrName      = errors.New("update: manifest is for a different program")

	// ErrUnavailable is matched by an error of [Forge.Check] when the
	// server could not be reached (no network, a failed TLS connection,
	// no answer in time) or said that it has trouble of its own (a 5xx
	// status, 408, 429, or GitHub's 403 for too many requests). An app
	// can stay quiet about it and try again later. It is not matched when
	// the caller cancelled. The error's text says what happened.
	//
	// Experimental: new in 1.2.
	ErrUnavailable = errors.New("update: the server is unavailable")
	// ErrNoRelease is matched by an error of [Forge.Check] when the
	// server answers 404: there is no release yet, or the repository does
	// not exist or is not public, which servers answer the same way.
	//
	// Experimental: new in 1.2.
	ErrNoRelease = errors.New("update: the server has no release")
)

// kindError is err, matching kind as well: errors.Is and errors.As reach
// both, and the text stays err's.
type kindError struct{ err, kind error }

func (e *kindError) Error() string   { return e.err.Error() }
func (e *kindError) Unwrap() []error { return []error{e.err, e.kind} }

// Updater checks for and installs updates. Only ManifestURL, PublicKey
// and Version are required.
type Updater struct {
	ManifestURL string
	// PublicKey holds the minisign public keys that may sign the
	// manifest: one-line keys or key files, several separated by
	// newlines (to rotate keys, ship both for a while).
	PublicKey string
	// Version is the running version, compared with Compare.
	Version string

	// Name, if set, must equal the manifest's Name, or Check returns
	// ErrName. Without it any manifest the key signed is accepted,
	// including one for another program released with the same key.
	Name string

	// Prerelease allows updating to versions with a pre-release part
	// ("2.0.0-beta.1"). The running version being a pre-release also
	// allows it. A running version that git describe made between tags
	// ("1.2.0-3-g1a2b3c4") is no pre-release for this, but may be offered
	// a later one of its kind.
	Prerelease bool
	// Client makes the requests; nil means http.DefaultClient.
	Client *http.Client
	// Target is what to replace; empty means Target().
	Target string
	// OS and Arch choose the asset; empty means runtime.GOOS and
	// runtime.GOARCH.
	OS, Arch string
	// MaxManifest caps the manifest size, in bytes; 0 means 1 MiB. A
	// negative value or math.MaxInt64 means no limit, for a trusted
	// server only: Check reads the whole manifest into memory before it
	// checks the signature, so any server or proxy on the path can then
	// send a response that uses up memory.
	MaxManifest int64
	// AllowLegacySignature accepts manifests signed in minisign's legacy
	// form (Ed25519 over the whole file, `minisign -S -l`; algorithm
	// "Ed"). By default only prehashed signatures ("ED", BLAKE2b-512,
	// what current minisign and SignManifest write) are accepted, so a
	// signature cannot be downgraded to the older form. Set it only for
	// a release pipeline that still signs with -l.
	AllowLegacySignature bool
	// Elevate, when not nil, lets the program update itself where only an
	// administrator can write, such as Program Files: Apply then asks for
	// administrator rights (sys/elevate). See "Administrator rights" in
	// the package doc; main must call ServeHelper.
	//
	// Experimental: new in 1.3.
	Elevate *ElevateOptions
}

// Release is a newer version found by Check.
type Release struct {
	Manifest
	// Asset is the download chosen for this platform.
	Asset Asset
	// Comment is the signature's trusted comment.
	Comment string

	u         *Updater
	base      *url.URL
	body, sig []byte // the manifest and its signature as received
	target    string
	private   string // a folder for the downloads when the target's own refuses them; Apply then needs the helper
	staged    string // file or directory ready to swap in
	stagedSum []byte // its SHA-256 (treeSum for a directory) when staged
}

// Check fetches and verifies the manifest. It returns nil and no error
// when the running version is current.
func (u *Updater) Check(ctx context.Context) (*Release, error) {
	keys, err := u.keys()
	if err != nil {
		return nil, err
	}
	base, err := redact.Parse(u.ManifestURL)
	if err != nil {
		return nil, err
	}
	limit := u.MaxManifest
	switch {
	case limit == 0:
		limit = 1 << 20
	case limit < 0, limit == math.MaxInt64:
		limit = math.MaxInt64 - 1 // no limit; get adds one
	}
	body, err := u.get(ctx, u.ManifestURL, limit)
	if err != nil {
		return nil, err
	}
	sig, err := u.get(ctx, u.ManifestURL+".minisig", 64<<10)
	if err != nil {
		return nil, fmt.Errorf("update: fetching signature: %w", err)
	}
	comment, err := verify(keys, body, sig, u.AllowLegacySignature)
	if err != nil {
		return nil, err
	}
	r, err := u.release(body)
	if r != nil {
		r.Comment, r.base, r.body, r.sig = comment, base, body, sig
	}
	return r, err
}

// release reads a manifest whose signature was checked. It returns nil and
// no error when that is no version to update to.
func (u *Updater) release(body []byte) (*Release, error) {
	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("update: manifest: %w", err)
	}
	if u.Name != "" && m.Name != u.Name {
		return nil, fmt.Errorf("%w: %q, want %q", ErrName, m.Name, u.Name)
	}
	if m.Version == "" {
		return nil, errors.New("update: manifest has no version")
	}
	if Compare(m.Version, u.Version) <= 0 {
		return nil, nil
	}
	if !u.Prerelease && heldBack(u.Version, m.Version) {
		return nil, nil
	}
	goos, goarch := u.OS, u.Arch
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	r := &Release{Manifest: m, u: u}
	found := false
	for _, a := range m.Assets {
		if a.OS == goos && a.Arch == goarch {
			r.Asset, found = a, true
			break
		}
		if a.OS == goos && a.Arch == "" && !found {
			r.Asset, found = a, true
		}
	}
	if !found {
		return r, ErrNoAsset
	}
	if r.Asset.URL == "" || r.Asset.Size <= 0 || len(r.Asset.SHA256) != 64 {
		return r, errors.New("update: manifest asset lacks url, size or sha256")
	}
	return r, nil
}

// heldBack reports whether version is a pre-release that the running
// version, current, does not ask for. An Updater without Prerelease and a
// Forge share the rule.
func heldBack(current, version string) bool {
	running, between := vercmp.Release(current)
	if !strings.Contains(vercmp.Trim(version), "-") || strings.Contains(running, "-") {
		return false
	}
	_, offeredBetween := vercmp.Release(version)
	return !between || !offeredBetween
}

func (u *Updater) keys() ([]*minisign.PublicKey, error) {
	var keys []*minisign.PublicKey
	var block []string
	flush := func() error {
		if len(block) == 0 {
			return nil
		}
		k, err := minisign.ParsePublicKey(strings.Join(block, "\n"))
		if err != nil {
			return err
		}
		keys = append(keys, k)
		block = nil
		return nil
	}
	for _, l := range strings.Split(u.PublicKey, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		block = append(block, l)
		if !strings.HasPrefix(l, "untrusted comment:") {
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("update: no public key")
	}
	return keys, nil
}

func verify(keys []*minisign.PublicKey, body, sig []byte, legacy bool) (string, error) {
	s, err := minisign.ParseSignature(sig)
	if err != nil {
		return "", ErrSignature
	}
	if !s.Prehashed && !legacy {
		return "", fmt.Errorf("%w: legacy (non-prehashed) signature; see Updater.AllowLegacySignature", ErrSignature)
	}
	known := false
	for _, k := range keys {
		if k.ID == s.KeyID {
			// Key IDs are random, not derived from the key, so two
			// keys may share one: try each.
			known = true
			if c, err := k.Verify(body, sig); err == nil {
				return c, nil
			}
		}
	}
	if known {
		return "", ErrSignature
	}
	return "", fmt.Errorf("%w: signed by unknown key %s", ErrSignature, s.KeyID)
}

func (u *Updater) client() *http.Client {
	if u.Client != nil {
		return u.Client
	}
	return http.DefaultClient
}

func (u *Updater) open(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		// Not resp.Status: its words are the server's own.
		return nil, fmt.Errorf("update: GET %s: %d %s", redact.URL(rawURL), resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return resp, nil
}

func (u *Updater) get(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	resp, err := u.open(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("update: %s is larger than %d bytes", redact.URL(rawURL), limit)
	}
	return b, nil
}

func (r *Release) resolve(ref string) (string, error) {
	p, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	return r.base.ResolveReference(p).String(), nil
}

func checkHash(sum []byte, want string) error {
	w, err := hex.DecodeString(want)
	if err != nil || len(w) != sha256.Size || string(w) != string(sum) {
		return ErrChecksum
	}
	return nil
}
