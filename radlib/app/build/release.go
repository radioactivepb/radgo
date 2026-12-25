package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"git.radon.win/radon/radgo/radlib/crypto/minisign"
)

// files returns the regular files among the outputs of steps, sorted.
// Directories (such as a .app bundle) are skipped: archive them first.
func files(steps []*Step) []string {
	var out []string
	for _, s := range steps {
		for _, p := range s.outputsNow() {
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
				out = append(out, p)
			}
		}
	}
	return dedupSorted(out)
}

func (b *Builder) ownAll(ts []*Step) []*Step {
	out := make([]*Step, len(ts))
	for i, t := range ts {
		out[i] = b.own(t)
	}
	return out
}

// ChecksumsOptions configure [Builder.Checksums]. The zero value writes
// OutDir/SHA256SUMS.
type ChecksumsOptions struct {
	// File is the file to write, as a slash-separated path below OutDir
	// (not the project root), such as "SHA256SUMS-windows.txt". Empty
	// means "SHA256SUMS". A folder, as in "windows/SHA256SUMS.txt", suits
	// files that are all in that folder. A release holds its files by
	// name alone, so sums files that are published together need
	// different names.
	File string
}

// Checksums adds a step that writes a file of SHA-256 sums, in the format
// sha256sum -c reads, for the regular files the steps in from output
// (directories are skipped), named relative to the folder of the sums
// file, so that sha256sum -c works there. [Builder.Publish] takes only a
// sums file whose files are all in its own folder, as a release lists
// files by name alone. It depends on from and is cacheable. A build can have several, each with its own
// ChecksumsOptions.File: of two that write one file, [Builder.Run] fails
// when the one made later is to run. It panics if File is not a path
// below OutDir, and like [Builder.Step].
func (b *Builder) Checksums(name string, opt *ChecksumsOptions, from ...*Step) *Step {
	o := ChecksumsOptions{}
	if opt != nil {
		o = *opt
	}
	if o.File == "" {
		o.File = "SHA256SUMS"
	}
	if !insideFolder(o.File) {
		panic(fmt.Sprintf("build: Checksums: File %q is not below the output directory", o.File))
	}
	deps := b.ownAll(from)
	out := filepath.Join(b.outDir, filepath.FromSlash(o.File))
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		var sb strings.Builder
		for _, p := range files(deps) {
			if p == out {
				continue
			}
			sum, err := fileHash(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(filepath.Dir(out), p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&sb, "%s  %s\n", sum, filepath.ToSlash(rel))
		}
		return writeAtomic(out, []byte(sb.String()), 0o644)
	})
	s.DependOn(from...).Key(o.File).Outputs(out)
	s.claim(out, "set ChecksumsOptions.File for one of them, or give one step the files of both")
	s.sums = true
	return s
}

// SignOptions configure [Builder.Sign].
type SignOptions struct {
	// KeyFile is the minisign secret key file, relative to the project
	// root, or starting with "~/" for the home directory. Required.
	KeyFile string
	// Password returns the key's password. Nil means the key is not
	// encrypted (minisign -G -W).
	Password func() ([]byte, error)
	// TrustedComment is signed with each file. Empty means
	// "file:NAME" with the file's base name.
	TrustedComment string
}

// Sign adds a step that signs each regular file the steps in from
// output with minisign (crypto/minisign, prehashed signatures as the
// minisign tool writes them), writing FILE.minisig next to it. Verify
// with minisign -Vm FILE -p KEY.pub, or app/update. It depends on from
// and is cacheable; the key file is one of its inputs. Signing fails if
// the key cannot be read or decrypted. It panics if opt or
// opt.KeyFile is empty, and like [Builder.Step].
func (b *Builder) Sign(name string, opt *SignOptions, from ...*Step) *Step {
	if opt == nil || opt.KeyFile == "" {
		panic("build: Sign needs a KeyFile")
	}
	o := *opt
	keyFile := o.KeyFile
	if rest, ok := strings.CutPrefix(keyFile, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			keyFile = filepath.Join(home, rest)
		}
	}
	keyFile = b.abs(keyFile, "")
	deps := b.ownAll(from)
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		data, err := os.ReadFile(keyFile)
		if err != nil {
			return err
		}
		var pw []byte
		if o.Password != nil {
			if pw, err = o.Password(); err != nil {
				return err
			}
		}
		key, err := minisign.ParsePrivateKey(data, pw)
		if err != nil {
			return err
		}
		for _, p := range files(deps) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if strings.HasSuffix(p, ".minisig") {
				continue
			}
			comment := o.TrustedComment
			if comment == "" {
				comment = "file:" + filepath.Base(p)
			}
			sig, err := signFile(key, p, comment)
			if err != nil {
				return err
			}
			if err := writeAtomic(p+".minisig", sig, 0o644); err != nil {
				return err
			}
		}
		return nil
	})
	s.DependOn(from...).Key(o.TrustedComment).Inputs(keyFile)
	// Which outputs are files (and so get a signature) is only known
	// once they exist.
	s.dynOutputs = func() []string {
		var sigs []string
		for _, p := range files(deps) {
			if !strings.HasSuffix(p, ".minisig") {
				sigs = append(sigs, p+".minisig")
			}
		}
		return sigs
	}
	return s
}

