//go:build windows && go1.25

package elevate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// TestMain lets the test binary stand in for the elevated helper: the
// fake runas hook starts it with ELEVATE_FAKE_HELPER set. No test ever
// shows a UAC prompt.
func TestMain(m *testing.M) {
	if IsHelper(os.Args) && os.Getenv("ELEVATE_FAKE_HELPER") == "" {
		// Started for real through runas by TestE2EWindowsRunas.
		os.Exit(e2eHelper())
	}
	switch os.Getenv("ELEVATE_FAKE_HELPER") {
	case "":
		os.Exit(m.Run())
	case "serve":
		// The real Serve with only the elevation check stubbed: split,
		// prepare (environment reset) and channel (SQOS pipe open) run
		// for real.
		sys.elevated = func() bool { return true }
		cmds := testCommands()
		cmds["state"] = func(ctx context.Context, r *Request) (any, error) {
			wd, _ := os.Getwd()
			return map[string]any{"env": os.Environ(), "wd": wd, "sid": r.Caller().SID, "args": os.Args[1:]}, nil
		}
		err := Serve(context.Background(), &Server{Commands: cmds, CheckArgs: func([]string) error { return nil }})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "unstoppable":
		// Slow to start; Start's handle on it cannot stop it (fakeRunas).
		// It says what became of the channel through its exit code.
		time.Sleep(2 * time.Second)
		if _, _, err := openPipe(os.Args[2]); err != nil && strings.Contains(err.Error(), "opening the channel") {
			os.Exit(3) // the names were given up
		}
		os.Exit(0)
	case "exit":
		os.Exit(7)
	case "connect":
		// Connects to the pipe and never says hello.
		if len(os.Args) > 2 {
			if f, p, err := openPipe(os.Args[2]); err == nil {
				defer f.Close()
				defer syscall.CloseHandle(p)
			}
		}
		time.Sleep(time.Minute)
		os.Exit(0)
	case "pipeserver":
		// Creates the pipe, lets a client connect, then exits.
		ps, err := listenPipes(os.Getenv("ELEVATE_PIPE"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer ps.close()
		fmt.Println("ready") // both pipes exist
		time.Sleep(2 * time.Second)
		os.Exit(0)
	case "caller":
		os.Exit(e2eCaller(os.Getenv("ELEVATE_PIPE")))
	}
	os.Exit(2)
}

func systemPath(t *testing.T, rel string) string {
	win, err := win32.GetSystemWindowsDirectory()
	if err != nil {
		t.Fatal(err)
	}
	return win + `\` + rel
}

// whoamiPath is whoami.exe as this process sees it: a 32-bit process on
// 64-bit Windows has System32 redirected to SysWOW64, so the final path
// of System32\whoami.exe is the SysWOW64 one (and the rule refuses the
// System32 name there).
func whoamiPath(t *testing.T) string {
	if runtime.GOARCH == "386" {
		if p := systemPath(t, `SysWOW64\whoami.exe`); fileExists(p) {
			return p
		}
	}
	return systemPath(t, `System32\whoami.exe`)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// TestCheckRealWindows runs the B1 rule on held handles of real files:
// whoami.exe passes; the test binary and a copy in the temp folder
// (the user's own folders) fail.
func TestCheckRealWindows(t *testing.T) {
	who := whoamiPath(t)
	hp, err := holdPath(who)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkWindows(hp, who); err != nil {
		t.Errorf("%s: %v", who, err)
	}
	hp.close()

	exe, _ := os.Executable()
	tmp := filepath.Join(t.TempDir(), "helper.exe")
	copyFile(t, exe, tmp)
	for _, p := range []string{exe, tmp} {
		hp, err := holdPath(p)
		if err == nil {
			err = checkWindows(hp, p)
			hp.close()
		}
		if !errors.Is(err, ErrInsecurePath) {
			t.Errorf("%s: %v, want ErrInsecurePath", p, err)
		} else {
			t.Logf("%s: %v", p, err)
		}
	}
}

func copyFile(t *testing.T, from, to string) {
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestHeldPathBlocksChanges: while the handles are held, the program
// cannot be written, deleted or renamed, nor its folder renamed (SR0
// I2); after close it can.
func TestHeldPathBlocksChanges(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "pad.exe")
	if err := os.WriteFile(p, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	hp, err := holdPath(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p, p+".old"); err == nil {
		t.Error("program renamed while held")
	}
	if err := os.Remove(p); err == nil {
		t.Error("program deleted while held")
	}
	if f, err := os.OpenFile(p, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Error("program opened for writing while held")
	}
	if err := os.Rename(dir, dir+"2"); err == nil {
		t.Error("folder renamed while held")
	}
	hp.close()
	if err := os.Rename(dir, dir+"2"); err != nil {
		t.Errorf("folder rename after close: %v", err)
	}
}

func TestHelperParamsRoundTrip(t *testing.T) {
	name, err := newPipeName()
	if err != nil || !validPipeName(name) {
		t.Fatalf("newPipeName = %q, %v", name, err)
	}
	other, _ := newPipeName()
	if other == name {
		t.Error("two pipe names are the same")
	}
	args := []string{"--x", `a"b`, `a\b`, `a\\"b`, `trail\`, `trail\\`, `"`, `\"`, "%PATH%", "^&|<>"}
	for _, a := range args {
		if !plainArg(a) {
			t.Fatalf("%q is not a valid argument", a)
		}
	}
	channel := channelArg(name, "S-1-5-21-1-2-3-1001")
	line := `C:\x\pad.exe ` + helperParams(channel, args)
	got, err := commandLineToArgv(line)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{`C:\x\pad.exe`, HelperArg, channel}, args...)
	if !slices.Equal(got, want) {
		t.Errorf("CommandLineToArgvW:\n got %q\nwant %q", got, want)
	}
}

func commandLineToArgv(line string) ([]string, error) {
	p, err := syscall.UTF16PtrFromString(line)
	if err != nil {
		return nil, err
	}
	var n int32
	argv, err := syscall.CommandLineToArgv(p, &n)
	if err != nil {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(argv))))
	out := make([]string, n)
	for i := range out {
		out[i] = syscall.UTF16ToString((*argv[i])[:])
	}
	return out, nil
}

