package elevate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// testCommands is the fixed set the tests' helpers answer.
func testCommands() map[string]Handler {
	return map[string]Handler{
		"echo": func(ctx context.Context, r *Request) (any, error) {
			var v struct{ S string }
			if err := r.Decode(&v); err != nil {
				return nil, err
			}
			return v.S, nil
		},
		"fail": func(ctx context.Context, r *Request) (any, error) {
			return nil, errors.New("bad \x1b[31mthing\x07 \u009b" + strings.Repeat("x", 3000))
		},
		"progress": func(ctx context.Context, r *Request) (any, error) {
			for i := int64(1); i <= 3; i++ {
				r.Progress(i, 3)
				time.Sleep(110 * time.Millisecond)
			}
			return nil, nil
		},
		"block": func(ctx context.Context, r *Request) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
		"stuck": func(ctx context.Context, r *Request) (any, error) {
			time.Sleep(time.Hour)
			return nil, nil
		},
		"panic":  func(ctx context.Context, r *Request) (any, error) { panic("boom") },
		"big":    func(ctx context.Context, r *Request) (any, error) { return strings.Repeat("x", 2048), nil },
		"caller": func(ctx context.Context, r *Request) (any, error) { return r.Caller().UID, nil },
	}
}

type pair struct {
	h       *Helper
	served  chan error
	exits   atomic.Int32
	callerW io.WriteCloser // raw access to the helper's input
	callerR io.Reader
}

// serveOverPipes runs s.serve on pipes and returns the caller's side.
func serveOverPipes(t *testing.T, s *Server, raw bool) *pair {
	t.Helper()
	toHelperR, toHelperW := io.Pipe()
	fromHelperR, fromHelperW := io.Pipe()
	p := &pair{served: make(chan error, 1), callerW: toHelperW, callerR: fromHelperR}
	go func() {
		err := s.serve(context.Background(), toHelperR, fromHelperW, Caller{UID: 1000}, func(int) { p.exits.Add(1) })
		fromHelperW.Close()
		toHelperR.Close()
		p.served <- err
	}()
	t.Cleanup(func() { toHelperW.Close(); fromHelperR.Close() })
	if raw {
		return p
	}
	h, err := handshake(fromHelperR, toHelperW, DefaultMaxMessage, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.h = h
	return p
}

func (p *pair) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-p.served:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return")
		return nil
	}
}

func TestServeCalls(t *testing.T) {
	p := serveOverPipes(t, &Server{Commands: testCommands(), MaxMessage: 1024}, false)
	ctx := context.Background()
	var s string
	if err := p.h.Call(ctx, "echo", map[string]string{"S": "hi"}, &s, nil); err != nil || s != "hi" {
		t.Fatalf("echo = %q, %v", s, err)
	}
	var uid int
	if err := p.h.Call(ctx, "caller", nil, &uid, nil); err != nil || uid != 1000 {
		t.Errorf("caller = %d, %v", uid, err)
	}
	// Strict decoding: an unknown field is the command's error.
	err := p.h.Call(ctx, "echo", map[string]any{"S": "hi", "X": 1}, &s, nil)
	var re *RemoteError
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "unknown field") {
		t.Errorf("unknown field: %v", err)
	}
	// Error text is capped and stripped of control characters (M6).
	err = p.h.Call(ctx, "fail", nil, nil, nil)
	if !errors.As(err, &re) || len(re.Msg) > 1024-128 || strings.ContainsAny(re.Msg, "\x1b\x07\u009b") || !strings.HasPrefix(re.Msg, "bad [31mthing") {
		t.Errorf("fail: %q", err)
	}
	var reports []int64
	if err := p.h.Call(ctx, "progress", nil, nil, func(d, tot int64) { reports = append(reports, d) }); err != nil || len(reports) != 3 {
		t.Errorf("progress: %v %v", reports, err)
	}
	if err := p.h.Call(ctx, "panic", nil, nil, nil); !errors.As(err, &re) || !strings.Contains(re.Msg, "boom") {
		t.Errorf("panic: %v", err)
	}
	if err := p.h.Call(ctx, "big", nil, nil, nil); !errors.As(err, &re) || !strings.Contains(re.Msg, "too large") {
		t.Errorf("big result: %v", err)
	}
	p.h.Close()
	if err := p.wait(t); err != nil {
		t.Errorf("clean close: %v", err)
	}
}

func TestServeUnknownCommandEnds(t *testing.T) {
	p := serveOverPipes(t, &Server{Commands: testCommands()}, false)
	if err := p.h.Call(context.Background(), "rm -rf", nil, nil, nil); err == nil {
		t.Error("unknown command answered")
	}
	if err := p.wait(t); !errors.Is(err, errProtocol) {
		t.Errorf("serve: %v", err)
	}
}

