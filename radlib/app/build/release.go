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

// Checksums adds a step that writes OutDir/SHA256SUMS, in the format
// sha256sum -c reads, for the regular files the steps in from output
// (directories are skipped), named relative to OutDir. It depends on
// from and is cacheable. It panics like [Builder.Step].
func (b *Builder) Checksums(name string, from ...*Step) *Step {
	deps := b.ownAll(from)
	out := filepath.Join(b.outDir, "SHA256SUMS")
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
			rel, err := filepath.Rel(b.outDir, p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&sb, "%s  %s\n", sum, filepath.ToSlash(rel))
		}
		return writeAtomic(out, []byte(sb.String()), 0o644)
	})
	s.DependOn(from...).Key().Outputs(out)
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

// ForgejoRelease describes a release on a Forgejo or Gitea server for
// [Builder.Publish].
type ForgejoRelease struct {
	// Server is the server's base URL, such as "https://codeberg.org".
	// It must be https, because the token is sent with every request
	// (http is allowed for localhost only).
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
	// Client makes the requests. Nil means http.DefaultClient. Redirects
	// to plain http (except to localhost) are refused.
	Client *http.Client
}

// Publish adds a step that uploads the regular files the steps in from
// output (including the .minisig files of a [Builder.Sign] step) to a
// release, creating the release if its tag has none. An existing
// release keeps its title and notes; an asset with the same name as an
// upload is replaced. It depends on from and is never cached. It fails
// with an error naming the HTTP status when the server refuses a
// request, and when Token is empty. It panics if rel, rel.Server,
// rel.Repo or rel.Tag is empty, and like [Builder.Step].
func (b *Builder) Publish(name string, rel *ForgejoRelease, from ...*Step) *Step {
	if rel == nil || rel.Server == "" || rel.Repo == "" || rel.Tag == "" {
		panic("build: Publish needs Server, Repo and Tag")
	}
	r := *rel
	deps := b.ownAll(from)
	return b.newStep(name, func(ctx context.Context, run *Run) error {
		if r.Token == "" {
			return errors.New("publish: no token")
		}
		if err := secureURL(r.Server); err != nil {
			return fmt.Errorf("publish: server %w", err)
		}
		c := &forgejo{rel: &r, client: r.Client}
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
		for _, p := range files(deps) {
			n := filepath.Base(p)
			if id, ok := have[n]; ok {
				if err := c.do(ctx, http.MethodDelete, fmt.Sprintf("releases/%d/assets/%d", info.ID, id), nil, "", nil); err != nil {
					return err
				}
			}
			run.Logf("uploading %s", n)
			if err := c.upload(ctx, info.ID, p); err != nil {
				return err
			}
		}
		return nil
	}).DependOn(from...)
}

type forgejo struct {
	rel    *ForgejoRelease
	client *http.Client
}

type releaseInfo struct {
	ID     int64 `json:"id"`
	Assets []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"assets"`
}

func (c *forgejo) url(path string) string {
	return strings.TrimSuffix(c.rel.Server, "/") + "/api/v1/repos/" + c.rel.Repo + "/" + path
}

// do sends a request and decodes a JSON answer into out (if not nil).
// A 404 is returned as errNotFound.
func (c *forgejo) do(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.url(path), body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+c.rel.Token)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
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
		return fmt.Errorf("publish: %s %s: %s: %s", method, path, resp.Status, msg)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("publish: %s %s: %w", method, path, err)
		}
	}
	return nil
}

var errNotFound = errors.New("publish: not found")

// release returns the release for the tag, creating it if needed.
func (c *forgejo) release(ctx context.Context) (*releaseInfo, error) {
	var info releaseInfo
	err := c.do(ctx, http.MethodGet, "releases/tags/"+url.PathEscape(c.rel.Tag), nil, "", &info)
	if err == nil {
		return &info, nil
	}
	if !errors.Is(err, errNotFound) {
		return nil, err
	}
	title := c.rel.Title
	if title == "" {
		title = c.rel.Tag
	}
	body, _ := json.Marshal(map[string]any{
		"tag_name": c.rel.Tag, "target_commitish": c.rel.Target, "name": title,
		"body": c.rel.Notes, "draft": c.rel.Draft, "prerelease": c.rel.Prerelease,
	})
	if err := c.do(ctx, http.MethodPost, "releases", bytes.NewReader(body), "application/json", &info); err != nil {
		if errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("publish: repository %s not found (or no access)", c.rel.Repo)
		}
		return nil, err
	}
	return &info, nil
}

// upload streams one file as a release attachment.
func (c *forgejo) upload(ctx context.Context, id int64, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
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
	err = c.do(ctx, http.MethodPost, fmt.Sprintf("releases/%d/assets?%s", id, q.Encode()), pr, mw.FormDataContentType(), nil)
	pr.CloseWithError(errors.New("publish: request ended")) // unblock the writer if the request stopped early
	return err
}
