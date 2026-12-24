//go:build linux

package window

import (
	"errors"
	"io"
	"os"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// textMimes are the text types offered and accepted, best first.
var textMimes = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"}

type wlClipboard struct {
	dev   *wayland.DataDevice
	offer *wayland.DataOffer // the current selection, from any client
	src   *wayland.DataSource
	text  string // what src serves
	// data is what src serves when SetClipboardData set more than text
	// (wlclipdata_linux.go), nil otherwise; text is then its MimeText.
	data map[string][]byte

	pdev   *wayland.PrimaryDevice
	poffer *wayland.PrimaryOffer
	psrc   *wayland.PrimarySource
	ptext  string

	dnd dndState
}

func (b *wlBackend) setupDataDevice() {
	dev, err := b.dataMgr.GetDataDevice(b.seat)
	if err != nil {
		return
	}
	c := &b.clip
	c.dev = dev
	dev.OnDataOffer = func(o *wayland.DataOffer) {}
	dev.OnSelection = func(o *wayland.DataOffer) {
		if c.offer != nil && c.offer != o {
			c.offer.Destroy()
		}
		c.offer = o
	}
	b.setupDnD(dev)
}

func (b *wlBackend) setupPrimary() {
	dev, err := b.primaryMgr.GetDevice(b.seat)
	if err != nil {
		return
	}
	c := &b.clip
	c.pdev = dev
	dev.OnSelection = func(o *wayland.PrimaryOffer) {
		if c.poffer != nil && c.poffer != o {
			c.poffer.Destroy()
		}
		c.poffer = o
	}
}

// Limits on serving data to another client's pipe (#264). The fd comes
// from the other client, which may never read it.
const (
	// maxServing is the most transfers running at once, in the whole
	// process: each holds an fd and a goroutine until its reader is
	// done or dropped.
	maxServing = 32
	// serveChunk is how much is written under one deadline: what a
	// pipe holds by default.
	serveChunk = 64 << 10
)

// serveStall is how long a reader may take nothing before its transfer
// is dropped. Tests shorten it.
var serveStall = 5 * time.Second

// serveTotal is the longest one transfer may take, however steadily its
// reader reads: a reader that drips a few bytes now and then would
// otherwise keep its slot for good, and maxServing of them would leave
// every other paste empty. Tests shorten it.
var serveTotal = 60 * time.Second

// serveSlots holds one token per transfer running; see maxServing.
var serveSlots = make(chan struct{}, maxServing)

// serve writes data to fd and closes it, from a goroutine, so a slow
// reader never stalls the event loop. A reader that takes nothing for
// serveStall gets what it was sent so far and then the end of the
// data; one that keeps reading gets it all, unless the whole transfer
// takes longer than serveTotal. With
// maxServing transfers already running the fd is closed at once (an
// empty paste), so readers that do not read cannot use up the process's
// file descriptors. data is text or bytes (the rich clipboard's types,
// #303).
func serve[T string | []byte](fd int, data T) {
	select {
	case serveSlots <- struct{}{}:
	default:
		syscall.Close(fd)
		return
	}
	// Non-blocking, so the file is served by the runtime's poller: a
	// write that waits parks its goroutine instead of sitting in a
	// system call on an OS thread of its own, and can have a deadline.
	// An fd the poller cannot serve (a regular file) does not wait.
	syscall.SetNonblock(fd, true)
	f := os.NewFile(uintptr(fd), "clipboard")
	stall, end := serveStall, time.Now().Add(serveTotal) // read here, not in the goroutine: tests set them
	go func() {
		defer func() {
			f.Close()
			<-serveSlots
		}()
		for len(data) > 0 {
			now := time.Now()
			if !now.Before(end) {
				return // too slow over all: the reader gets what it took
			}
			dl := now.Add(stall)
			if dl.After(end) {
				dl = end
			}
			f.SetWriteDeadline(dl)
			var n int
			var err error
			switch c := any(data[:min(len(data), serveChunk)]).(type) {
			case string:
				n, err = f.WriteString(c)
			case []byte:
				n, err = f.Write(c)
			}
			data = data[n:]
			// A deadline that passed with some of the chunk taken is
			// a slow reader, not a stalled one: go on.
			if err != nil && (n == 0 || !errors.Is(err, os.ErrDeadlineExceeded)) {
				return
			}
		}
	}()
}

func (b *wlBackend) setClipboard(primary bool, s string) {
	c := &b.clip
	if primary {
		if b.primaryMgr == nil || c.pdev == nil {
			c.ptext = s
			return
		}
		src, err := b.primaryMgr.CreateSource()
		if err != nil {
			return
		}
		for _, m := range textMimes {
			src.Offer(m)
		}
		src.OnSend = func(_ string, fd int) { serve(fd, s) }
		src.OnCancelled = func() {
			src.Destroy()
			if c.psrc == src {
				c.psrc = nil
			}
		}
		c.psrc, c.ptext = src, s // the old source goes when it is cancelled
		c.pdev.SetSelection(src, b.serial)
		return
	}
	c.data = nil
	if b.dataMgr == nil || c.dev == nil {
		c.text = s
		return
	}
	src, err := b.dataMgr.CreateDataSource()
	if err != nil {
		return
	}
	for _, m := range textMimes {
		src.Offer(m)
	}
	src.OnSend = func(_ string, fd int) { serve(fd, s) }
	src.OnCancelled = func() {
		src.Destroy()
		if c.src == src {
			c.src = nil
		}
	}
	// The source before it is destroyed when the compositor cancels it,
	// not here: with it gone first there would be no clipboard for a
	// moment, for others to read or a clipboard manager to fill (#284).
	c.src, c.text = src, s
	c.dev.SetSelection(src, b.serial)
}

func (b *wlBackend) clipboard(primary bool) (string, bool) {
	c := &b.clip
	if primary {
		if c.psrc != nil || c.pdev == nil {
			return c.ptext, c.psrc != nil || c.ptext != ""
		}
		if c.poffer == nil {
			return "", false
		}
		mime := pickMime(c.poffer.Mimes, textMimes)
		if mime == "" {
			return "", false
		}
		data, err := b.receive(func(fd int) error { return c.poffer.Receive(mime, fd) })
		return string(data), err == nil
	}
	if c.src != nil || c.dev == nil {
		if c.data != nil {
			_, ok := c.data[MimeText]
			return c.text, ok
		}
		return c.text, c.src != nil || c.text != ""
	}
	if c.offer == nil {
		return "", false
	}
	mime := pickMime(c.offer.Mimes, textMimes)
	if mime == "" {
		return "", false
	}
	data, err := b.receive(func(fd int) error { return c.offer.Receive(mime, fd) })
	return string(data), err == nil
}

func pickMime(have, want []string) string {
	for _, w := range want {
		for _, h := range have {
			if h == w {
				return w
			}
		}
	}
	return ""
}

// maxReceive is the most receive reads: 64 MiB, as on X11.
const maxReceive = 64 << 20

// receive makes a pipe, has send hand the compositor its write end, and
// reads everything from the read end, for at most two seconds. More than
// maxReceive bytes is an error, not a silent cut (#163).
func (b *wlBackend) receive(send func(fd int) error) ([]byte, error) {
	var p [2]int
	if err := syscall.Pipe2(p[:], syscall.O_CLOEXEC); err != nil {
		return nil, err
	}
	err := send(p[1])
	syscall.Close(p[1])
	if err != nil {
		syscall.Close(p[0])
		return nil, err
	}
	b.conn.Roundtrip() // make sure the request reached the compositor
	syscall.SetNonblock(p[0], true)
	f := os.NewFile(uintptr(p[0]), "clipboard")
	defer f.Close()
	f.SetReadDeadline(time.Now().Add(2 * time.Second))
	return readAtMost(f, maxReceive)
}

// readAtMost reads r to the end, failing when it holds more than limit
// bytes.
func readAtMost(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errReceiveTooLarge
	}
	return data, nil
}

var errReceiveTooLarge = errors.New("wayland: clipboard or drop data too large")