func TestSplitArgsWindows(t *testing.T) {
	const sid = "S-1-5-21-1-2-3-1001"
	name, _ := newPipeName()
	ch := channelArg(name, sid)
	if n, extra, err := splitArgs([]string{"pad", HelperArg, ch, "--x"}); err != nil || n != ch || !slices.Equal(extra, []string{"--x"}) {
		t.Errorf("splitArgs = %q %q %v", n, extra, err)
	}
	for _, a := range [][]string{
		{"pad", HelperArg},
		{"pad", HelperArg, `\\host\pipe\radlib-elevate-0123456789abcdef0123456789abcdef,` + sid},
		{"pad", HelperArg, `C:\Windows\win.ini,` + sid},
		{"pad", HelperArg, "--x", ch},
		{"pad", HelperArg, name}, // a caller from before the owner check
		{"pad", HelperArg, name, sid},
	} {
		if _, _, err := splitArgs(a); err == nil {
			t.Errorf("splitArgs(%q) accepted", a)
		}
	}
	// A valid name with no pipe behind it: refused at open, nothing else.
	if _, _, err := openPipe(channelArg(pipePrefix+"00000000000000000000000000000000", sid)); !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		t.Errorf("openPipe of a missing pipe: %v", err)
	}
}

// TestPipe connects the helper's openPipe to the caller's createPipe in
// one process: the frames go through, the pids match, the pipe refuses
// a second client, and the server can only identify the client, not
// act as it (SR0 I3).
func TestPipe(t *testing.T) {
	name, _ := newPipeName()
	ps, err := listenPipes(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createPipe(name, ps.owner, win32.PIPE_ACCESS_OUTBOUND); err == nil {
		t.Error("a second instance of the pipe was created")
	}
	if _, err := createPipe(replyName(name), ps.owner, win32.PIPE_ACCESS_INBOUND); err == nil {
		t.Error("a second instance of the reply pipe was created")
	}
	cf, cproc, err := openPipe(channelArg(name, ps.owner))
	if err != nil {
		ps.close()
		t.Fatal(err)
	}
	defer syscall.CloseHandle(cproc)
	defer cf.Close()
	for !ps.connected() {
		if ps.err != nil {
			t.Fatal(ps.err)
		}
	}
	for _, l := range ps.l {
		if pid, err := win32.GetNamedPipeClientProcessId(win32.Handle(l.h)); err != nil || int(pid) != os.Getpid() {
			t.Errorf("client pid %d %v, want %d", pid, err, os.Getpid())
		}
		if pid, err := win32.GetNamedPipeServerProcessId(win32.Handle(l.h)); err != nil || int(pid) != os.Getpid() {
			t.Errorf("server pid %d %v", pid, err)
		}
	}
	if _, _, err := openPipe(channelArg(name, ps.owner)); err == nil {
		t.Error("a second client connected")
	}
	reply := ps.l[1].h
	sf := ps.files(name)
	defer sf.Close()
	// The server may impersonate only after reading from the client.
	if _, err := cf.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(sf, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if lvl, err := impersonationLevel(reply); err != nil {
		t.Errorf("impersonation: %v", err)
	} else if lvl != 1 { // SecurityIdentification
		t.Errorf("impersonation level %d, want 1 (identification)", lvl)
	}

	s := &Server{Commands: testCommands()}
	done := make(chan error, 1)
	go func() { done <- s.serve(context.Background(), cf, cf, Caller{UID: -1}, func(int) {}) }()
	h, err := handshake(sf, sf, DefaultMaxMessage, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out string
	if err := h.Call(context.Background(), "echo", map[string]string{"S": "hi"}, &out, nil); err != nil || out != "hi" {
		t.Errorf("echo = %q %v", out, err)
	}
	h.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("serve did not end after Close")
	}
}

// TestPipeOwner: the pipes belong to this user, also where the token's
// default owner is Administrators, and the helper's side refuses them
// when it was told of another owner. Pipes that belong
// to another account need one: TestE2EWindowsOtherOwner.
func TestPipeOwner(t *testing.T) {
	me, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	name, _ := newPipeName()
	ps, err := listenPipes(name)
	if err != nil {
		t.Fatal(err)
	}
	defer ps.close()
	for i, l := range ps.l {
		sd, err := win32.GetKernelObjectSecurity(win32.Handle(l.h), win32.OWNER_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkPipeOwner(sd, me); err != nil {
			t.Errorf("pipe %d: %v", i, err)
		}
	}
	c := Caller{UID: -1}
	if _, _, err := channel(channelArg(name, sidEveryone), &c); err == nil || !strings.Contains(err.Error(), "belongs to "+me) {
		t.Errorf("pipes of another owner than named: %v", err)
	}
}

// TestPipeOwnerEach: each of the two pipes is checked. An elevated
// process may also make pipes that Administrators own, and only one of
// the two does here.
func TestPipeOwnerEach(t *testing.T) {
	me, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	for i, owners := range [][2]string{{sidAdmins, me}, {me, sidAdmins}} {
		name, _ := newPipeName()
		for j, p := range []struct {
			name string
			mode uint32
		}{{name, win32.PIPE_ACCESS_OUTBOUND}, {replyName(name), win32.PIPE_ACCESS_INBOUND}} {
			h, err := createPipe(p.name, owners[j], p.mode)
			if err != nil && !IsElevated() {
				t.Skipf("not elevated: %v", err)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.CloseHandle(h)
		}
		if _, _, err := openPipe(channelArg(name, me)); err == nil || !strings.Contains(err.Error(), "belongs to "+sidAdmins) {
			t.Errorf("pipe %d of Administrators: %v", i, err)
		}
	}
}

var (
	advapi32T                  = win32.NewDLL("advapi32.dll")
	procImpersonateNamedPipe   = advapi32T.Proc("ImpersonateNamedPipeClient")
	procRevertToSelf           = advapi32T.Proc("RevertToSelf")
	procOpenThreadToken        = advapi32T.Proc("OpenThreadToken")
	kernel32T                  = win32.NewDLL("kernel32.dll")
	procGetCurrentThread       = kernel32T.Proc("GetCurrentThread")
	tokenImpersonationLevelCls = 9
)

// impersonationLevel impersonates the client of pipe srv on a locked
// thread and reads the level of the token it got.
func impersonationLevel(srv syscall.Handle) (uint32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Impersonation needs a byte from the client first on some systems:
	// none is needed for a connected pipe on Windows 10 and later.
	if r, _, e := procImpersonateNamedPipe.Call(uintptr(srv)); r == 0 {
		return 0, fmt.Errorf("ImpersonateNamedPipeClient: %w", e)
	}
	defer procRevertToSelf.Call()
	th, _, _ := procGetCurrentThread.Call()
	var tok syscall.Token
	if r, _, e := procOpenThreadToken.Call(th, syscall.TOKEN_QUERY, 1, uintptr(unsafe.Pointer(&tok))); r == 0 {
		return 0, fmt.Errorf("OpenThreadToken: %w", e)
	}
	defer tok.Close()
	var lvl, n uint32
	if err := syscall.GetTokenInformation(tok, uint32(tokenImpersonationLevelCls), (*byte)(unsafe.Pointer(&lvl)), 4, &n); err != nil {
		return 0, err
	}
	return lvl, nil
}

// fakeRunas starts the test binary as the "elevated" helper with the
// params Start built, without a prompt, and returns a process handle as
// ShellExecuteEx would.
func fakeRunas(t *testing.T, mode string, seen *string) func(path, params string, owner uintptr) <-chan runasResult {
	return func(path, params string, owner uintptr) <-chan runasResult {
		res := make(chan runasResult, 1)
		if seen != nil {
			*seen = params
		}
		exe, _ := os.Executable()
		args, err := commandLineToArgv("x " + params)
		if err != nil {
			res <- runasResult{err: err}
			return res
		}
		cmd := exec.Command(exe, args[1:]...)
		cmd.Env = append(os.Environ(), "ELEVATE_FAKE_HELPER="+mode, "GODEBUG=")
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			res <- runasResult{err: err}
			return res
		}
		access := uint32(syscall.PROCESS_QUERY_INFORMATION | syscall.SYNCHRONIZE | syscall.PROCESS_TERMINATE | win32.PROCESS_QUERY_LIMITED_INFORMATION)
		if mode == "unstoppable" {
			access = syscall.SYNCHRONIZE | win32.PROCESS_QUERY_LIMITED_INFORMATION
		}
		h, err := syscall.OpenProcess(access, false, uint32(cmd.Process.Pid))
		go cmd.Wait()
		res <- runasResult{proc: h, err: err}
		return res
	}
}

func withStartHooks(t *testing.T) {
	old := startHooks
	t.Cleanup(func() { startHooks = old })
	startHooks.image = func(syscall.Handle) (string, error) { return whoamiPath(t), nil }
}

// TestStartServe runs Start against the real B1 check on whoami.exe
// (held open), a real pipe and the real Serve in a child process; only
// the prompt (runas) and the image path are stand-ins.
func TestStartServe(t *testing.T) {
	withStartHooks(t)
	var params string
	startHooks.runas = fakeRunas(t, "serve", &params)
	ctx := context.Background()
	h, err := Start(ctx, &Options{Path: whoamiPath(t), Args: []string{"--mode=x"}})
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Env  []string
		Wd   string
		SID  string
		Args []string
	}
	if err := h.Call(ctx, "state", nil, &st, nil); err != nil {
		t.Fatal(err)
	}
	win, _ := win32.GetSystemWindowsDirectory()
	want := []string{"PATH=" + win + `\System32;` + win, "SystemRoot=" + win, "TEMP=" + win + `\Temp`, "TMP=" + win + `\Temp`, "windir=" + win}
	var got []string
	for _, e := range st.Env {
		if !strings.HasPrefix(e, "=") { // per-drive folders (=C:=C:\...) are not variables
			got = append(got, e)
		}
	}
	slices.SortFunc(got, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	slices.SortFunc(want, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	if !slices.Equal(got, want) {
		t.Errorf("helper env = %q, want %q", got, want)
	}
	if !strings.EqualFold(st.Wd, win+`\System32`) {
		t.Errorf("helper folder = %q", st.Wd)
	}
	me, _ := currentUser()
	if st.SID != me {
		t.Errorf("Caller.SID = %q, want %q", st.SID, me)
	}
	if len(st.Args) != 3 || st.Args[0] != HelperArg || st.Args[2] != "--mode=x" {
		t.Errorf("helper args = %q (params %q)", st.Args, params)
	} else if _, owner, err := parseChannelArg(st.Args[1]); err != nil || owner != me {
		t.Errorf("helper's channel argument %q: owner %q, %v", st.Args[1], owner, err)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestStartRefusalsWindows(t *testing.T) {
	ctx := context.Background()
	who := whoamiPath(t)
	never := func(path, params string, owner uintptr) <-chan runasResult {
		t.Error("runas reached")
		c := make(chan runasResult, 1)
		c <- runasResult{err: errors.New("no")}
		return c
	}

	withStartHooks(t)
	startHooks.runas = never
	// The test binary lives in a folder the user can write.
	if _, err := Start(ctx, nil); !errors.Is(err, ErrInsecurePath) {
		t.Errorf("test binary as helper: %v", err)
	}
	if _, err := Start(ctx, &Options{Path: `\\localhost\C$\Windows\System32\whoami.exe`}); err == nil {
		t.Error("UNC path accepted")
	}

	startHooks.runas = func(path, params string, owner uintptr) <-chan runasResult {
		c := make(chan runasResult, 1)
		c <- runasResult{err: syscall.Errno(win32.ERROR_CANCELLED)}
		return c
	}
	if _, err := Start(ctx, &Options{Path: who}); !errors.Is(err, ErrCancelled) {
		t.Errorf("canceled: %v", err)
	}

	// The started process runs another program (a hijacked runas verb).
	startHooks.runas = fakeRunas(t, "sleep", nil)
	startHooks.image = func(syscall.Handle) (string, error) { return `C:\evil.exe`, nil }
	if _, err := Start(ctx, &Options{Path: who}); !errors.Is(err, errProtocol) {
		t.Errorf("other image: %v", err)
	}

	// The process exits without connecting.
	withStartHooks(t)
	startHooks.runas = fakeRunas(t, "exit", nil)
	if _, err := Start(ctx, &Options{Path: who}); err == nil || !strings.Contains(err.Error(), "status 7") {
		t.Errorf("early exit: %v", err)
	}

	// Another process connects to the pipe first: the client pid is not
	// the started one.
	startHooks.runas = func(path, params string, owner uintptr) <-chan runasResult {
		args, _ := commandLineToArgv("x " + params)
		go func() {
			time.Sleep(100 * time.Millisecond)
			if f, p, err := openPipe(args[2]); err == nil {
				defer f.Close()
				defer syscall.CloseHandle(p)
				io.Copy(io.Discard, f)
			}
		}()
		return fakeRunas(t, "sleep", nil)(path, params, owner)
	}
	if _, err := Start(ctx, &Options{Path: who}); !errors.Is(err, errProtocol) {
		t.Errorf("wrong client: %v", err)
	}

	// ctx ends while the prompt is up.
	withStartHooks(t)
	cctx, cancel := context.WithCancel(ctx)
	startHooks.runas = func(path, params string, owner uintptr) <-chan runasResult {
		cancel()
		return make(chan runasResult)
	}
	if _, err := Start(cctx, &Options{Path: who}); !errors.Is(err, context.Canceled) {
		t.Errorf("ctx during prompt: %v", err)
	}
}

// TestStartGivenUpKeepsNames: once Start has given up, the pipe names stay
// taken until the helper, which it may not be able to stop, has opened
// them or exited; then all is released.
func TestStartGivenUpKeepsNames(t *testing.T) {
	giveUp := func(t *testing.T, ctx context.Context, answered <-chan struct{}, want string, params *string, proc *syscall.Handle, helper string) {
		_, err := Start(ctx, &Options{Path: helper})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Start: %v, want %q", err, want)
		}
		<-answered
		defer syscall.CloseHandle(*proc)
		args, _ := commandLineToArgv("x " + *params)
		name, _, err := parseChannelArg(args[2])
		if err != nil {
			t.Fatal(err)
		}
		for {
			if _, ok := exited(*proc); ok {
				break
			}
			// Free before the helper has ended is right once it has opened
			// the pipes. If it hasn't, it finds none, and exits with 3.
			if ps, err := listenPipes(name); err == nil {
				ps.close()
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		syscall.WaitForSingleObject(*proc, 20000)
		if code, ok := exited(*proc); !ok || code == 3 {
			t.Errorf("helper: exited %v, status %d", ok, code)
		}
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			ps, err := listenPipes(name)
			if err == nil {
				ps.close()
				err = os.Rename(helper, helper+".old")
			}
			if err == nil {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("not released after the helper exited: %v", err)
			}
		}
	}
	setup := func(t *testing.T) (params *string, proc *syscall.Handle, answered chan struct{}, helper string) {
		withStartHooks(t)
		startHooks.check = func(winFS, string) error { return nil } // a temp folder fails B1
		helper = filepath.Join(t.TempDir(), "pad.exe")
		exe, _ := os.Executable()
		copyFile(t, exe, helper)
		return new(string), new(syscall.Handle), make(chan struct{}), helper
	}
	// run starts the helper and keeps a handle on it for the test.
	run := func(t *testing.T, path, params string, proc *syscall.Handle) runasResult {
		startHooks.image = func(syscall.Handle) (string, error) { return path, nil }
		r := <-fakeRunas(t, "unstoppable", nil)(path, params, 0)
		self, _ := syscall.GetCurrentProcess()
		if err := syscall.DuplicateHandle(self, r.proc, self, proc, 0, false, syscall.DUPLICATE_SAME_ACCESS); err != nil {
			t.Error(err)
		}
		return r
	}
	t.Run("during the prompt", func(t *testing.T) {
		params, proc, answered, helper := setup(t)
		ctx, cancel := context.WithCancel(context.Background())
		startHooks.runas = func(path, p string, _ uintptr) <-chan runasResult {
			*params = p
			res := make(chan runasResult)
			cancel()
			go func() {
				time.Sleep(200 * time.Millisecond) // Start has returned
				res <- run(t, path, p, proc)
				close(answered)
			}()
			return res
		}
		giveUp(t, ctx, answered, context.Canceled.Error(), params, proc, helper)
	})
	t.Run("after the prompt", func(t *testing.T) {
		params, proc, answered, helper := setup(t)
		old := helloTimeout
		helloTimeout = 200 * time.Millisecond
		defer func() { helloTimeout = old }()
		startHooks.runas = func(path, p string, _ uintptr) <-chan runasResult {
			*params = p
			res := make(chan runasResult, 1)
			res <- run(t, path, p, proc)
			close(answered)
			return res
		}
		giveUp(t, context.Background(), answered, "in time", params, proc, helper)
	})
}

// e2eHelper is the real helper of TestE2EWindowsRunas: nothing stubbed.
func e2eHelper() int {
	err := Serve(context.Background(), &Server{Commands: map[string]Handler{
		"state": func(ctx context.Context, r *Request) (any, error) {
			wd, _ := os.Getwd()
			return map[string]any{"elevated": IsElevated(), "wd": wd, "sid": r.Caller().SID, "path": os.Getenv("PATH")}, nil
		},
	}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// TestE2EWindowsRunas runs Start with nothing stubbed: the B1 check on
// held handles, ShellExecuteEx runas, the image and pid checks, the
// SQOS pipe and the real Serve. It runs only with RADLIB_ELEVATE_E2E=1
// in a process that is already elevated (the GitHub runner), where
// runas starts the helper without a prompt. It copies the test binary
// into a new folder under Program Files and removes it afterwards.
func TestE2EWindowsRunas(t *testing.T) {
	needE2E(t)
	helper := e2eInstall(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	h, err := Start(ctx, &Options{Path: helper})
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Elevated bool
		Wd, SID  string
		Path     string
	}
	if err := h.Call(ctx, "state", nil, &st, nil); err != nil {
		t.Fatal(err)
	}
	t.Logf("helper pid %d: %+v", h.PID(), st)
	me, _ := currentUser()
	if !st.Elevated || st.SID != me || !strings.HasSuffix(strings.ToLower(st.Wd), `\system32`) || !strings.Contains(strings.ToLower(st.Path), `\system32`) {
		t.Errorf("helper state %+v", st)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func needE2E(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_ELEVATE_E2E") != "1" {
		t.Skip("set RADLIB_ELEVATE_E2E=1 (elevated Windows runner only)")
	}
	if !IsElevated() {
		t.Skip("not elevated: runas would show a prompt")
	}
}

// e2eInstall copies the test binary into a new folder under Program
// Files, as an installer would, and removes the folder when the test
// ends.
func e2eInstall(t *testing.T) string {
	t.Helper()
	pf := os.Getenv("ProgramW6432")
	if pf == "" || runtime.GOARCH == "386" {
		pf = os.Getenv("ProgramFiles")
	}
	name, _ := newPipeName()
	dir := filepath.Join(pf, "radlib-elevate-e2e-"+name[len(pipePrefix):len(pipePrefix)+8])
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 50; i++ { // the helper may still be exiting
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Errorf("could not remove %s", dir)
	})
	exe, _ := os.Executable()
	helper := filepath.Join(dir, "elevate-e2e.exe")
	copyFile(t, exe, helper)
	// Files an administrator account makes are owned by that account
	// (and CREATOR OWNER grants it full control) unless its token's
	// default owner is Administrators. B1 trusts only the group, so give
	// the folder to Administrators and rebuild its inherited entries, as
	// an installer running elevated does.
	icacls := systemPath(t, `System32\icacls.exe`)
	for _, args := range [][]string{{dir, "/setowner", "*S-1-5-32-544", "/T", "/C", "/Q"}, {dir, "/reset", "/T", "/C", "/Q"}} {
		if out, err := exec.Command(icacls, args...).CombinedOutput(); err != nil {
			t.Fatalf("icacls %q: %v\n%s", args, err, out)
		}
	}
	return helper
}

// e2eCaller is the caller of TestE2EWindowsStandardUser, running as a
// standard user: Start's pipes, the hello and one call. It exits without
// closing the channel, as a program that is ended does. The exit status
// says how far it got.
func e2eCaller(name string) int {
	acl, err := ownProcessOnly()
	if err != nil {
		return 7
	}
	ps, err := listenPipes(name)
	if err != nil {
		return 3
	}
	for end := time.Now().Add(time.Minute); !ps.connected(); {
		if ps.err != nil || time.Now().After(end) {
			return 4
		}
	}
	f := ps.files(name)
	h, err := handshake(f, f, DefaultMaxMessage, nil)
	if err != nil {
		return 5
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var out string
	if err := h.Call(ctx, "echo", map[string]string{"S": acl}, &out, nil); err != nil || out != acl {
		return 6
	}
	return 0
}

// ownProcessOnly takes this process's logon session off its access list,
// which leaves its user and SYSTEM, and returns the list it had for the
// log. CreateProcessWithLogonW puts the new process in the session of the
// account that called it, so that account could open it otherwise. An
// administrator's helper that is not in the user's session cannot.
func ownProcessOnly() (was string, err error) {
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return "", err
	}
	sd, err := win32.GetKernelObjectSecurity(win32.Handle(self), win32.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	o, err := parseSD(sd)
	if err != nil {
		return "", err
	}
	me, err := currentUser()
	if err != nil {
		return "", err
	}
	sd, err = win32.SecurityDescriptorFromString("D:P(A;;0x1fffff;;;" + me + ")(A;;0x1fffff;;;SY)")
	if err != nil {
		return "", err
	}
	if r, _, err := advapi32T.Proc("SetKernelObjectSecurity").Call(uintptr(self), win32.DACL_SECURITY_INFORMATION, uintptr(unsafe.Pointer(&sd[0]))); r == 0 {
		return "", err
	}
	return fmt.Sprintf("user %s, access list %+v", me, o.DACL), nil
}

// TestE2EWindowsStandardUser is the case of an administrator who
// approves a standard user's prompt with their own account: the caller
// runs as a new local standard user, and the helper's side, here in the
// elevated test process, opens its pipes, answers a call and ends when
// the caller exits, though it may not open the caller's process. The
// account is deleted when the test ends, also when it fails.
func TestE2EWindowsStandardUser(t *testing.T) {
	needE2E(t)
	exe := e2eInstall(t) // where a standard user may run it
	user, password := e2eUser(t)
	name, _ := newPipeName()
	proc, pid := startAs(t, user, password, exe, "ELEVATE_FAKE_HELPER=caller", "ELEVATE_PIPE="+name)

	waitPipes(t, name, proc)
	// CI's runner enables SeDebugPrivilege, which opens every process; a
	// program started through UAC has it disabled.
	disableDebugPrivilege(t)
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE|win32.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err == nil {
		syscall.CloseHandle(h)
	}
	denied := err == syscall.ERROR_ACCESS_DENIED
	if !denied {
		t.Errorf("opening the standard user's process: %v, want access denied: the case without a process handle is not tested", err)
	}

	c := Caller{UID: -1}
	r, w, err := channel(channelArg(name, userSID(t, user)), &c)
	if err != nil {
		t.Fatalf("channel: %v", err)
	}
	t.Cleanup(func() { r.(io.Closer).Close() })
	if denied != (c.SID == "") {
		t.Errorf("Caller.SID = %q, process handle denied: %v", c.SID, denied)
	}
	cmds := testCommands()
	echo := cmds["echo"]
	cmds["echo"] = func(ctx context.Context, r *Request) (any, error) {
		v, err := echo(ctx, r)
		t.Logf("the caller's process started with: %v", v)
		return v, err
	}
	s := &Server{Commands: cmds}
	done := make(chan error, 1)
	go func() { done <- s.serve(context.Background(), r, w, c, func(int) {}) }()
	select {
	case err := <-done:
		t.Logf("serve ended: %v", err)
	case <-time.After(30 * time.Second):
		t.Error("the helper still runs after the caller should have exited")
	}
	if r, _ := syscall.WaitForSingleObject(proc, 10_000); r != waitObject0 {
		t.Error("the caller did not exit")
	} else if code, _ := exited(proc); code != 0 {
		t.Errorf("caller exit status %d (3 pipes, 4 connect, 5 hello, 6 call, 7 access list)", code)
	}
}

// waitPipes waits until the caller process proc has made the pipes of
// name. It looks for the reply pipe, the second one made, without opening
// it: each pipe takes one client only.
func waitPipes(t *testing.T, name string, proc syscall.Handle) {
	t.Helper()
	reply, _ := syscall.UTF16PtrFromString(replyName(name))
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		r, _, err := kernel32T.Proc("WaitNamedPipeW").Call(uintptr(unsafe.Pointer(reply)), 100)
		if r != 0 {
			break
		}
		if code, ok := exited(proc); ok {
			t.Fatalf("the caller exited with status %d before its pipes were up", code)
		}
		if time.Now().After(end) {
			t.Fatalf("no pipe from the standard user's process: %v", err)
		}
	}
}

// userSID is the SID of a local account.
func userSID(t *testing.T, user string) string {
	t.Helper()
	sid, _, _, err := syscall.LookupSID("", user)
	if err != nil {
		t.Fatal(err)
	}
	s, err := sid.String()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestE2EWindowsOtherOwner: pipes of the right name that another account
// made, here a new local standard user, are refused by a helper that was
// told of this user's pipes.
func TestE2EWindowsOtherOwner(t *testing.T) {
	needE2E(t)
	exe := e2eInstall(t)
	user, password := e2eUser(t)
	other := userSID(t, user)
	me, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	name, _ := newPipeName()
	proc, _ := startAs(t, user, password, exe, "ELEVATE_FAKE_HELPER=caller", "ELEVATE_PIPE="+name)
	waitPipes(t, name, proc)
	c := Caller{UID: -1}
	if _, _, err := channel(channelArg(name, me), &c); err == nil || !strings.Contains(err.Error(), "belongs to "+other) {
		t.Errorf("another account's pipes: %v, want them refused as those of %s", err, other)
	}
}

// disableDebugPrivilege turns SeDebugPrivilege off in this process, and
// on again when the test ends if it was on.
func disableDebugPrivilege(t *testing.T) {
	t.Helper()
	type tokenPrivileges struct { // TOKEN_PRIVILEGES with one entry
		Count, LuidLow, LuidHigh, Attributes uint32
	}
	var tok syscall.Token
	self, _ := syscall.GetCurrentProcess()
	if err := syscall.OpenProcessToken(self, syscall.TOKEN_ADJUST_PRIVILEGES|syscall.TOKEN_QUERY, &tok); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tok.Close() })
	tp, old := tokenPrivileges{Count: 1}, tokenPrivileges{}
	name, _ := syscall.UTF16PtrFromString("SeDebugPrivilege")
	if r, _, err := advapi32T.Proc("LookupPrivilegeValueW").Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&tp.LuidLow))); r == 0 {
		t.Fatalf("LookupPrivilegeValue: %v", err)
	}
	adjust := advapi32T.Proc("AdjustTokenPrivileges")
	var n uint32
	if r, _, err := adjust.Call(uintptr(tok), 0, uintptr(unsafe.Pointer(&tp)), unsafe.Sizeof(old), uintptr(unsafe.Pointer(&old)), uintptr(unsafe.Pointer(&n))); r == 0 {
		t.Fatalf("AdjustTokenPrivileges: %v", err)
	}
	t.Logf("SeDebugPrivilege was enabled: %v", old.Count == 1) // only changed ones are listed
	if old.Count == 1 {
		t.Cleanup(func() { adjust.Call(uintptr(tok), 0, uintptr(unsafe.Pointer(&old)), 0, 0, 0) })
	}
}

// e2eUser makes a local standard user with a random name and password,
// and deletes it when the test ends.
func e2eUser(t *testing.T) (name, password string) {
	t.Helper()
	rnd, err := newPipeName()
	if err != nil {
		t.Fatal(err)
	}
	rnd = rnd[len(pipePrefix):]
	// net user asks before it takes a password of more than 14
	// characters. CI's cleanup step looks for the name's prefix.
	name, password = "radlibe2e"+rnd[:8], "Rl1!"+rnd[8:18]
	net := systemPath(t, `System32\net.exe`)
	made := false
	t.Cleanup(func() {
		if out, err := exec.Command(net, "user", name, "/delete").CombinedOutput(); err != nil && made {
			t.Errorf("deleting the user %s: %v\n%s", name, err, out)
		}
	})
	if out, err := exec.Command(net, "user", name, password, "/add").CombinedOutput(); err != nil {
		t.Fatalf("making a standard user: %v\n%s", err, out)
	}
	made = true
	return name, password
}

// startAs starts exe as a local user with only SystemRoot and env in its
// environment, and ends it when the test does.
func startAs(t *testing.T, user, password, exe string, env ...string) (syscall.Handle, uint32) {
	t.Helper()
	p := func(s string) uintptr {
		u, err := syscall.UTF16PtrFromString(s)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { runtime.KeepAlive(u) })
		return uintptr(unsafe.Pointer(u))
	}
	win, err := win32.GetSystemWindowsDirectory()
	if err != nil {
		t.Fatal(err)
	}
	block := utf16.Encode([]rune("SystemRoot=" + win + "\x00" + strings.Join(env, "\x00") + "\x00\x00"))
	const (
		createNoWindow           = 0x08000000
		createUnicodeEnvironment = 0x00000400
	)
	var si syscall.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi syscall.ProcessInformation
	r, _, err := advapi32T.Proc("CreateProcessWithLogonW").Call(p(user), p("."), p(password), 0, // no profile
		p(exe), p(syscall.EscapeArg(exe)), createNoWindow|createUnicodeEnvironment,
		uintptr(unsafe.Pointer(&block[0])), p(win+`\System32`), uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	if r == 0 {
		t.Fatalf("CreateProcessWithLogonW: %v", err)
	}
	syscall.CloseHandle(pi.Thread)
	t.Cleanup(func() {
		syscall.TerminateProcess(pi.Process, 1)
		syscall.WaitForSingleObject(pi.Process, 10_000)
		syscall.CloseHandle(pi.Process)
	})
	return pi.Process, pi.ProcessId
}

func TestRunasInfo(t *testing.T) {
	v, f, p, d := new(uint16), new(uint16), new(uint16), new(uint16)
	i := runasInfo(v, f, p, d, 42)
	if i.Mask != win32.SEE_MASK_NOCLOSEPROCESS|win32.SEE_MASK_NOASYNC|win32.SEE_MASK_FLAG_NO_UI {
		t.Errorf("Mask = %#x", i.Mask) // never SEE_MASK_CLASSNAME (1) or CLASSKEY (3)
	}
	if i.Class != nil || i.KeyClass != 0 || i.IDList != 0 {
		t.Error("a class, class key or item list is set")
	}
	if i.Verb != v || i.File != f || i.Parameters != p || i.Directory != d || i.Wnd != 42 || i.Show != win32.SW_HIDE {
		t.Errorf("runasInfo = %+v", i)
	}
}

// TestStartHelloTimeout: a helper that connects but never says hello
// is given helloTimeout after the prompt (SR0 I6).
func TestStartHelloTimeout(t *testing.T) {
	withStartHooks(t)
	old := helloTimeout
	helloTimeout = 2 * time.Second
	defer func() { helloTimeout = old }()
	startHooks.runas = fakeRunas(t, "connect", nil)
	start := time.Now()
	_, err := Start(context.Background(), &Options{Path: whoamiPath(t)})
	if err == nil || !strings.Contains(err.Error(), "in time") {
		t.Errorf("no hello: %v", err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
}

// TestChannelCallerExit: the helper's channel ends when the caller's
// process exits (SR0 I3), here a child that creates the pipe and quits,
// also when the helper's account may not open that process.
func TestChannelCallerExit(t *testing.T) {
	t.Run("handle", func(t *testing.T) { testCallerExit(t, false) })
	t.Run("denied", func(t *testing.T) { testCallerExit(t, true) })
}

func testCallerExit(t *testing.T, denied bool) {
	if denied {
		defer func(f func(uint32, bool, uint32) (syscall.Handle, error)) { openProcess = f }(openProcess)
		openProcess = func(uint32, bool, uint32) (syscall.Handle, error) { return 0, syscall.ERROR_ACCESS_DENIED }
	}
	name, _ := newPipeName()
	exe, _ := os.Executable()
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "ELEVATE_FAKE_HELPER=pipeserver", "ELEVATE_PIPE="+name)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	// Open only once both pipes exist: a half-open attempt would leave
	// the one instance of the first pipe used up.
	line := make([]byte, 5)
	if _, err := io.ReadFull(out, line); err != nil || string(line) != "ready" {
		t.Fatalf("child: %q %v", line, err)
	}
	go io.Copy(io.Discard, out)
	var c Caller
	me, _ := currentUser()
	r, _, err := channel(channelArg(name, me), &c)
	if err != nil {
		t.Fatalf("channel: %v", err)
	}
	if denied {
		me = ""
	}
	if c.SID != me {
		t.Errorf("Caller.SID = %q, want %q", c.SID, me)
	}
	done := make(chan error, 1)
	go func() { _, err := r.Read(make([]byte, 1)); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("read data from a server that sent none")
		}
	case <-time.After(15 * time.Second):
		t.Error("channel still open 15 s after the caller exited")
	}
}

// TestStartHoldsUntilHello: from the check until the helper's hello the
// program cannot be renamed; runas gets the canonical final path.
func TestStartHoldsUntilHello(t *testing.T) {
	withStartHooks(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "pad.exe")
	exe, _ := os.Executable()
	copyFile(t, exe, p)
	startHooks.check = func(winFS, string) error { return nil } // a temp folder fails B1
	var ran string
	inner := fakeRunas(t, "serve", nil)
	startHooks.runas = func(path, params string, owner uintptr) <-chan runasResult {
		ran = path
		if err := os.Rename(p, p+".old"); err == nil {
			t.Error("program renamed during the prompt")
			os.Rename(p+".old", p)
		}
		return inner(path, params, owner)
	}
	startHooks.image = func(syscall.Handle) (string, error) { return ran, nil }
	h, err := Start(context.Background(), &Options{Path: p})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	hp, err := holdPath(p)
	if err != nil {
		t.Fatal(err)
	}
	fp, _ := hp.finalPath(p)
	hp.close()
	if want := strings.TrimPrefix(fp, `\\?\`); ran != want {
		t.Errorf("runas got %q, want the final path %q", ran, want)
	}
	if err := os.Rename(p, p+".old"); err != nil {
		t.Errorf("rename after hello: %v", err)
	}
}