func signFile(key *minisign.PrivateKey, path, comment string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return minisign.SignReader(key, f, comment)
}

// Release describes a release on a Forgejo, Gitea or GitHub server for
// [Builder.Publish].
type Release struct {
	// Server is the server's base URL, such as "https://codeberg.org".
	// "https://github.com" publishes to GitHub (Experimental: new in 0.6,
	// not yet tried on GitHub itself); any other server is
	// taken to be Forgejo or Gitea. It must be https, because the token
	// is sent with every request (http is allowed for localhost only).
	Server string
	// Repo is "owner/name".
	Repo string
	// Tag names the release. If the tag does not exist the server
	// creates it at Target. Required.
	Tag string
	// Target is the branch or commit for a new tag. Empty means the
	// repository's default branch.
	Target string
	// Title is the release's name. Empty means Tag.
	Title string
	// Notes are the release notes, in Markdown.
	Notes string
	// Draft and Prerelease mark a new release.
	Draft, Prerelease bool
	// Token is an access token with write access to the repository.
	// Read it from the environment in build.go; never commit it.
	Token string
	// KeepExisting leaves a file that the release already has, by name,
	// instead of replacing it.
	KeepExisting bool
	// Client makes the requests. Nil means http.DefaultClient. Redirects
	// to plain http (except to localhost) are refused.
	Client *http.Client
}

// Publish adds a step that uploads the regular files the steps in from
// output (including the .minisig files of a [Builder.Sign] step) to a
// release, creating the release if its tag has none. An existing
// release keeps its title and notes; an asset with the same name as an
// upload is replaced, unless Release.KeepExisting is set. A release lists
// files by name alone, so the step fails before any request if two of its
// files have the same name, or a sums file of [Builder.Checksums] lists a
// name with a "/" (on GitHub, or a space). It fails after an upload that
// the server stored under another name. The files of Checksums steps,
// signatures and .zsync files are
// uploaded last. When rel.Tag
// holds [Builder.Version] and that is not a tagged, unmodified commit
// (and no -Dversion was given), the step fails, so that a stray run
// cannot create a tag on the server. It depends on from and is never cached. It fails
// with an error naming the HTTP status when the server refuses a
// request, and when Token is empty. On GitHub, which turns spaces in
// file names into dots, an asset is matched by that name. It panics if
// rel, rel.Server, rel.Repo or rel.Tag is empty, and like
// [Builder.Step].
func (b *Builder) Publish(name string, rel *Release, from ...*Step) *Step {
	if rel == nil || rel.Server == "" || rel.Repo == "" || rel.Tag == "" {
		panic("build: Publish needs Server, Repo and Tag")
	}
	r := *rel
	deps := b.ownAll(from)
	return b.newStep(name, func(ctx context.Context, run *Run) error {
		if _, given := b.defines["version"]; !given {
			if v := b.Version(); !taggedVersion(v) && tagEmbeds(r.Tag, v) {
				return fmt.Errorf("publish: version %q is not a tagged, unmodified commit: tag the commit, pass -Dversion=..., or set a Tag without the version", v)
			}
		}
		if r.Token == "" {
			return errors.New("publish: no token")
		}
		if err := secureURL(r.Server); err != nil {
			return fmt.Errorf("publish: server %w", err)
		}
		c := &forge{rel: &r, client: r.Client, github: isGitHub(r.Server)}
		uploads, err := releaseFiles(files(deps), b.sumsFiles(), c.github)
		if err != nil {
			return err
		}
		for _, p := range uploads {
			if b.sumsFiles()[p] {
				if err := checkPublishedSums(p, c.github); err != nil {
					return err
				}
			}
		}
		if c.client == nil {
			c.client = http.DefaultClient
		}
		c.client = secureClient(c.client)
		info, err := c.release(ctx)
		if err != nil {
			return err
		}
		have := map[string]int64{}
		for _, a := range info.Assets {
			have[a.Name] = a.ID
		}
		for _, p := range uploads {
			n := filepath.Base(p)
			asset := assetName(n, c.github)
			if id, ok := have[asset]; ok {
				if r.KeepExisting {
					run.Logf("%s is already on the release", n)
					continue
				}
				del := fmt.Sprintf("releases/%d/assets/%d", info.ID, id)
				if c.github {
					del = fmt.Sprintf("releases/assets/%d", id)
				}
				if err := c.do(ctx, http.MethodDelete, del, nil, "", nil); err != nil {
					return err
				}
			}
			run.Logf("uploading %s", n)
			if err := c.upload(ctx, info, p); err != nil {
				return err
			}
		}
		return nil
	}).DependOn(from...)
}

