package service

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	procRegisterEventSourceW = advapi32.Proc("RegisterEventSourceW")
	procReportEventW         = advapi32.Proc("ReportEventW")
)

// maxEventChars is the longest string ReportEventW takes.
const maxEventChars = 31839

// Event types.
const (
	eventlogError       = 0x1
	eventlogWarning     = 0x2
	eventlogInformation = 0x4
)

// platformLogHandler returns an Event Log handler when the SCM runs the
// process.
func platformLogHandler(name string, o *LogOptions) slog.Handler {
	if !isWindowsService() {
		return nil
	}
	np, err := utf16p(name)
	if err != nil {
		return nil
	}
	h, _, _ := procRegisterEventSourceW.Call(0, uintptr(unsafe.Pointer(np)))
	if h == 0 {
		return nil
	}
	w := &eventWriter{h: h}
	inner := slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: o.Level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.Attr{} // the Event Log has its own time
			}
			return a
		},
	})
	return &eventHandler{w: w, inner: inner}
}

// eventHandler formats records as slog's text handler does and reports
// each as one event, typed by level.
type eventHandler struct {
	w     *eventWriter
	inner slog.Handler
}

func (h *eventHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *eventHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &eventHandler{w: h.w, inner: h.inner.WithAttrs(as)}
}

func (h *eventHandler) WithGroup(name string) slog.Handler {
	return &eventHandler{w: h.w, inner: h.inner.WithGroup(name)}
}

func (h *eventHandler) Handle(ctx context.Context, r slog.Record) error {
	typ := uint16(eventlogInformation)
	switch {
	case r.Level >= slog.LevelError:
		typ = eventlogError
	case r.Level >= slog.LevelWarn:
		typ = eventlogWarning
	}
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	h.w.typ = typ
	h.w.err = nil
	if err := h.inner.Handle(ctx, r); err != nil {
		return err
	}
	return h.w.err
}

// eventWriter turns each Write (one record) into ReportEventW. Its mutex
// is held across the inner handler's Handle, so typ belongs to the
// record being written.
type eventWriter struct {
	h   uintptr
	mu  sync.Mutex
	typ uint16
	err error
}

func (w *eventWriter) Write(p []byte) (int, error) {
	msg := string(bytes.TrimRight(p, "\n"))
	if len(msg) > DefaultMaxLogEntry {
		msg = cutUTF8(msg, DefaultMaxLogEntry-len(truncMark)) + truncMark
	}
	u := utf16.Encode([]rune(msg))
	if len(u) > maxEventChars {
		k := maxEventChars - len(truncMark)
		if utf16.IsSurrogate(rune(u[k-1])) && u[k-1] < 0xDC00 {
			k-- // do not split a surrogate pair
		}
		u = append(u[:k], utf16.Encode([]rune(truncMark))...)
	}
	for i, c := range u {
		if c == 0 {
			u[i] = ' '
		}
	}
	u = append(u, 0)
	strs := [1]*uint16{&u[0]}
	// Event ID 1: EventCreate.exe's message for IDs 1 to 1000 is "%1".
	r, _, err := procReportEventW.Call(w.h, uintptr(w.typ), 0, 1, 0, 1, 0, uintptr(unsafe.Pointer(&strs[0])), 0)
	if r == 0 {
		w.err = err
		if w.err == nil {
			w.err = syscall.EINVAL
		}
	}
	return len(p), nil
}
