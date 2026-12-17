//go:build linux

package window

import (
	"errors"
	"io"
	"os"
	"syscall"
	"time"

	"git.radon.win/radon/radui-go/v2/platform/wayland"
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

// serve writes data to fd from a goroutine, so a slow reader never
// stalls the event loop.
func serve(fd int, data string) {
	go func() {
		f := os.NewFile(uintptr(fd), "clipboard")
		io.WriteString(f, data)
		f.Close()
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
		if c.psrc != nil {
			c.psrc.Destroy()
		}
		c.psrc, c.ptext = src, s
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
	if c.src != nil {
		c.src.Destroy()
	}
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