// assetName is the name a file called name has on a release.
func assetName(name string, github bool) string {
	if github {
		return strings.ReplaceAll(name, " ", ".")
	}
	return name
}

// sumsFiles are the files the Checksums steps write.
func (b *Builder) sumsFiles() map[string]bool {
	out := map[string]bool{}
	for _, s := range b.order {
		if s.sums {
			for _, p := range s.outputsNow() {
				out[p] = true
			}
		}
	}
	return out
}

// checkPublishedSums refuses a sums file that would not verify beside the
// files of a release, which are listed by name alone.
func checkPublishedSums(p string, github bool) error {
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(data)) {
		_, n, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "  ")
		if ok && (strings.Contains(n, "/") || assetName(n, github) != n) {
			return fmt.Errorf("publish: %s lists %q, which is not the name of a file on the release: publish sums of files beside the sums file, without spaces in their names", filepath.Base(p), n)
		}
	}
	return nil
}

// releaseFiles returns paths in the order to upload them. A release holds
// its files by name alone, so two of one name are an error. Checksums,
// signatures and .zsync files go last: after a failed upload the release
// then lacks them, and does not name files it does not have.
func releaseFiles(paths []string, sums map[string]bool, github bool) ([]string, error) {
	seen := map[string]string{}
	var first, last []string
	for _, p := range paths {
		n := filepath.Base(p)
		asset := assetName(n, github)
		if q, ok := seen[asset]; ok {
			if q == p {
				continue
			}
			return nil, fmt.Errorf("publish: %s and %s would both be %s on the release", q, p, asset)
		}
		seen[asset] = p
		if sums[p] || n == "SHA256SUMS" || strings.HasSuffix(n, ".minisig") || strings.HasSuffix(n, ".zsync") {
			last = append(last, p)
		} else {
			first = append(first, p)
		}
	}
	return append(first, last...), nil
}

// isGitHub reports whether server is github.com.
func isGitHub(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "github.com" || h == "api.github.com" || h == "www.github.com"
}

// forge talks to the release API of Forgejo and Gitea, or of GitHub,
// which differ in their base path and in how assets are handled.
type forge struct {
	rel    *Release
	client *http.Client
	github bool
}

