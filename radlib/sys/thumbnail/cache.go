package thumbnail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/internal/regfile"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
)

// readThumb reads and checks the thumbnail at p against src and the
// size's bound. It returns ErrNotFound (wrapped) for anything but a
// valid thumbnail, other than read errors. Anything but a regular file
// there is not opened: a named pipe would block for ever.
func readThumb(p string, src Source, size Size) ([]byte, error) {
	f, err := regfile.Open(p)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, regfile.ErrNotRegular) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, src.URI)
	}
	if err != nil {
		return nil, fmt.Errorf("thumbnail: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxThumbBytes+1))
	if err != nil {
		return nil, fmt.Errorf("thumbnail: %w", err)
	}
	if len(b) > maxThumbBytes {
		return nil, fmt.Errorf("%w: %s: thumbnail file over %d bytes", ErrNotFound, p, maxThumbBytes)
	}
	ti, err := readInfo(b)
	if err == nil {
		if ti.w == 0 || ti.h == 0 || ti.w > int(size) || ti.h > int(size) {
			err = fmt.Errorf("%d×%d image in the %s folder", ti.w, ti.h, size.folder())
		} else {
			err = ti.valid(src)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrNotFound, p, err)
	}
	return b, nil
}

// find returns the valid thumbnail of src at size and its path: the one
// under src.URI's name, else the one KDE keeps under its own spelling of
// the URI (see kdeURI).
func (c *Cache) find(src Source, size Size) (string, []byte, error) {
	p, err := c.lookup(src, size)
	if err != nil {
		return "", nil, err
	}
	b, err := readThumb(p, src, size)
	if k := kdeURI(src.URI); k != "" && errors.Is(err, ErrNotFound) {
		ks := src
		ks.URI = k
		kp := c.Path(k, size)
		if kb, kerr := readThumb(kp, ks, size); kerr == nil {
			return kp, kb, nil
		}
	}
	if err != nil {
		return "", nil, err
	}
	return p, b, nil
}

// Find returns the path of a valid thumbnail of src at size, for a
// program that hands paths to an image loader. It checks the
// thumbnail's chunks and size but does not decode its pixels.
//
// Errors: ErrNotFound when there is no valid thumbnail, ErrSize, and
// errors from reading the file.
func (c *Cache) Find(src Source, size Size) (string, error) {
	p, _, err := c.find(src, size)
	return p, err
}

func (c *Cache) lookup(src Source, size Size) (string, error) {
	if size.folder() == "" {
		return "", fmt.Errorf("%w: %d", ErrSize, size)
	}
	if err := src.check(); err != nil {
		return "", err
	}
	return c.Path(src.URI, size), nil
}

// Load returns the valid thumbnail of src at size, decoded. Only that
// size's folder is searched; a program that finds none may Load a larger
// size and shrink it with Scale.
//
// Errors: ErrNotFound when there is no valid thumbnail (none, out of
// date or damaged), ErrSize, and errors from reading the file.
func (c *Cache) Load(src Source, size Size) (image.Image, error) {
	p, b, err := c.find(src, size)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrNotFound, p, err)
	}
	return img, nil
}

// Save stores img as the thumbnail of src at size, replacing any
// thumbnail there. An image larger than size is shrunk with Scale first.
// The folders are made (mode 0700) when missing and the file is written
// atomically with mode 0600.
//
// Errors: ErrSize, an error for an invalid Source (empty or non-ASCII
// URI, zero MTime), and errors from writing.
func (c *Cache) Save(src Source, size Size, img image.Image) error {
	p, err := c.lookup(src, size)
	if err != nil {
		return err
	}
	b := img.Bounds()
	if b.Empty() {
		return errors.New("thumbnail: empty image")
	}
	if b.Dx() > int(size) || b.Dy() > int(size) {
		img = Scale(img, size)
	}
	return c.write(p, img, src)
}

func (c *Cache) write(p string, img image.Image, src Source) error {
	text := []string{"Thumb::URI", src.URI, "Thumb::MTime", strconv.FormatInt(src.MTime.Unix(), 10)}
	if src.Size > 0 {
		text = append(text, "Thumb::Size", strconv.FormatInt(src.Size, 10))
	}
	if src.MIME != "" {
		text = append(text, "Thumb::Mimetype", src.MIME)
	}
	if c.app != "" && printable(c.app) {
		text = append(text, "Software", c.app)
	}
	data, err := encode(img, text)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("thumbnail: %w", err)
	}
	if err := atomicfile.WriteFile(p, data, &atomicfile.Options{Perm: 0o600}); err != nil {
		return fmt.Errorf("thumbnail: %w", err)
	}
	// atomicfile keeps an existing file's mode; the standard wants 0600.
	if err := os.Chmod(p, 0o600); err != nil {
		return fmt.Errorf("thumbnail: %w", err)
	}
	return nil
}