// TestServeProtocolRules: a second call before the result, a call ID
// that does not increase, and a non-call frame each end the session.
func TestServeProtocolRules(t *testing.T) {
	call := func(id uint64, cmd string) *frame { return &frame{Kind: kindCall, ID: id, Cmd: cmd} }
	for name, frames := range map[string][]*frame{
		"second call":      {call(1, "block"), call(2, "echo")},
		"id not increased": {call(2, "echo"), call(2, "echo")},
		"id going back":    {call(5, "echo"), call(3, "echo")},
		"result frame":     {{Kind: kindResult, ID: 1}},
		"hello frame":      {{Kind: kindHello, Version: 1, PID: 1}},
	} {
		p := serveOverPipes(t, &Server{Commands: testCommands()}, true)
		go io.Copy(io.Discard, p.callerR)
		for _, f := range frames {
			if err := writeFrame(p.callerW, f, DefaultMaxMessage); err != nil {
				break
			}
		}
		if err := p.wait(t); !errors.Is(err, errProtocol) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestServeCallerGone: EOF while a handler runs cancels it (SR0 I6).
func TestServeCallerGone(t *testing.T) {
	p := serveOverPipes(t, &Server{Commands: testCommands()}, true)
	go io.Copy(io.Discard, p.callerR)
	writeFrame(p.callerW, &frame{Kind: kindCall, ID: 1, Cmd: "block"}, DefaultMaxMessage)
	time.Sleep(50 * time.Millisecond)
	p.callerW.Close()
	if err := p.wait(t); err != nil || p.exits.Load() != 0 {
		t.Errorf("serve = %v, exits %d", err, p.exits.Load())
	}
}

// TestServeStuckHandlerExits: a handler that ignores ctx gets the grace
// time, then the process exits with status 2 (SR0 I6).
func TestServeStuckHandlerExits(t *testing.T) {
	old := graceTimeout
	graceTimeout = 100 * time.Millisecond
	defer func() { graceTimeout = old }()
	p := serveOverPipes(t, &Server{Commands: testCommands()}, true)
	go io.Copy(io.Discard, p.callerR)
	writeFrame(p.callerW, &frame{Kind: kindCall, ID: 1, Cmd: "stuck"}, DefaultMaxMessage)
	time.Sleep(50 * time.Millisecond)
	p.callerW.Close()
	p.wait(t)
	if p.exits.Load() != 1 {
		t.Errorf("exit called %d times", p.exits.Load())
	}
}

func TestServeIdleAndLifetime(t *testing.T) {
	p := serveOverPipes(t, &Server{Commands: testCommands(), IdleTimeout: 100 * time.Millisecond}, false)
	if err := p.wait(t); err != nil {
		t.Errorf("idle: %v", err)
	}
	p = serveOverPipes(t, &Server{Commands: testCommands(), MaxLifetime: time.Nanosecond}, false)
	time.Sleep(time.Millisecond)
	err := p.h.Call(context.Background(), "echo", nil, nil, nil)
	var re *RemoteError
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "lifetime") {
		t.Errorf("after the lifetime: %v", err)
	}
	if err := p.wait(t); err != nil {
		t.Errorf("lifetime end: %v", err)
	}
}

// TestCallContext: a call whose ctx ends closes the session.
func TestCallContext(t *testing.T) {
	p := serveOverPipes(t, &Server{Commands: testCommands()}, false)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := p.h.Call(ctx, "block", nil, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Call: %v", err)
	}
	if err := p.wait(t); err != nil {
		t.Errorf("serve: %v", err)
	}
	if err := p.h.Call(context.Background(), "echo", nil, nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("call after a canceled call: %v", err)
	}
}

func TestHandshakeRules(t *testing.T) {
	for name, b := range map[string][]byte{
		"result first":  raw(`{"kind":"result","id":1}`),
		"other version": raw(`{"kind":"hello","version":9,"pid":1}`),
		"empty":         nil,
	} {
		if _, err := handshake(strings.NewReader(string(b)), nopCloser{io.Discard}, DefaultMaxMessage, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestServeChecks: GODEBUG, arguments and elevation are checked before
// any channel opens (SR0 B2, I1).
func TestServeChecks(t *testing.T) {
	old := sys
	defer func() { sys = old }()
	env := map[string]string{}
	opened := false
	sys = hooks{
		getenv:   func(k string) string { return env[k] },
		args:     func() []string { return []string{"pad", HelperArg} },
		elevated: func() bool { return true },
		prepare:  func() (Caller, error) { return Caller{UID: -1}, nil },
		split:    func(a []string) (string, []string, error) { return "", a[2:], nil },
		channel: func(string, *Caller) (io.Reader, io.Writer, error) {
			opened = true
			return nil, nil, errors.New("stop here")
		},
		exit: func(int) {},
	}
	s := &Server{Commands: testCommands()}
	ctx := context.Background()
	env["GODEBUG"] = "panicnil=1"
	if err := Serve(ctx, s); !errors.Is(err, ErrUnsafeEnv) {
		t.Errorf("GODEBUG: %v", err)
	}
	env["GODEBUG"] = ""
	sys.args = func() []string { return []string{"pad", HelperArg, "--evil"} }
	if err := Serve(ctx, s); err == nil || opened {
		t.Errorf("extra argument without CheckArgs: %v", err)
	}
	s.CheckArgs = func(a []string) error {
		if len(a) == 1 && a[0] == "--ok" {
			return nil
		}
		return errors.New("bad args")
	}
	if err := Serve(ctx, s); err == nil || err.Error() != "bad args" {
		t.Errorf("CheckArgs: %v", err)
	}
	for _, bad := range []string{"/etc/pass\u00ADwd", "a b", "", "\u0430"} {
		sys.args = func() []string { return []string{"pad", HelperArg, bad} }
		if err := Serve(ctx, s); err == nil || err.Error() == "bad args" || opened {
			t.Errorf("argument %q reached CheckArgs: %v", bad, err)
		}
	}
	sys.args = func() []string { return []string{"pad", HelperArg, "--ok"} }
	sys.elevated = func() bool { return false }
	if err := Serve(ctx, s); !errors.Is(err, ErrNotElevated) || opened {
		t.Errorf("not elevated: %v", err)
	}
	sys.elevated = func() bool { return true }
	if err := Serve(ctx, s); err == nil || !opened {
		t.Errorf("all checks pass: %v, opened %v", err, opened)
	}
	sys.args = func() []string { return []string{"pad"} }
	if err := Serve(ctx, s); err == nil {
		t.Error("Serve without HelperArg")
	}
}

func TestCheckOptions(t *testing.T) {
	for name, o := range map[string]*Options{
		"relative path":      {Path: "pad"},
		"unclean path":       {Path: "/usr/../usr/bin/pad"},
		"NUL argument":       {Args: []string{"a\x00b"}},
		"long arguments":     {Args: []string{strings.Repeat("x", DefaultMaxArgs+1)}},
		"argument newline":   {Args: []string{"x\n\nAuthentication is needed"}},
		"argument escape":    {Args: []string{"\x1b[2J"}},
		"argument UTF-8":     {Args: []string{"\xff"}},
		"argument bidi":      {Args: []string{"\u202Eexe.dap"}},
		"argument ZWSP":      {Args: []string{"/etc/pass\u200Bwd"}},
		"argument tag":       {Args: []string{"/usr/bin/app\U000E0020x"}},
		"many arguments":     {Args: make([]string, 65)},
		"argument SHY":       {Args: []string{"/etc/pass\u00ADwd"}},
		"argument ZWJ":       {Args: []string{"/usr/bin/ap\u200Dp"}},
		"argument CGJ":       {Args: []string{"/etc/pass\u034Fwd"}},
		"argument NBSP":      {Args: []string{"/usr/bin/app\u00A0x"}},
		"argument null note": {Args: []string{"/etc/pass\U0001D159wd"}},
		"argument Hebrew":    {Args: []string{"/tmp/\u05D0/1/2"}},
		"argument Cyrillic":  {Args: []string{"/etc/p\u0430sswd"}},
		"argument mark":      {Args: []string{"e\u0301"}},
		"argument space":     {Args: []string{"/srv/a /etc/shadow"}},
		"argument empty":     {Args: []string{"x", "", "y"}},
		"path SHY":           {Path: "/usr/lib/pad/pa\u00ADd"},
		"path newline":       {Path: "/usr/lib/pad/pad\nAuthentication"},
		"prompt CGJ":         {Prompt: "a\u034Fb"},
		"prompt filler":      {Prompt: "a\u3164b"},
		"prompt PUA":         {Prompt: "a\uE000b"},
		"prompt unassigned":  {Prompt: "a\U0003FFFDb"},
		"prompt control":     {Prompt: "a\nb"},
		"prompt escape":      {Prompt: "\x1b[2J"},
		"prompt long":        {Prompt: strings.Repeat("x", 257)},
		"prompt UTF-8":       {Prompt: "\xff"},
		"negative max":       {MaxMessage: -1},
	} {
		if _, err := checkOptions(o); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	spaced := "/opt/Pad App/pad"
	if runtime.GOOS == "windows" {
		spaced = `C:\Program Files\Pad App\pad.exe`
	}
	if _, err := checkOptions(&Options{Prompt: "می‌خواهد 👨‍👩 ❤️", Args: []string{"--mode=x", "/srv/a/b~c.txt"}, Path: spaced}); err != nil {
		t.Errorf("ZWNJ, ZWJ and VS16 in Prompt, printable ASCII Args or a Path with a space refused: %v", err)
	}
	o, err := checkOptions(&Options{Prompt: "Pad needs to stop a process."})
	if err != nil || o.MaxMessage != DefaultMaxMessage {
		t.Errorf("good options: %+v %v", o, err)
	}
}

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"plain":            "plain",
		"a\x1b[31mb":       "a[31mb",
		"tab\there\nnl":    "tab here nl",
		"c1\u0085\u009bx":  "c1x",
		"\xff bad":         "\uFFFD bad",
		"  trimmed  \x07 ": "trimmed",
	} {
		if got := sanitize(in, 100); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", in, got, want)
		}
	}
	if got := sanitize(strings.Repeat("é", 10), 5); got != "éé" {
		t.Errorf("cap on a rune boundary: %q", got)
	}
}

var _ = json.Marshal

func TestServeMaxMessageCap(t *testing.T) {
	s := &Server{Commands: testCommands(), MaxMessage: 64<<20 + 1}
	if err := s.serve(context.Background(), strings.NewReader(""), io.Discard, Caller{}, func(int) {}); err == nil {
		t.Error("MaxMessage over 64 MiB accepted")
	}
}

// TestCallLimits: a call over the helper's own MaxMessage is refused
// locally and the session goes on; a call with a ctx already ended
// sends nothing.
func TestCallLimits(t *testing.T) {
	p := serveOverPipes(t, &Server{Commands: testCommands(), MaxMessage: 512}, false)
	ctx := context.Background()
	if err := p.h.Call(ctx, "echo", map[string]string{"S": strings.Repeat("x", 1000)}, nil, nil); err != ErrTooLarge {
		t.Errorf("large call: %v", err)
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if err := p.h.Call(done, "echo", nil, nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled call: %v", err)
	}
	var s string
	if err := p.h.Call(ctx, "echo", map[string]string{"S": "ok"}, &s, nil); err != nil || s != "ok" {
		t.Errorf("session after both: %q %v", s, err)
	}
	p.h.Close()
}

// TestCloseConcurrent: every Close waits for the helper's status.
func TestCloseConcurrent(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	go func() { writeFrame(w, &frame{Kind: kindHello, Version: protocolVersion, PID: 1}, DefaultMaxMessage) }()
	release := make(chan struct{})
	h, err := handshake(r, nopCloser{io.Discard}, DefaultMaxMessage, func(time.Duration) error {
		<-release
		return errors.New("status 2")
	})
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	go func() { errs <- h.Close() }()
	go func() { errs <- h.Close() }()
	time.Sleep(50 * time.Millisecond)
	select {
	case err := <-errs:
		t.Fatalf("a Close returned %v before the helper exited", err)
	default:
	}
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-errs; err == nil || err.Error() != "status 2" {
			t.Errorf("Close %d: %v", i, err)
		}
	}
}

func TestCheckArgsTotal(t *testing.T) {
	big := make([]string, 64)
	for i := range big {
		big[i] = strings.Repeat("x", 100)
	}
	if err := checkArgs(big); err == nil {
		t.Error("6400 bytes of arguments accepted")
	}
}

// TestCallerLimitedResult: a result over the caller's Options.MaxMessage
// but under the helper's Server.MaxMessage comes back as an error, and
// the session goes on (the call frame carries the caller's limit).
func TestCallerLimitedResult(t *testing.T) {
	toHelperR, toHelperW := io.Pipe()
	fromHelperR, fromHelperW := io.Pipe()
	s := &Server{Commands: testCommands(), MaxMessage: 1 << 20}
	go func() {
		s.serve(context.Background(), toHelperR, fromHelperW, Caller{UID: 1000}, func(int) {})
		fromHelperW.Close()
	}()
	defer toHelperW.Close()
	h, err := handshake(fromHelperR, toHelperW, 1024, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var out string
	err = h.Call(ctx, "big", nil, &out, nil) // 2 KiB, helper allows 1 MiB
	var re *RemoteError
	if !errors.As(err, &re) || !strings.Contains(re.Msg, "too large") {
		t.Errorf("result over the caller's limit: %v", err)
	}
	if err := h.Call(ctx, "echo", map[string]string{"S": "ok"}, &out, nil); err != nil || out != "ok" {
		t.Errorf("session after it: %q %v", out, err)
	}
	h.Close()
}

// The rule itself has its own tests; this is that CheckPath applies it.
func TestCheckPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pad.exe")
	if err := os.WriteFile(p, []byte("MZ"), 0o777); err != nil {
		t.Fatal(err)
	}
	// Past the umask: root's own file, as in a CI container, would be fine.
	if err := os.Chmod(p, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := CheckPath(p); err == nil {
		t.Error("a program in the user's temporary folder passed")
	}
	if err := CheckPath("pad.exe"); err == nil {
		t.Error("a relative path passed")
	}
}