type releaseInfo struct {
	ID        int64  `json:"id"`
	TagName   string `json:"tag_name"`
	Draft     bool   `json:"draft"`
	UploadURL string `json:"upload_url"` // GitHub only
	Assets    []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"assets"`
}

func (c *forge) url(path string) string {
	if c.github {
		return "https://api.github.com/repos/" + c.rel.Repo + "/" + path
	}
	return strings.TrimSuffix(c.rel.Server, "/") + "/api/v1/repos/" + c.rel.Repo + "/" + path
}

// do sends a request and decodes a JSON answer into out (if not nil).
// A 404 is returned as errNotFound.
func (c *forge) do(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.url(path), body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return c.send(req, path, out)
}

// send adds the token to req, sends it and decodes a JSON answer into
// out (if not nil). what names the request in errors.
func (c *forge) send(req *http.Request, what string, out any) error {
	req.Header.Set("Authorization", "token "+c.rel.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		// The server's message says what it refused; its control
		// characters would reach the terminal.
		msg = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, msg)
		return fmt.Errorf("publish: %s %s: %d %s: %s", req.Method, what, resp.StatusCode, http.StatusText(resp.StatusCode), msg)
	}
	if p, ok := out.(*[]byte); ok {
		*p = data
	} else if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("publish: %s %s: %w", req.Method, what, err)
		}
	}
	return nil
}

var errNotFound = errors.New("publish: not found")

// release returns the release for the tag, creating it if needed.
func (c *forge) release(ctx context.Context) (*releaseInfo, error) {
	var info releaseInfo
	err := c.do(ctx, http.MethodGet, "releases/tags/"+url.PathEscape(c.rel.Tag), nil, "", &info)
	if err == nil {
		return &info, nil
	}
	if !errors.Is(err, errNotFound) {
		return nil, err
	}
	// GitHub does not find a draft by its tag: look through the newest
	// releases, or every run would make another draft.
	if c.github && c.rel.Draft {
		var list []releaseInfo
		if err := c.do(ctx, http.MethodGet, "releases?per_page=100", nil, "", &list); err != nil && !errors.Is(err, errNotFound) {
			return nil, err
		}
		for _, r := range list {
			if r.Draft && r.TagName == c.rel.Tag {
				return &r, nil
			}
		}
	}
	title := c.rel.Title
	if title == "" {
		title = c.rel.Tag
	}
	fields := map[string]any{
		"tag_name": c.rel.Tag, "name": title,
		"body": c.rel.Notes, "draft": c.rel.Draft, "prerelease": c.rel.Prerelease,
	}
	if c.rel.Target != "" {
		fields["target_commitish"] = c.rel.Target
	}
	body, _ := json.Marshal(fields)
	if err := c.do(ctx, http.MethodPost, "releases", bytes.NewReader(body), "application/json", &info); err != nil {
		if errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("publish: repository %s not found (or no access)", c.rel.Repo)
		}
		return nil, err
	}
	return &info, nil
}

// upload streams one file as a release attachment.
func (c *forge) upload(ctx context.Context, info *releaseInfo, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if c.github {
		return c.uploadGitHub(ctx, info, f)
	}
	id := info.ID
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, err := mw.CreateFormFile("attachment", filepath.Base(path))
		if err == nil {
			_, err = io.Copy(part, f)
		}
		if err == nil {
			err = mw.Close()
		}
		pw.CloseWithError(err)
	}()
	q := url.Values{"name": {filepath.Base(path)}}
	var answer []byte
	err = c.do(ctx, http.MethodPost, fmt.Sprintf("releases/%d/assets?%s", id, q.Encode()), pr, mw.FormDataContentType(), &answer)
	pr.CloseWithError(errors.New("publish: request ended")) // unblock the writer if the request stopped early
	if err != nil {
		return err
	}
	return checkStored(filepath.Base(path), answer)
}

// checkStored compares the name a server says it stored a file under with
// the one it should have: a renamed file is not the one SHA256SUMS names,
// and a later run would not find it to replace.
func checkStored(want string, answer []byte) error {
	var got struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(answer, &got) != nil || got.Name == "" || got.Name == want {
		return nil
	}
	return fmt.Errorf("publish: the server stored %q as %q: give the file a name it keeps", want, got.Name)
}

// uploadGitHub sends f as the body of a request to the release's upload
// address, which is on another host than the API.
func (c *forge) uploadGitHub(ctx context.Context, info *releaseInfo, f *os.File) error {
	base, _, _ := strings.Cut(info.UploadURL, "{")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host != "uploads.github.com" {
		// The token goes with the request.
		return fmt.Errorf("publish: unexpected upload address %q", info.UploadURL)
	}
	u.RawQuery = url.Values{"name": {filepath.Base(f.Name())}}.Encode()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), io.NopCloser(f))
	if err != nil {
		return err
	}
	req.ContentLength = fi.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	var answer []byte
	if err := c.send(req, "release asset", &answer); err != nil {
		return err
	}
	n := filepath.Base(f.Name())
	return checkStored(assetName(n, true), answer)
}