// Failed reports whether this program (Options.App) recorded a failure
// for this version of src. Without an App, or for an invalid Source, it
// reports false.
func (c *Cache) Failed(src Source) bool {
	p := c.failPath(src.URI)
	if p == "" || src.check() != nil {
		return false
	}
	_, err := readThumb(p, src, Normal)
	return err == nil
}

// SaveFailure records that no thumbnail can be made of this version of
// src, in fail/<App>/, so that Failed reports it until the file changes.
//
// Errors: ErrNoApp without Options.App, an error for an invalid Source,
// and errors from writing.
func (c *Cache) SaveFailure(src Source) error {
	p := c.failPath(src.URI)
	if p == "" {
		return ErrNoApp
	}
	if err := src.check(); err != nil {
		return err
	}
	return c.write(p, image.NewNRGBA(image.Rect(0, 0, 1, 1)), src)
}

// Delete removes every thumbnail of uri: each size, and this program's
// failure record. Call it when the file is deleted or moved. Thumbnails
// that do not exist are not an error.
func (c *Cache) Delete(uri string) error {
	paths := []string{c.failPath(uri)}
	k := kdeURI(uri)
	for _, s := range sizes {
		paths = append(paths, c.Path(uri, s))
		if k != "" {
			paths = append(paths, c.Path(k, s))
		}
	}
	var errs []error
	for _, p := range paths {
		if p == "" {
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("thumbnail: %w", err))
		}
	}
	return errors.Join(errs...)
}

// Thumbnail returns a thumbnail of the image file at path, at most size
// pixels on each side. It returns the cached one when it is valid;
// otherwise it makes one with Make, saves it in the cache and returns
// it. A cached thumbnail that cannot be read is made anew too. When the file cannot be made into a thumbnail (not an image, an
// unsupported format, damaged, over a limit) the failure is recorded
// (with Options.App, and unless the file is empty or changed meanwhile)
// and later calls return ErrFailed at once, until the file changes.
// Anything but a regular file (a folder, a named pipe, a device) is not
// opened: it returns ErrFailed, without a record.
//
// Errors: ErrInCache for a file inside the cache folder, ErrFailed
// (wrapping the cause when it happened just now), ErrSize, ctx.Err()
// when ctx ends, errors from finding or opening the file, and errors
// from saving the thumbnail. When only the save fails, the thumbnail is
// returned too. An I/O error while the open file is being read and
// decoded comes back as ErrFailed, wrapping it, and is not recorded, so
// a later call tries again.
func (c *Cache) Thumbnail(ctx context.Context, path string, size Size) (image.Image, error) {
	if size.folder() == "" {
		return nil, fmt.Errorf("%w: %d", ErrSize, size)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("thumbnail: %w", err)
	}
	if rel, err := filepath.Rel(c.dir, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("%w: %s", ErrInCache, path)
	}
	src, err := SourceFor(abs)
	if err != nil {
		return nil, fmt.Errorf("thumbnail: %w", err)
	}
	// Whatever is wrong with the cached one, the image can be made anew.
	if img, err := c.Load(src, size); err == nil {
		return img, nil
	}
	if c.Failed(src) {
		return nil, fmt.Errorf("%w: %s (recorded)", ErrFailed, path)
	}
	f, err := regfile.Open(abs)
	if errors.Is(err, regfile.ErrNotRegular) {
		return nil, fmt.Errorf("%w: %w", ErrFailed, err)
	}
	if err != nil {
		return nil, fmt.Errorf("thumbnail: %w", err)
	}
	img, err := Make(ctx, f, size, &c.make)
	f.Close()
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		// Record the failure only for a file that is still this version
		// and not empty: an empty file is most likely still being
		// written, and a record without Thumb::Size would also match
		// the finished file if it has the same mtime second.
		var pe *fs.PathError
		if !errors.As(err, &pe) && c.app != "" && src.Size > 0 && current(abs, src) {
			c.SaveFailure(src) // best effort: the cause is the error to report
		}
		return nil, fmt.Errorf("%w: %s: %w", ErrFailed, path, err)
	}
	// Save only what is still the file's current version.
	if !current(abs, src) {
		return img, nil
	}
	return img, c.Save(src, size, img)
}

// current reports whether the file at abs is still the version src.
func current(abs string, src Source) bool {
	now, err := SourceFor(abs)
	return err == nil && now.URI == src.URI && now.MTime.Equal(src.MTime) && now.Size == src.Size
}
